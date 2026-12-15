package core

import "sync"

// Doc-23 configure() family + package-level helpers. The documented surface is
// exactly Configure (+ these test/offline siblings) and the bound Client(user);
// the heavyweight Engine stays public but undocumented. These helpers let users
// avoid naming the Engine in tests, overrides, change listeners, and SSR tags.

// installGlobalEngine REPLACES the package-global engine + attribute transform
// (unlike Configure's first-config-wins, the ConfigureFor* siblings replace so a
// test suite can reconfigure between cases). The previous engine's poll timer is
// stopped, and the configureOnce gate is reset so a later Configure can run.
func installGlobalEngine(eng *Engine, attrs func(any) User) *Engine {
	if attrs == nil {
		attrs = identityAttrsFn
	}
	globalEngineMu.Lock()
	if globalEngine != nil {
		globalEngine.Destroy()
	}
	globalEngine = eng
	globalAttrs = attrs
	configureOnce = sync.Once{}
	globalEngineMu.Unlock()
	return eng
}

func applyOverrides(eng *Engine, flags map[string]bool, configs map[string]any, experiments map[string]ExperimentOverride) {
	for name, v := range flags {
		eng.OverrideFlag(name, v)
	}
	for name, v := range configs {
		eng.OverrideConfig(name, v)
	}
	for name, ov := range experiments {
		eng.OverrideExperiment(name, ov.Group, ov.Params)
	}
}

// ConfigureForTesting configures Shipeasy in test mode — a drop-in sibling of
// Configure with no network, ever (no api key needed). Seed the values your code
// under test should see, then read them through the ordinary NewClient(user):
//
//	shipeasy.ConfigureForTesting(shipeasy.TestOptions{Flags: map[string]bool{"new_checkout": true}})
//	c := shipeasy.NewClient(shipeasy.User{"user_id": "u_1"})
//	c.GetFlag("new_checkout") // true
//
// Replaces any previously-configured engine, so tests can reconfigure freely.
func ConfigureForTesting(opts TestOptions) *Engine {
	eng := newLocalEngine(Options{Modules: opts.Modules})
	eng.devOverrides = opts.DevOverrides
	applyOverrides(eng, opts.Flags, opts.Configs, opts.Experiments)
	return installGlobalEngine(eng, opts.Attributes)
}

// ConfigureForOffline configures Shipeasy offline — evaluate the REAL rules from
// an in-memory snapshot or a JSON file, with no network. A drop-in sibling of
// Configure (no api key needed). The Flags/Configs/Experiments overrides are
// layered on top. Replaces any previously-configured engine. Returns an error
// only when reading/parsing a Path snapshot fails.
func ConfigureForOffline(opts OfflineOptions) (*Engine, error) {
	var eng *Engine
	switch {
	case opts.Path != "":
		e, err := NewOfflineClient(opts.Path, opts.Modules...)
		if err != nil {
			return nil, err
		}
		eng = e
	case opts.Snapshot != nil:
		eng = NewOfflineClientFromSnapshot(opts.Snapshot.Flags, opts.Snapshot.Experiments, opts.Modules...)
	default:
		eng = NewOfflineClientFromSnapshot(nil, nil, opts.Modules...)
	}
	applyOverrides(eng, opts.Flags, opts.Configs, opts.Experiments)
	return installGlobalEngine(eng, opts.Attributes), nil
}

// RequireConfigured returns the configured engine, panicking with a clear
// message naming fn when Configure has not run. For modules' package-level
// helpers (T, I18nLocale, …).
func RequireConfigured(fn string) *Engine { return requireGlobal(fn) }

func requireGlobal(fn string) *Engine {
	eng := resolveGlobalEngine()
	if eng == nil {
		panic("shipeasy: " + fn + " called before Configure({APIKey: ...}) (or a ConfigureFor* sibling)")
	}
	return eng
}

// OverrideFlag forces GetFlag(name) -> value on the spot, for the current
// configuration — a quick in-test override layered on top of whatever
// ConfigureForTesting / ConfigureForOffline (or Configure) set up. Wins over the
// blob until ClearOverrides.
func OverrideFlag(name string, value bool) { requireGlobal("OverrideFlag").OverrideFlag(name, value) }

// OverrideConfig forces GetConfig(name) -> value on the spot (see OverrideFlag).
func OverrideConfig(name string, value any) {
	requireGlobal("OverrideConfig").OverrideConfig(name, value)
}

// OverrideExperiment forces GetExperiment(name) to report enrolment in group
// with params on the spot (see OverrideFlag).
func OverrideExperiment(name, group string, params any) {
	requireGlobal("OverrideExperiment").OverrideExperiment(name, group, params)
}

// ClearOverrides drops every on-the-spot flag/config/experiment override —
// INCLUDING the seed from ConfigureForTesting (test mode has no blob beneath, so
// everything reverts to empty-blob defaults). Under ConfigureForOffline the
// snapshot remains and evaluations revert to it.
func ClearOverrides() { requireGlobal("ClearOverrides").ClearOverrides() }

// OnChange registers a listener fired after a background poll fetches NEW data (a
// 200, not a 304). Returns a cancel func. Requires Configure(Options{Poll: true})
// (no poll runs otherwise). Configuration owns the engine; you never touch it.
func OnChange(fn func()) (cancel func()) { return requireGlobal("OnChange").OnChange(fn) }

// BootstrapScriptTag returns the SSR bootstrap <script> tag for a request (no key
// embedded), delegating to the configured global engine — call Configure first.
// Every argument is optional: a nil user renders an anonymous request, and each
// unset TagOptions field falls back to what Configure was given.
func BootstrapScriptTag(user User, opts ...TagOptions) string {
	return requireGlobal("BootstrapScriptTag").BootstrapScriptTag(user, opts...)
}

// DevtoolsScriptTag returns the devtools overlay <script> tag (hosted
// se-devtools.js; opens with Shift+Alt+S or ?se=1), delegating to the configured
// global engine — call Configure first. Every argument is optional: with no
// options the tag carries the ProjectID, ClientKey and CDNBaseURL passed to
// Configure.
func DevtoolsScriptTag(opts ...TagOptions) string {
	return requireGlobal("DevtoolsScriptTag").DevtoolsScriptTag(opts...)
}
