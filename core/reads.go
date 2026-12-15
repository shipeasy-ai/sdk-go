package core

import (
	"context"
	"fmt"
)

// Engine-level reads. Each delegates to the module that owns it; when that
// module is not configured the read warns once and returns the same default as
// an engine that has not fetched yet. None of them panics into the caller.

// GetFlagDetail evaluates a flag and reports why (flags module).
func (c *Engine) GetFlagDetail(name string, user User) (result FlagDetail) {
	result = FlagDetail{Value: false, Reason: ReasonClientNotReady}
	defer recoverRead(c, "GetFlagDetail", &result)
	if f := c.flagsMod("GetFlagDetail"); f != nil {
		return f.FlagDetail(context.Background(), name, user)
	}
	return result
}

// GetFlag evaluates a gate (flags module). Missing module or not ready ⇒ false.
func (c *Engine) GetFlag(name string, user User) (result bool) {
	defer recoverRead(c, "GetFlag", &result)
	if f := c.flagsMod("GetFlag"); f != nil {
		return f.FlagDetail(context.Background(), name, user).Value
	}
	return false
}

// GetFlagOr returns def only when the flag CANNOT be evaluated — the engine is
// not ready (CLIENT_NOT_READY), the gate is absent (FLAG_NOT_FOUND), or the
// flags module is not configured.
func (c *Engine) GetFlagOr(name string, user User, def bool) (result bool) {
	result = def
	defer recoverRead(c, "GetFlagOr", &result)
	f := c.flagsMod("GetFlagOr")
	if f == nil {
		return def
	}
	d := f.FlagDetail(context.Background(), name, user)
	if d.Reason == ReasonClientNotReady || d.Reason == ReasonFlagNotFound {
		return def
	}
	return d.Value
}

// GetConfig returns a dynamic config value (flags module); (nil, false) when
// absent, not ready or the module is not configured.
func (c *Engine) GetConfig(name string) (value any, ok bool) {
	value, ok = nil, false
	defer recoverRead(c, "GetConfig", &value)
	if f := c.flagsMod("GetConfig"); f != nil {
		return f.Config(context.Background(), name)
	}
	return nil, false
}

// GetConfigOr returns the config value, or def when it is absent.
func (c *Engine) GetConfigOr(name string, def any) (result any) {
	result = def
	defer recoverRead(c, "GetConfigOr", &result)
	f := c.flagsMod("GetConfigOr")
	if f == nil {
		return def
	}
	if v, ok := f.Config(context.Background(), name); ok {
		return v
	}
	return def
}

// GetKillswitch reports whether kill switch name is engaged (flags module).
// A non-empty switchKey reads a named per-key switch. false when absent, not
// ready or the module is not configured.
func (c *Engine) GetKillswitch(name string, switchKey string) (result bool) {
	defer recoverRead(c, "GetKillswitch", &result)
	if f := c.flagsMod("GetKillswitch"); f != nil {
		return f.Killswitch(context.Background(), name, switchKey)
	}
	return false
}

// Track records a metric event for userID (events module). A no-op (one
// warning) when the events module is not configured.
func (c *Engine) Track(userID, eventName string, properties map[string]any) {
	if ev := c.eventsMod("Track"); ev != nil {
		ev.Track(userID, eventName, properties)
	}
}

// UniverseHandle is a reusable handle bound to one universe on an Engine. Get it
// from Engine.Universe(name); call Assign(user) to pick the <=1 experiment the
// unit is pooled into (auto-logging a single deduped exposure when enrolled).
type UniverseHandle struct {
	engine *Engine
	name   string
}

// Universe returns a reusable handle bound to universe name:
// engine.Universe("checkout").Assign(user). See Assign.
func (c *Engine) Universe(name string) *UniverseHandle {
	return &UniverseHandle{engine: c, name: name}
}

// Assign assigns user within the bound universe (experiments module). A
// universe is a mutual-exclusion pool, so the unit lands in AT MOST ONE
// experiment. A missing module (or an un-enrolled unit) yields a not-enrolled
// Assignment whose Get returns your fallback. Never panics into the caller.
func (h *UniverseHandle) Assign(user User) (result Assignment) {
	result = DefaultsAssignment(nil)
	defer recoverRead(h.engine, "Universe.Assign", &result)
	if x := h.engine.experimentsMod("Universe.Assign"); x != nil {
		return x.Assign(context.Background(), h.name, user)
	}
	return result
}

// ---- overrides (test helpers: these fail loudly) ----

func (c *Engine) mustModule(module, api string) any {
	inst := c.module(module)
	if inst == nil {
		panic("shipeasy: " + MissingModuleMessage(module, api))
	}
	return inst
}

// OverrideFlag forces GetFlag(name) to value regardless of the fetched gate.
// Panics when the flags module is not configured: an override that silently
// does nothing hides a broken test.
func (c *Engine) OverrideFlag(name string, value bool) {
	f, ok := c.mustModule("flags", "OverrideFlag").(flagsAPI)
	if !ok {
		panic(fmt.Sprintf("shipeasy: flags module %T cannot override", c.module("flags")))
	}
	f.OverrideFlag(name, value)
}

// OverrideConfig forces GetConfig(name) to (value, true). Panics when the flags
// module is not configured.
func (c *Engine) OverrideConfig(name string, value any) {
	f, ok := c.mustModule("flags", "OverrideConfig").(flagsAPI)
	if !ok {
		panic(fmt.Sprintf("shipeasy: flags module %T cannot override", c.module("flags")))
	}
	f.OverrideConfig(name, value)
}

// OverrideExperiment forces enrolment in group with params for experiment name.
// Panics when the experiments module is not configured.
func (c *Engine) OverrideExperiment(name string, group string, params any) {
	x, ok := c.mustModule("experiments", "OverrideExperiment").(experimentsAPI)
	if !ok {
		panic(fmt.Sprintf("shipeasy: experiments module %T cannot override", c.module("experiments")))
	}
	x.OverrideExperiment(name, group, params)
}

// ClearOverrides removes every flag, config, and experiment override, on every
// configured module that holds any.
func (c *Engine) ClearOverrides() {
	for _, name := range c.moduleOrder {
		if oc, ok := c.modules[name].(overrideClearer); ok {
			oc.ClearOverrides()
		}
	}
}
