package shipeasy

import (
	"github.com/shipeasy-ai/sdk-go/core"
	"github.com/shipeasy-ai/sdk-go/internal/rules"
	"github.com/shipeasy-ai/sdk-go/internal/seewire"
	"github.com/shipeasy-ai/sdk-go/internal/testhooks"
)

// Test-only names for the internals the barrel's tests seed and inspect. The
// implementation lives in core, the module packages and internal/rules; these
// aliases keep the integration tests reading as they did before the split.
type (
	gate           = rules.Gate
	rule           = rules.Rule
	stackEntry     = rules.StackEntry
	experiment     = rules.Experiment
	group          = rules.Group
	universe       = rules.Universe
	universeParam  = rules.UniverseParam
	cohortOverride = rules.CohortOverride
	flagsBlob      = rules.FlagsBlob
	expsBlob       = rules.ExpsBlob
	killswitch     = rules.Killswitch
	seeEvent       = seewire.Event
)

// nativeEnvVars mirrors core's runtime env-var precedence list.
var nativeEnvVars = []string{"SHIPEASY_ENV", "APP_ENV", "GO_ENV", "ENV"}

func store(e *Engine) *rules.Store { return rules.Attach(core.RuntimeOf(e.Engine), true) }

// setFlags / setExps load a blob straight into the engine's rules store and
// mark the engine initialized, as a completed fetch would.
func setFlags(e *Engine, b *flagsBlob) {
	store(e).SetFlags(b)
	testhooks.MarkInitialized(e.Engine)
}

func setExps(e *Engine, b *expsBlob) {
	store(e).SetExps(b)
	testhooks.MarkInitialized(e.Engine)
}

func isLocal(e *Engine) bool            { return testhooks.LocalMode(e.Engine) }
func telemetryOff(e *Engine) bool       { return testhooks.TelemetryDisabled(e.Engine) }
func logLevelOf(e *Engine) string       { return testhooks.LogLevel(e.Engine) }
func setDevOverrides(e *Engine, v bool) { testhooks.DevOverrides(e.Engine, v) }

func evalGate(g gate, u User) bool { return rules.EvalGate(g, u) }

func resetGlobalsForTest() { testhooks.ResetGlobals() }

// installGlobalEngine installs eng as the Configured engine (attrs nil ⇒
// identity), replacing the previous one, as the ConfigureFor* siblings do.
func installGlobalEngine(eng *Engine, attrs func(any) User) *Engine {
	if attrs != nil {
		panic("installGlobalEngine: test helper supports the identity transform only")
	}
	testhooks.InstallGlobal(eng.Engine)
	return eng
}

func clientAttrs(c *Client) User { return User(testhooks.ClientAttributes(c)) }
func apiKeyOf(e *Engine) string  { return testhooks.APIKey(e.Engine) }

// clientFor binds user to eng directly, without touching the global engine.
func clientFor(eng *Engine, user User) *Client {
	return testhooks.NewClientFor(eng.Engine, user).(*Client)
}

func boolPtr(b bool) *bool { return &b }

// localEngine is a network-off engine built from opts (so option-driven state —
// tag defaults, sticky store, log level — applies), already initialized.
func localEngine(opts Options) *Engine {
	opts.IsNetworkEnabled = boolPtr(false)
	e := NewEngine(opts)
	testhooks.MarkInitialized(e.Engine)
	return e
}

// saltPrefix is the 8-char sticky reshuffle key (mirrors internal/rules).
func saltPrefix(salt string) string {
	if len(salt) <= 8 {
		return salt
	}
	return salt[:8]
}

var (
	seeDefaultSubject = seewire.DefaultSubject
	seeDefaultOutcome = seewire.DefaultOutcome
	sanitizeExtras    = seewire.SanitizeExtras
)
