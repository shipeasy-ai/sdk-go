// Package flags is the Shipeasy feature-flags module: feature gates, kill
// switches and dynamic configs, evaluated locally against the /sdk/flags blob.
//
// List Module in the one configure call; reads go through the core Client:
//
//	core.Configure(core.Options{
//	    APIKey:  os.Getenv("SHIPEASY_SERVER_KEY"),
//	    Modules: []core.Module{flags.Module},
//	})
//	c := core.NewClient(core.User{"user_id": "u_1"})
//	if c.GetFlag("new_checkout") { ... }
//
// With this module the engine fetches (and, with Options.Poll, polls) only
// /sdk/flags.
package flags

import (
	"context"
	"sync"

	"github.com/shipeasy-ai/sdk-go/core"
	"github.com/shipeasy-ai/sdk-go/internal/rules"
)

// Module is the flags module descriptor for Options.Modules.
var Module core.Module = module{}

type module struct{}

func (module) Name() string { return "flags" }

func (module) Start(rt *core.Runtime) any {
	return &instance{rt: rt, store: rules.Attach(rt, false)}
}

// instance is the flags module on one engine. Its exported methods are what
// core's Client / Engine delegate to; they are not called by application code.
type instance struct {
	rt    *core.Runtime
	store *rules.Store

	// Local overrides win over fetched data. Guarded by mu.
	mu              sync.RWMutex
	flagOverrides   map[string]bool
	configOverrides map[string]any
}

func (f *instance) flagOverride(name string) (bool, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	v, ok := f.flagOverrides[name]
	return v, ok
}

func (f *instance) configOverride(name string) (any, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	v, ok := f.configOverrides[name]
	return v, ok
}

// FlagDetail evaluates gate name for user and reports why. Precedence:
// programmatic override > the request's signed DevTools cookie > the blob.
// Telemetry for the "gate" resource is emitted once per evaluation that
// reaches the blob — never for an override.
func (f *instance) FlagDetail(ctx context.Context, name string, user core.User) core.FlagDetail {
	// 1. Override wins, short-circuit before telemetry.
	if v, ok := f.flagOverride(name); ok {
		return core.FlagDetail{Value: v, Reason: core.ReasonOverride}
	}
	if v, ok := f.store.RequestOverrides(ctx).Gate(name); ok {
		return core.FlagDetail{Value: v, Reason: core.ReasonOverride}
	}

	f.rt.Emit("gate", name)

	// 2. Not initialized / no blob loaded yet.
	flags := f.store.Flags()
	if !f.rt.Initialized() || flags == nil {
		return core.FlagDetail{Value: false, Reason: core.ReasonClientNotReady}
	}
	// 3. Gate not present in the blob.
	g, ok := flags.Gates[name]
	if !ok {
		return core.FlagDetail{Value: false, Reason: core.ReasonFlagNotFound}
	}
	// 4. Gate present but disabled (killswitched or not enabled). These are the
	// same fields the evaluator short-circuits on, so reading them is faithful.
	if rules.Enabled(g.Killswitch) || !rules.Enabled(g.Enabled) {
		return core.FlagDetail{Value: false, Reason: core.ReasonOff}
	}
	// 5. Run the canonical evaluator.
	if rules.EvalGate(g, user) {
		return core.FlagDetail{Value: true, Reason: core.ReasonRuleMatch}
	}
	return core.FlagDetail{Value: false, Reason: core.ReasonDefault}
}

// Config returns dynamic config name. Precedence: the request's DevTools
// cookie (unless a programmatic override exists) > programmatic override > the
// blob.
func (f *instance) Config(ctx context.Context, name string) (any, bool) {
	if _, programmatic := f.configOverride(name); !programmatic {
		if v, ok := f.store.RequestOverrides(ctx).Config(name); ok {
			return v, true
		}
	}
	f.rt.Emit("config", name)
	if v, ok := f.configOverride(name); ok {
		return v, true
	}
	flags := f.store.Flags()
	if flags == nil {
		return nil, false
	}
	cfg, ok := flags.Configs[name]
	if !ok {
		return nil, false
	}
	return cfg.Value, true
}

// Killswitch reports whether kill switch name is engaged. A non-empty
// switchKey reads that named per-key switch, falling back to the kill switch's
// top-level value. The request's DevTools cookie overrides the whole-switch
// read only.
func (f *instance) Killswitch(ctx context.Context, name, switchKey string) bool {
	if switchKey == "" {
		if v, ok := f.store.RequestOverrides(ctx).Gate(name); ok {
			return v
		}
	}
	flags := f.store.Flags()
	if flags == nil {
		return false
	}
	entry, ok := flags.Killswitches[name]
	if !ok {
		return false
	}
	if switchKey != "" {
		if v, ok := entry.Switches[switchKey]; ok {
			return rules.Enabled(v)
		}
	}
	if entry.Value != nil {
		return rules.Enabled(entry.Value)
	}
	return rules.Enabled(entry.Enabled)
}

// OverrideFlag forces gate name to value.
func (f *instance) OverrideFlag(name string, value bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.flagOverrides == nil {
		f.flagOverrides = map[string]bool{}
	}
	f.flagOverrides[name] = value
}

// OverrideConfig forces config name to value.
func (f *instance) OverrideConfig(name string, value any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.configOverrides == nil {
		f.configOverrides = map[string]any{}
	}
	f.configOverrides[name] = value
}

// ClearOverrides drops every flag and config override.
func (f *instance) ClearOverrides() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.flagOverrides = nil
	f.configOverrides = nil
}

// Bootstrap fills the SSR payload's Flags and Configs for user. Overrides win.
func (f *instance) Bootstrap(user core.User, b *core.Bootstrap) {
	f.mu.RLock()
	flagOv := make(map[string]bool, len(f.flagOverrides))
	for k, v := range f.flagOverrides {
		flagOv[k] = v
	}
	configOv := make(map[string]any, len(f.configOverrides))
	for k, v := range f.configOverrides {
		configOv[k] = v
	}
	f.mu.RUnlock()

	flags := f.store.Flags()
	if flags == nil {
		return
	}
	for name, g := range flags.Gates {
		if v, ok := flagOv[name]; ok {
			b.Flags[name] = v
			continue
		}
		b.Flags[name] = rules.EvalGate(g, user)
	}
	for name, cfg := range flags.Configs {
		if v, ok := configOv[name]; ok {
			b.Configs[name] = v
			continue
		}
		b.Configs[name] = cfg.Value
	}
}
