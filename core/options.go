package core

import (
	"net/http"
	"time"
)

// Options configures the SDK: the server key, egress switches, logging, the
// SSR tag defaults and the explicit module list.
type Options struct {
	// Modules is the explicit list of modules to start: only these fetch, poll
	// and answer. Each module lives in its own package and exports a Module
	// value — flags.Module, experiments.Module, events.Module, errors.Module,
	// i18n.Module, bugreports.Module.
	//
	//   - nil (unset) under this core package ⇒ no module; the SDK warns once.
	//   - an explicit empty slice ⇒ no module, quietly.
	//   - the all-in-one package github.com/shipeasy-ai/sdk-go defaults nil to
	//     every module.
	Modules []Module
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
	// (see configure.go). Default = identity.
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

// TestOptions seeds ConfigureForTesting. All fields are optional.
type TestOptions struct {
	// Attributes is the same transform as Configure (default identity).
	Attributes func(any) User
	// Flags are forced GetFlag results: name -> bool.
	Flags map[string]bool
	// Configs are forced GetConfig results: name -> value.
	Configs map[string]any
	// Experiments are forced enrolments: name -> {Group, Params}.
	Experiments map[string]ExperimentOverride
	// Modules lists the modules to start (see Options.Modules). The all-in-one
	// package defaults nil to every module.
	Modules []Module
	// DevOverrides honors the unsigned se_ov_dev cookie (tests are
	// non-production by definition). See Options.DevOverrides.
	DevOverrides bool
}

// OfflineOptions seeds ConfigureForOffline. Provide exactly one source: Snapshot
// (in-memory) or Path (a JSON file {"flags":..., "experiments":...}). The
// Flags/Configs/Experiments overrides are layered on top of the real rules.
type OfflineOptions struct {
	Snapshot    *Snapshot
	Path        string
	Attributes  func(any) User
	Flags       map[string]bool
	Configs     map[string]any
	Experiments map[string]ExperimentOverride
	// Modules lists the modules to start (see Options.Modules). The all-in-one
	// package defaults nil to every module.
	Modules []Module
}
