package shipeasy

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const defaultBaseURL = "https://api.shipeasy.ai"

//go:embed VERSION
var versionFile string

// SDKVersion is the SDK's own version, read from the VERSION file at build time
// (the same VERSION the publish workflow self-tags from). Reported as
// sdk_version on see() error events.
var SDKVersion = strings.TrimSpace(versionFile)

type Engine struct {
	apiKey       string
	baseURL      string
	http         *http.Client
	mu           sync.RWMutex
	flags        *flagsBlob
	exps         *expsBlob
	flagsETag    string
	expsETag     string
	pollInterval time.Duration
	stop         chan struct{}
	once         sync.Once
	initialized  bool
	telemetry    *telemetry

	// env is the published env (e.g. "prod"), reported on see() error events.
	env string
	// seeLimiter bounds see() network chatter (30s dedup + 25/process cap).
	seeLimiter *seeLimiter

	// localMode is set by NewTestClient: Init/InitOnce never fetch and Track
	// is a no-op, so the client does zero network and is usable immediately.
	localMode bool
	// Local overrides win over fetched data in the getters. Guarded by mu
	// (the same RWMutex that protects flags/exps).
	flagOverrides   map[string]bool
	configOverrides map[string]any
	expOverrides    map[string]ExperimentResult

	// changeListeners fire after a background poll fetches NEW data (a 200, not
	// a 304). Guarded by mu. Never fired in localMode.
	changeListeners map[int]func()
	nextListenerID  int

	// privateAttributes are stripped from every outbound /collect event's
	// properties (LD/Statsig parity). Server eval is local, so private attrs
	// never egress for evaluation; the only egress is Track/LogExposure.
	privateAttributes []string
	// stickyStore, when set, locks in experiment assignments per bucketing unit
	// so a later weight/allocation change can't reshuffle an enrolled user
	// (a salt change still reshuffles). Absent ⇒ deterministic, unchanged.
	stickyStore StickyBucketStore

	// exposureSeen dedups auto-logged exposures across assign() calls in one
	// process (uid:experiment:group). Bounded — cleared at ~5000 entries — so
	// repeated assign() calls in a long-running server don't spam /collect.
	// Guarded by exposureMu.
	exposureSeen map[string]struct{}
	exposureMu   sync.Mutex

	// logLevel is the resolved verbosity threshold (one of the logLevel* keys).
	// A message logged at level L via logf is emitted iff logRank[level] <=
	// logRank[logLevel]. Set in NewEngine (defaults to "warn" when empty).
	logLevel string

	// SSR tag defaults from Options. The tag helpers (i18n / bootstrap /
	// devtools) take every value from here unless the callsite passes one, so a
	// template calls shipeasy.I18nScriptTag() with no arguments at all.
	// clientKey is the PUBLIC client key — never the server key, which must not
	// reach a browser.
	clientKey  string
	profile    string
	projectID  string
	cdnBaseURL string
	// warnedTagSettings dedups the "no client key / project id" warning per
	// (helper, setting): a tag helper runs on every render and one
	// misconfiguration must not log a line per request. Guarded by exposureMu.
	warnedTagSettings map[string]struct{}

	// i18nCache holds fetched i18n strings blobs per (client key, CDN, profile)
	// for i18nCacheTTL (0 ⇒ DefaultI18nCacheTTL, negative ⇒ no caching).
	// Guarded by i18nMu.
	i18nCache    map[string]*i18nEntry
	i18nCacheTTL time.Duration
	i18nMu       sync.Mutex

	// devOverrides is true only when Options.DevOverrides was set AND the process
	// is non-production: the unsigned se_ov_dev cookie is then honored.
	devOverrides bool
}

// Log levels for Options.LogLevel / Engine.logf, ordered
// silent < error < warn < info < debug. A message at level L is emitted iff the
// configured level is >= L. Empty or unknown values resolve to the default,
// "warn".
const (
	LogLevelSilent = "silent"
	LogLevelError  = "error"
	LogLevelWarn   = "warn"
	LogLevelInfo   = "info"
	LogLevelDebug  = "debug"

	defaultLogLevel = LogLevelWarn
)

// logRank maps a log level to its numeric verbosity. Higher = noisier.
var logRank = map[string]int{
	LogLevelSilent: 0,
	LogLevelError:  1,
	LogLevelWarn:   2,
	LogLevelInfo:   3,
	LogLevelDebug:  4,
}

// resolveLogLevel normalizes an Options.LogLevel value: empty or unknown → the
// default ("warn").
func resolveLogLevel(level string) string {
	if _, ok := logRank[level]; ok {
		return level
	}
	return defaultLogLevel
}

// logf emits a "[shipeasy] "-prefixed message via the standard logger only when
// the message's level is at or below the engine's configured verbosity. It is
// the single leveled gate every production log call site funnels through so the
// LogLevel option can silence network/decode chatter.
func (c *Engine) logf(level, format string, args ...any) {
	if logRank[level] <= logRank[c.logLevel] {
		log.Printf("[shipeasy] "+format, args...)
	}
}

// pkgDefaultLogLevel backs pkgLogf, the leveled logger for package-level call
// sites that run before any Engine exists (the pre-engine See() no-op and
// Configure's fetch goroutines). It defaults to "warn", matching the engine
// default.
var pkgDefaultLogLevel = defaultLogLevel

// pkgLogf is the engine-less analog of Engine.logf for package-level call sites
// that fire before an Engine is available.
func pkgLogf(level, format string, args ...any) {
	if logRank[level] <= logRank[pkgDefaultLogLevel] {
		log.Printf("[shipeasy] "+format, args...)
	}
}

type Options struct {
	APIKey  string
	BaseURL string
	HTTP    *http.Client
	// Env is the published env reported in usage telemetry (defaults to "prod").
	Env string
	// IsNetworkEnabled is the master egress switch: it controls whether the SDK
	// makes ANY outbound request at all (flag/experiment/config fetch, Track,
	// exposure logging, internal error reports, AND usage telemetry). When false
	// the SDK is fully offline — reads return in-code defaults / Override* values
	// and nothing is sent.
	//
	// It is a *bool so an explicit false is distinguishable from "unset" (nil):
	//   - nil (unset) ⇒ environment-derived DEFAULT (see isProductionEnv): ON in
	//     production, OFF in every other environment. So a dev machine or CI run of
	//     an app that embeds the SDK never phones home unless it opts in.
	//   - &true / &false ⇒ that explicit value, always.
	//
	// Test/offline engines (NewTestClient / NewOfflineClient) are always offline
	// regardless of this option.
	IsNetworkEnabled *bool
	// IsTrackingEnabled controls per-evaluation usage telemetry / beacons — the
	// SDK's "any outside logging". Like IsNetworkEnabled it is a *bool so an
	// explicit false is distinguishable from "unset" (nil):
	//   - nil (unset) ⇒ environment-derived DEFAULT: ON in production, OFF
	//     elsewhere (same inference as IsNetworkEnabled).
	//   - &true / &false ⇒ that explicit value, always.
	//
	// It is forced OFF whenever the network master switch is off. For back-compat
	// DisableTelemetry: true still forces telemetry off regardless of this option.
	IsTrackingEnabled *bool
	// DisableTelemetry turns off per-evaluation usage beacons. DEPRECATED: prefer
	// IsTrackingEnabled. When true it still forces telemetry OFF (back-compat).
	// When false (the zero value) telemetry follows IsTrackingEnabled / the
	// environment-derived default — it no longer forces telemetry ON.
	DisableTelemetry bool
	// DisableInternalErrorReporting turns off the SDK's internal self-monitoring
	// channel (ON by default). When a runtime read swallows one of the SDK's OWN
	// internal errors (an "on our end" bug), the SDK ships a structured see event
	// to Shipeasy's OWN project so the SDK team can track SDK bugs centrally —
	// separate from your See() dashboard. Set true to suppress it entirely. It is
	// always off in test/offline mode regardless of this flag.
	DisableInternalErrorReporting bool
	// TelemetryURL overrides the beacon host (defaults to defaultTelemetryURL).
	TelemetryURL string
	// PrivateAttributes are event property keys stripped from every outbound
	// /collect payload (LD/Statsig parity). They never reach the network via
	// Track or LogExposure. Server evaluation is local, so they never egress
	// for evaluation either.
	PrivateAttributes []string
	// StickyStore, when supplied, makes experiment assignment sticky per
	// bucketing unit: an enrolled user keeps their group across weight and
	// allocation changes (a salt change still reshuffles). Absent ⇒ today's
	// deterministic behaviour. Use NewInMemoryStickyStore or a custom store.
	StickyStore StickyBucketStore
	// Attributes is an optional transform from the caller's own user value
	// (any shape) to the Shipeasy attribute map (User) used for every
	// evaluation. It is consumed by Configure + the bound Client(user) handle
	// (see configure.go); NewEngine itself ignores it. Default = identity.
	Attributes func(any) User
	// Poll, when true, makes Configure start the background poll internally
	// (initial fetch + periodic refresh) for a long-running server, so flags
	// stay fresh without a redeploy. Default false: Configure does a one-shot
	// fire-and-forget fetch (serverless-friendly). Either way you never call
	// Init yourself — Configure owns the fetch lifecycle. NewEngine ignores it.
	Poll bool
	// NoInitialFetch, when true, suppresses even the one-shot fetch in Configure
	// (the init=false escape hatch). Ignored when Poll is true. NewEngine
	// ignores it. Default false.
	NoInitialFetch bool
	// LogLevel sets the SDK's own log verbosity. One of "silent", "error",
	// "warn", "info", "debug" (ordered silent < error < warn < info < debug); a
	// message at level L is logged iff LogLevel >= L. Empty or unknown values
	// resolve to the default, "warn". Used to quiet the SDK's fire-and-forget
	// network/decode chatter (Track/LogExposure/see()/poll failures) in
	// production without wrapping the standard logger.
	LogLevel string
	// ClientKey is the PUBLIC client key (sdk_client_...) the SSR i18n and
	// devtools tags carry. It never authenticates a read — it is only what the
	// browser bundles use. NEVER put the server key here.
	ClientKey string
	// DevOverrides opts in to the UNSIGNED dev-only `se_ov_dev` URL override
	// cookie (what the browser SDK writes for ?se_gate_x=true outside
	// production). Honored only when true AND the process is non-production
	// (isProductionEnv); set in a production process it is ignored with one
	// warning. Default false.
	DevOverrides bool
	// Profile is the default i18n profile the SSR tags carry (e.g. "en:prod").
	Profile string
	// ProjectID is your Shipeasy project id (proj_...), read by DevtoolsScriptTag.
	ProjectID string
	// CDNBaseURL overrides the CDN origin the SSR tags are built against
	// (defaults to https://cdn.shipeasy.ai). T / I18nHeadTags fetch the i18n
	// strings from the same origin.
	CDNBaseURL string
	// I18nCacheTTL is how long T / I18nLocale / I18nInlineData reuse a fetched
	// i18n strings blob per profile before refetching. 0 ⇒ 60s
	// (DefaultI18nCacheTTL); negative ⇒ no caching (every read fetches).
	I18nCacheTTL time.Duration
}

// NewEngine constructs the heavyweight evaluation engine: it owns the api key,
// the blob cache, the poll timer, telemetry, and the see()/error surface. It is
// the type that used to be called Client (renamed in 0.8.0). Most callers should
// prefer the package-level Configure(...) + the bound Client(user) handle; reach
// for NewEngine directly only when you need an explicitly-managed engine
// instance (e.g. multiple engines in one process, or full control over Init).
func NewEngine(opts Options) *Engine {
	base := opts.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	hc := opts.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	env := opts.Env
	if env == "" {
		env = "prod"
	}
	telemetryURL := opts.TelemetryURL
	if telemetryURL == "" {
		telemetryURL = defaultTelemetryURL
	}

	// Environment-derived egress defaults. Both the master network switch and
	// usage telemetry default ON in production and OFF everywhere else; an
	// explicit option (a non-nil *bool) always overrides.
	prod := isProductionEnv(env)
	// Master network gate. nil ⇒ prod-on default; else the explicit value. When
	// off, the engine runs in localMode: no fetch, no Track, no exposure, no
	// see() egress, no poll, no internal report, no telemetry.
	networkEnabled := prod
	if opts.IsNetworkEnabled != nil {
		networkEnabled = *opts.IsNetworkEnabled
	}
	// Telemetry gate. Off whenever the network is off; else honour an explicit
	// IsTrackingEnabled, else default prod-on. DisableTelemetry: true still forces
	// it off (deprecated back-compat).
	trackingEnabled := prod
	if opts.IsTrackingEnabled != nil {
		trackingEnabled = *opts.IsTrackingEnabled
	}
	telemetryDisabled := !networkEnabled || !trackingEnabled || opts.DisableTelemetry

	c := &Engine{
		apiKey:            opts.APIKey,
		baseURL:           base,
		http:              hc,
		pollInterval:      30 * time.Second,
		stop:              make(chan struct{}),
		telemetry:         newTelemetry(telemetryURL, opts.APIKey, "server", env, telemetryDisabled, hc),
		privateAttributes: opts.PrivateAttributes,
		stickyStore:       opts.StickyStore,
		env:               env,
		localMode:         !networkEnabled,
		seeLimiter:        newSeeLimiter(),
		logLevel:          resolveLogLevel(opts.LogLevel),
		clientKey:         opts.ClientKey,
		profile:           opts.Profile,
		projectID:         opts.ProjectID,
		cdnBaseURL:        opts.CDNBaseURL,
		i18nCacheTTL:      opts.I18nCacheTTL,
	}
	if opts.DevOverrides {
		if prod {
			c.logf(LogLevelWarn, "DevOverrides ignored: this process looks like production")
		} else {
			c.devOverrides = true
		}
	}
	// Register this engine as the default backing the package-level see()
	// funcs (last constructed wins — the server-SDK analog of shipeasy({key})).
	SetDefaultEngine(c)
	// Wire the internal self-monitoring channel (SDK bugs "on our end"). Enabled
	// by default; opt out via DisableInternalErrorReporting. Forced off when the
	// network is disabled (localMode / non-prod default). NewEngine builds a real
	// (networking) engine — the test/offline engines are struct literals that
	// bypass this, so the channel stays inert there. Mirrors setLogLevel /
	// SetDefaultEngine carrying process-wide context from the constructor.
	setInternalReportContext(SDKVersion, networkEnabled && !opts.DisableInternalErrorReporting)
	return c
}

func (c *Engine) Init(ctx context.Context) error {
	if c.localMode {
		return nil
	}
	if _, err := c.fetchAll(ctx); err != nil {
		return err
	}
	c.initialized = true
	go c.pollLoop()
	return nil
}

func (c *Engine) InitOnce(ctx context.Context) error {
	if c.localMode || c.initialized {
		return nil
	}
	if _, err := c.fetchAll(ctx); err != nil {
		return err
	}
	c.initialized = true
	return nil
}

func (c *Engine) Destroy() {
	c.once.Do(func() { close(c.stop) })
}

// Exported evaluation reasons returned in FlagDetail.Reason. They explain why
// GetFlagDetail produced its value without exposing the canonical evaluator.
const (
	// ReasonClientNotReady means Init/InitOnce has not completed, so no flag
	// blob is available yet. Value is false.
	ReasonClientNotReady = "CLIENT_NOT_READY"
	// ReasonFlagNotFound means the gate is absent from the loaded blob. Value is
	// false.
	ReasonFlagNotFound = "FLAG_NOT_FOUND"
	// ReasonOff means the gate exists but is disabled (or killswitched). Value is
	// false.
	ReasonOff = "OFF"
	// ReasonOverride means a local override (OverrideFlag) supplied the value,
	// short-circuiting evaluation and telemetry.
	ReasonOverride = "OVERRIDE"
	// ReasonRuleMatch means the gate evaluated to true for this user.
	ReasonRuleMatch = "RULE_MATCH"
	// ReasonDefault means the gate evaluated to false for this user (rules did
	// not match, or the user fell outside the rollout).
	ReasonDefault = "DEFAULT"
)

// FlagDetail is the result of GetFlagDetail: the boolean value plus a stable,
// exported reason explaining how it was reached.
type FlagDetail struct {
	Value  bool
	Reason string
}

// recoverRead is a defensive last resort for the RUNTIME read methods. Deferred
// with a pointer to the method's named return, it catches any unexpected panic
// in the hot read path, logs it at "error", and leaves the named return at its
// already-set documented safe default so the panic never reaches the caller.
// The read paths are panic-safe by construction (comma-ok everywhere); this only
// exists so a future regression can never take down a request.
func recoverRead[T any](c *Engine, name string, def *T) {
	if r := recover(); r != nil {
		c.logf(LogLevelError, "%s panicked, returning safe default: %v", name, r)
		_ = def // def already holds the documented safe default
		// A panic recovered here is by definition "on our end" — an internal SDK
		// failure, not the caller's — so in addition to logging locally it is
		// self-reported to Shipeasy's own project (fire-and-forget, never panics).
		// name doubles as the stable issue subject so occurrences of the same bug
		// dedupe. No-op in localMode / when opted out (see setInternalReportContext).
		reportInternalError(name, r)
	}
}

// GetFlagDetail evaluates a flag and reports why. The reason is computed at the
// boundary without touching the canonical evaluator. Telemetry for the "gate"
// resource is emitted exactly once here for steps 2-5, and never for an
// OVERRIDE (which short-circuits before telemetry, matching GetFlag's override
// path). It never panics into the caller: any unexpected panic is recovered,
// logged, and the documented safe default (Value:false, Reason:CLIENT_NOT_READY)
// is returned.
func (c *Engine) GetFlagDetail(name string, user User) (result FlagDetail) {
	result = FlagDetail{Value: false, Reason: ReasonClientNotReady}
	defer recoverRead(c, "GetFlagDetail", &result)
	return c.getFlagDetail(name, user)
}

func (c *Engine) getFlagDetail(name string, user User) FlagDetail {
	// 1. Override wins, short-circuit before telemetry.
	c.mu.RLock()
	if v, ok := c.flagOverrides[name]; ok {
		c.mu.RUnlock()
		return FlagDetail{Value: v, Reason: ReasonOverride}
	}
	flags := c.flags
	initialized := c.initialized
	c.mu.RUnlock()

	c.telemetry.emit("gate", name)

	// 2. Not initialized / no blob loaded yet.
	if !initialized || flags == nil {
		return FlagDetail{Value: false, Reason: ReasonClientNotReady}
	}
	// 3. Gate not present in the blob.
	g, ok := flags.Gates[name]
	if !ok {
		return FlagDetail{Value: false, Reason: ReasonFlagNotFound}
	}
	// 4. Gate present but disabled (killswitched or not enabled). These are the
	// same fields evalGate short-circuits on, so reading them here is faithful.
	if enabled(g.Killswitch) || !enabled(g.Enabled) {
		return FlagDetail{Value: false, Reason: ReasonOff}
	}
	// 5. Run the canonical evaluator.
	v := evalGate(g, user)
	if v {
		return FlagDetail{Value: true, Reason: ReasonRuleMatch}
	}
	return FlagDetail{Value: false, Reason: ReasonDefault}
}

// GetFlag evaluates a gate. It never panics into the caller: an unexpected panic
// is recovered, logged, and the documented safe default (false) is returned.
func (c *Engine) GetFlag(name string, user User) (result bool) {
	defer recoverRead(c, "GetFlag", &result)
	return c.GetFlagDetail(name, user).Value
}

// GetFlagOr returns def only when the flag CANNOT be evaluated — the client is
// not initialized (CLIENT_NOT_READY) or the gate is absent (FLAG_NOT_FOUND).
// When the flag evaluates (including to false), the evaluated value is returned.
// It never panics into the caller: an unexpected panic is recovered, logged, and
// def is returned.
func (c *Engine) GetFlagOr(name string, user User, def bool) (result bool) {
	result = def
	defer recoverRead(c, "GetFlagOr", &result)
	d := c.GetFlagDetail(name, user)
	if d.Reason == ReasonClientNotReady || d.Reason == ReasonFlagNotFound {
		return def
	}
	return d.Value
}

// GetConfigOr returns the config value, or def when the config key is absent.
// GetConfig remains the (value, ok) form. It never panics into the caller: an
// unexpected panic is recovered, logged, and def is returned.
func (c *Engine) GetConfigOr(name string, def any) (result any) {
	result = def
	defer recoverRead(c, "GetConfigOr", &result)
	if v, ok := c.GetConfig(name); ok {
		return v
	}
	return def
}

// GetConfig returns a dynamic config value. It never panics into the caller: an
// unexpected panic is recovered, logged, and the documented safe default
// (nil, false) is returned.
func (c *Engine) GetConfig(name string) (value any, ok bool) {
	value, ok = nil, false
	defer recoverRead(c, "GetConfig", &value)
	return c.getConfig(name)
}

func (c *Engine) getConfig(name string) (any, bool) {
	c.telemetry.emit("config", name)
	c.mu.RLock()
	defer c.mu.RUnlock()
	if v, ok := c.configOverrides[name]; ok {
		return v, true
	}
	if c.flags == nil {
		return nil, false
	}
	cfg, ok := c.flags.Configs[name]
	if !ok {
		return nil, false
	}
	return cfg.Value, true
}

// GetKillswitch reports whether kill switch name is engaged (the feature is
// killed). In this SDK kill switches ride the flags blob alongside gates;
// GetKillswitch reads that same signal at the boundary. With a non-empty
// switchKey it reports a named per-key override (the dashboard "switches"
// feature) when present, falling back to the kill switch's top-level value
// otherwise. Returns false (not killed) when the engine isn't initialized or the
// switch is absent. It never panics into the caller: an unexpected panic is
// recovered, logged, and the documented safe default (false) is returned.
func (c *Engine) GetKillswitch(name string, switchKey string) (result bool) {
	defer recoverRead(c, "GetKillswitch", &result)
	return c.getKillswitch(name, switchKey)
}

func (c *Engine) getKillswitch(name string, switchKey string) bool {
	c.mu.RLock()
	flags := c.flags
	c.mu.RUnlock()
	if flags == nil {
		return false
	}
	entry, ok := flags.Killswitches[name]
	if !ok {
		return false
	}
	if switchKey != "" {
		if v, ok := entry.Switches[switchKey]; ok {
			return enabled(v)
		}
	}
	if entry.Value != nil {
		return enabled(entry.Value)
	}
	return enabled(entry.Enabled)
}

// stripPrivate drops every key named in privateAttributes from an outbound
// properties bag. Returns the input unchanged when there's nothing to strip.
func (c *Engine) stripPrivate(props map[string]any) map[string]any {
	if len(props) == 0 || len(c.privateAttributes) == 0 {
		return props
	}
	out := make(map[string]any, len(props))
	for k, v := range props {
		private := false
		for _, p := range c.privateAttributes {
			if k == p {
				private = true
				break
			}
		}
		if !private {
			out[k] = v
		}
	}
	return out
}

func (c *Engine) Track(userID, eventName string, properties map[string]any) {
	if c.localMode {
		return
	}
	event := map[string]any{
		"type":       "metric",
		"event_name": eventName,
		"user_id":    userID,
		"ts":         time.Now().UnixMilli(),
	}
	if safe := c.stripPrivate(properties); len(safe) > 0 {
		event["properties"] = safe
	}
	body, err := json.Marshal(map[string]any{"events": []any{event}})
	if err != nil {
		return
	}
	go func() {
		if err := c.post("/collect", body); err != nil {
			c.logf(LogLevelWarn, "track failed: %v", err)
		}
	}()
}

// postExposure POSTs a single exposure for an enrolled (user, experiment, group).
// Deduped per process (bounded set) so repeated assign() calls in one server
// don't spam /collect. Fire-and-forget; no-op in localMode. This is how
// assignUniverse auto-logs — the browser's auto-exposure parity for SSR.
func (c *Engine) postExposure(user User, experimentName, group string) {
	if c.localMode {
		return
	}
	uid := ""
	if v, ok := user["user_id"]; ok && v != nil {
		uid = fmt.Sprintf("%v", v)
	} else if v, ok := user["anonymous_id"]; ok && v != nil {
		uid = fmt.Sprintf("%v", v)
	}
	dedupKey := uid + ":" + experimentName + ":" + group
	c.exposureMu.Lock()
	if c.exposureSeen == nil {
		c.exposureSeen = map[string]struct{}{}
	}
	if _, seen := c.exposureSeen[dedupKey]; seen {
		c.exposureMu.Unlock()
		return
	}
	if len(c.exposureSeen) > 5000 {
		c.exposureSeen = map[string]struct{}{}
	}
	c.exposureSeen[dedupKey] = struct{}{}
	c.exposureMu.Unlock()

	event := map[string]any{
		"type":       "exposure",
		"experiment": experimentName,
		"group":      group,
		"ts":         time.Now().UnixMilli(),
	}
	if v, ok := user["user_id"]; ok && v != nil {
		event["user_id"] = v
	}
	if v, ok := user["anonymous_id"]; ok && v != nil {
		event["anonymous_id"] = v
	}
	body, err := json.Marshal(map[string]any{"events": []any{event}})
	if err != nil {
		return
	}
	go func() {
		if err := c.post("/collect", body); err != nil {
			c.logf(LogLevelWarn, "exposure send failed: %v", err)
		}
	}()
}

// OnChange registers a listener fired after a background poll loads NEW data (a
// 200 response, not a 304). It returns a cancel function that deregisters the
// listener. Listeners never fire in localMode (no polling happens there).
func (c *Engine) OnChange(fn func()) (cancel func()) {
	c.mu.Lock()
	if c.changeListeners == nil {
		c.changeListeners = map[int]func(){}
	}
	id := c.nextListenerID
	c.nextListenerID++
	c.changeListeners[id] = fn
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		delete(c.changeListeners, id)
		c.mu.Unlock()
	}
}

// fireListeners invokes every registered change listener, recovering from any
// panic so one bad listener can't take down the poll goroutine.
func (c *Engine) fireListeners() {
	c.mu.RLock()
	fns := make([]func(), 0, len(c.changeListeners))
	for _, fn := range c.changeListeners {
		fns = append(fns, fn)
	}
	c.mu.RUnlock()
	for _, fn := range fns {
		func() {
			defer func() {
				if r := recover(); r != nil {
					c.logf(LogLevelError, "change listener panicked: %v", r)
				}
			}()
			fn()
		}()
	}
}

func (c *Engine) pollLoop() {
	for {
		select {
		case <-c.stop:
			return
		case <-time.After(c.pollInterval):
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			changed, err := c.fetchAll(ctx)
			cancel()
			if err != nil {
				c.logf(LogLevelWarn, "poll failed: %v", err)
				continue
			}
			if changed && !c.localMode {
				c.fireListeners()
			}
		}
	}
}

// fetchAll fetches both blobs and reports whether either returned NEW data (a
// 200, not a 304).
func (c *Engine) fetchAll(ctx context.Context) (bool, error) {
	interval, flagsChanged, err := c.fetchFlags(ctx)
	if err != nil {
		return false, err
	}
	expsChanged, err := c.fetchExps(ctx)
	if err != nil {
		return false, err
	}
	if interval > 0 && time.Duration(interval)*time.Second != c.pollInterval {
		c.pollInterval = time.Duration(interval) * time.Second
	}
	return flagsChanged || expsChanged, nil
}

// fetchFlags returns (pollInterval, changed, error); changed is true only when
// the response was a 200 with a fresh blob (not a 304).
func (c *Engine) fetchFlags(ctx context.Context) (int, bool, error) {
	status, headers, body, err := c.get(ctx, "/sdk/flags", c.flagsETag)
	if err != nil {
		return 0, false, err
	}
	intervalStr := headers.Get("X-Poll-Interval")
	interval := 0
	if intervalStr != "" {
		interval, _ = strconv.Atoi(intervalStr)
	}
	if status == http.StatusNotModified {
		return interval, false, nil
	}
	if status != http.StatusOK {
		return 0, false, fmt.Errorf("/sdk/flags: %d", status)
	}
	var blob flagsBlob
	if err := json.Unmarshal(body, &blob); err != nil {
		return 0, false, err
	}
	c.mu.Lock()
	if etag := headers.Get("ETag"); etag != "" {
		c.flagsETag = etag
	}
	c.flags = &blob
	c.mu.Unlock()
	return interval, true, nil
}

// fetchExps returns (changed, error); changed is true only when the response
// was a 200 with a fresh blob (not a 304).
func (c *Engine) fetchExps(ctx context.Context) (bool, error) {
	status, headers, body, err := c.get(ctx, "/sdk/experiments", c.expsETag)
	if err != nil {
		return false, err
	}
	if status == http.StatusNotModified {
		return false, nil
	}
	if status != http.StatusOK {
		return false, fmt.Errorf("/sdk/experiments: %d", status)
	}
	var blob expsBlob
	if err := json.Unmarshal(body, &blob); err != nil {
		return false, err
	}
	c.mu.Lock()
	if etag := headers.Get("ETag"); etag != "" {
		c.expsETag = etag
	}
	c.exps = &blob
	c.mu.Unlock()
	return true, nil
}

func (c *Engine) get(ctx context.Context, path, etag string) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("X-SDK-Key", c.apiKey)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, body, err
}

func (c *Engine) post(path string, body []byte) error {
	req, err := http.NewRequest(http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("X-SDK-Key", c.apiKey)
	req.Header.Set("Content-Type", "text/plain")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode >= 400 {
		return fmt.Errorf("POST %s: %d", path, res.StatusCode)
	}
	return nil
}
