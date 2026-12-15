package core

import (
	"context"
	"fmt"
	"net/http"
)

// Module is one feature module of the SDK. Each lives in its own package and
// exports a Module value to list in Options.Modules:
//
//	core.Configure(core.Options{
//	    APIKey:  os.Getenv("SHIPEASY_SERVER_KEY"),
//	    Modules: []core.Module{flags.Module, seerrors.Module},
//	})
//
// Core never imports a module package: it reaches a module only through the
// instance Start returns, by name. Application code never implements Module.
type Module interface {
	// Name is the module's registry name ("flags", "experiments", "events",
	// "errors", "i18n", "bugreports").
	Name() string
	// Start builds the module's per-engine instance. Called once per engine,
	// while it is built, for every listed module.
	Start(rt *Runtime) any
}

// moduleInfo names the import path and the Options.Modules entry for each
// module, so a missing-module warning says exactly what to add.
var moduleInfo = map[string][2]string{
	"flags":       {"github.com/shipeasy-ai/sdk-go/flags", "flags.Module"},
	"experiments": {"github.com/shipeasy-ai/sdk-go/experiments", "experiments.Module"},
	"events":      {"github.com/shipeasy-ai/sdk-go/events", "events.Module"},
	"errors":      {"github.com/shipeasy-ai/sdk-go/errors", "errors.Module"},
	"i18n":        {"github.com/shipeasy-ai/sdk-go/i18n", "i18n.Module"},
	"bugreports":  {"github.com/shipeasy-ai/sdk-go/bugreports", "bugreports.Module"},
}

// MissingModuleMessage is the warning logged when api is called on an engine
// that was not configured with module.
func MissingModuleMessage(module, api string) string {
	info, ok := moduleInfo[module]
	if !ok {
		return fmt.Sprintf("%s needs the %s module, which is not configured — returning the default", api, module)
	}
	return fmt.Sprintf("%s needs the %s module, which is not configured — import %q and add %s to Options.Modules; returning the default", api, module, info[0], info[1])
}

// attach starts every listed module on this engine. nil ⇒ none, with a warning
// (a core-only configure that lists nothing is almost always a mistake); an
// explicit empty list stays quiet. A nil entry or a repeated name is dropped.
func (c *Engine) attach(mods []Module) {
	c.modules = map[string]any{}
	c.rt = &Runtime{e: c}
	if mods == nil {
		c.logf(LogLevelWarn, "no modules configured — list the ones you use in Options.Modules (e.g. flags.Module, errors.Module), or import github.com/shipeasy-ai/sdk-go for all of them")
		return
	}
	for _, m := range mods {
		if m == nil {
			c.logf(LogLevelWarn, "Options.Modules has a nil entry — ignored")
			continue
		}
		name := m.Name()
		if _, dup := c.modules[name]; dup {
			continue
		}
		c.modules[name] = m.Start(c.rt)
		c.moduleOrder = append(c.moduleOrder, name)
	}
}

// warnOnce logs msg at warn the first time key is seen on this engine.
func (c *Engine) warnOnce(key, msg string) {
	c.warnMu.Lock()
	if c.warned == nil {
		c.warned = map[string]struct{}{}
	}
	if _, done := c.warned[key]; done {
		c.warnMu.Unlock()
		return
	}
	c.warned[key] = struct{}{}
	c.warnMu.Unlock()
	c.logf(LogLevelWarn, "%s", msg)
}

// warnMissing logs ONE warning per module + API naming what to add.
func (c *Engine) warnMissing(module, api string) {
	c.warnOnce("module:"+module+":"+api, MissingModuleMessage(module, api))
}

// module returns the named module's instance, or nil when it is not configured.
func (c *Engine) module(name string) any {
	if c == nil {
		return nil
	}
	return c.modules[name]
}

// HasModule reports whether the named module was configured on this engine.
func (c *Engine) HasModule(name string) bool { return c.module(name) != nil }

// ---- the per-module APIs core delegates to ----
//
// Unexported: modules satisfy them structurally, so core imports no module.

type flagsAPI interface {
	FlagDetail(ctx context.Context, name string, user User) FlagDetail
	Config(ctx context.Context, name string) (any, bool)
	Killswitch(ctx context.Context, name, switchKey string) bool
	OverrideFlag(name string, value bool)
	OverrideConfig(name string, value any)
}

type experimentsAPI interface {
	Assign(ctx context.Context, universe string, user User) Assignment
	OverrideExperiment(name, group string, params any)
}

type eventsAPI interface {
	Track(userID, eventName string, properties map[string]any)
}

type overrideClearer interface{ ClearOverrides() }

type bootstrapper interface{ Bootstrap(user User, b *Bootstrap) }

func (c *Engine) flagsMod(api string) flagsAPI {
	if f, ok := c.module("flags").(flagsAPI); ok {
		return f
	}
	c.warnMissing("flags", api)
	return nil
}

func (c *Engine) experimentsMod(api string) experimentsAPI {
	if x, ok := c.module("experiments").(experimentsAPI); ok {
		return x
	}
	c.warnMissing("experiments", api)
	return nil
}

func (c *Engine) eventsMod(api string) eventsAPI {
	if ev, ok := c.module("events").(eventsAPI); ok {
		return ev
	}
	c.warnMissing("events", api)
	return nil
}

// ---- Runtime: what a module may use of its engine ----

// Runtime is a module's handle on its engine: logging, telemetry, the network
// gate, the /collect transport, feed registration and per-engine shared state.
// It exists for module implementations; application code never needs it.
type Runtime struct{ e *Engine }

// RuntimeOf returns the module runtime of e. For module implementations.
func RuntimeOf(e *Engine) *Runtime {
	if e == nil {
		return nil
	}
	return e.rt
}

// Engine returns the engine this runtime belongs to.
func (rt *Runtime) Engine() *Engine { return rt.e }

// Instance returns the named module's instance on this engine, or nil.
func (rt *Runtime) Instance(name string) any { return rt.e.module(name) }

// Options returns the options the engine was built with.
func (rt *Runtime) Options() Options { return rt.e.opts }

// Logf logs at level through the engine's leveled logger.
func (rt *Runtime) Logf(level, format string, args ...any) { rt.e.logf(level, format, args...) }

// WarnOnce logs msg at warn the first time key is seen on this engine.
func (rt *Runtime) WarnOnce(key, msg string) { rt.e.warnOnce(key, msg) }

// WarnMissing logs one warning per module + api naming what to configure.
func (rt *Runtime) WarnMissing(module, api string) { rt.e.warnMissing(module, api) }

// Emit fires one usage-telemetry beacon for an evaluation (deduped, async).
func (rt *Runtime) Emit(feature, resource string) { rt.e.telemetry.emit(feature, resource) }

// LocalMode reports whether the engine makes no network calls at all.
func (rt *Runtime) LocalMode() bool { return rt.e.localMode }

// Initialized reports whether the first fetch completed (always true for test
// and offline engines).
func (rt *Runtime) Initialized() bool { return rt.e.initialized.Load() }

// Env is the published env reported on events ("prod" by default).
func (rt *Runtime) Env() string { return rt.e.env }

// DevOverrides reports whether the unsigned se_ov_dev cookie is honored.
func (rt *Runtime) DevOverrides() bool { return rt.e.devOverrides }

// HTTPClient is the engine's HTTP client.
func (rt *Runtime) HTTPClient() *http.Client { return rt.e.http }

// BaseURL is the edge API origin (Options.BaseURL, else https://api.shipeasy.ai).
func (rt *Runtime) BaseURL() string { return rt.e.baseURL }

// StripPrivate drops Options.PrivateAttributes keys from an outbound bag.
func (rt *Runtime) StripPrivate(props map[string]any) map[string]any {
	return rt.e.stripPrivate(props)
}

// PostCollect fire-and-forgets body to POST /collect with the server key. A
// no-op in local mode; a failure is logged at warn as "<what> failed".
func (rt *Runtime) PostCollect(body []byte, what string) {
	if rt.e.localMode {
		return
	}
	go func() {
		if err := rt.e.post("/collect", body); err != nil {
			rt.e.logf(LogLevelWarn, "%s failed: %v", what, err)
		}
	}()
}

// AddFeed registers an SDK endpoint to fetch on Init and on every poll; load
// parses a fresh 200 body. Registering a path twice keeps the first loader.
// Only engines whose modules register a feed fetch or poll at all.
func (rt *Runtime) AddFeed(path string, load func(body []byte) error) { rt.e.addFeed(path, load) }

// Shared returns the per-engine value under key, creating it once with create.
// Modules that share internal state (flags and experiments share the rules
// store) meet here.
func (rt *Runtime) Shared(key string, create func() any) any {
	rt.e.sharedMu.Lock()
	defer rt.e.sharedMu.Unlock()
	if rt.e.shared == nil {
		rt.e.shared = map[string]any{}
	}
	if v, ok := rt.e.shared[key]; ok {
		return v
	}
	v := create()
	rt.e.shared[key] = v
	return v
}

// CDNBase resolves the CDN origin for a tag or a strings fetch: the per-call
// override, else Options.CDNBaseURL, else https://cdn.shipeasy.ai.
func (rt *Runtime) CDNBase(override string) string { return rt.e.cdnBaseFor(override) }

// Profile resolves the i18n profile: the per-call override, else
// Options.Profile, else "en:prod".
func (rt *Runtime) Profile(override string) string { return rt.e.profileFor(override) }

// ClientKey resolves the PUBLIC client key: the per-call override, else
// Options.ClientKey.
func (rt *Runtime) ClientKey(override string) string { return rt.e.clientKeyFor(override) }

// WarnMissingTagSetting logs once per (helper, setting) when value is empty.
func (rt *Runtime) WarnMissingTagSetting(fnName, setting, value string) {
	rt.e.warnMissingTagSetting(fnName, setting, value)
}

// RequestMemo returns the value compute derives from the request's raw
// override headers (parked by Middleware / WithRequestOverrides), computed at
// most once per request, engine and key. nil when ctx carries no request scope.
func (rt *Runtime) RequestMemo(ctx context.Context, key string, compute func(cookieHeader, overridesHeader string) any) any {
	return requestMemo(ctx, rt.e, key, compute)
}
