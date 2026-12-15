package core

import "time"

// User is the Shipeasy attribute map a flag or experiment is evaluated
// against: {"user_id": "u_1", "plan": "pro", ...}.
type User map[string]any

// ExperimentResult is a forced (or legacy experiment-keyed) enrolment: whether
// the unit is in the experiment, its group, and the group's params.
type ExperimentResult struct {
	InExperiment bool
	Group        string
	Params       any
}

// ExperimentOverride is the seed shape for a forced experiment enrolment:
// the experiment reports {InExperiment: true, Group, Params}.
type ExperimentOverride struct {
	Group  string
	Params any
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

// Assignment is the result of universe(name).Assign(user) — a unit's standing in
// a universe. A universe is a mutual-exclusion pool, so a unit lands in AT MOST
// ONE experiment. Never throws: an un-enrolled unit still resolves Get() to the
// universe defaults (or your fallback).
//
// Exposure is logged ON READ (spec step 7): the single exposure fires the first
// time an enrolled unit's param is actually read via Get(), not at Assign() time
// — so an assignment that is computed but never read logs nothing. Deduped per
// process; the durable per-(unit, experiment, group) dedup lives server-side.
// Use Peek() to read without logging.
type Assignment struct {
	// Name is the experiment the unit landed in, or "" when not enrolled.
	Name string
	// Group is the assigned variant/group name, or "" when not enrolled.
	Group string
	// Enrolled is true iff the unit is enrolled in an experiment in this universe.
	Enrolled bool
	// params is already merged (universeDefaults ⊕ variantOverride) when enrolled;
	// defaults-only (or empty) when not.
	params map[string]any
	// onExpose fires the single exposure the first time an enrolled param is
	// read; nil when not enrolled (nothing to expose). Deduped downstream.
	onExpose func()
	// exposed is a shared flag (pointer so value-copies of the Assignment share
	// it) that guards onExpose to fire at most once per handle.
	exposed *bool
}

// Get reads a resolved param: the assigned variant's override, else the universe
// default, else fallback. Works even when not enrolled (the variant layer is
// absent, so you get universeDefault ?? fallback). The first enrolled read logs
// the single exposure; use Peek to read without logging.
func (a Assignment) Get(field string, fallback any) any {
	// On-read exposure: the first param read of an enrolled assignment logs one
	// exposure. Reading Enrolled/Name/Group does NOT log — only Get does.
	if a.onExpose != nil && a.exposed != nil && !*a.exposed {
		*a.exposed = true
		a.onExpose()
	}
	return a.lookup(field, fallback)
}

// Peek reads a resolved param WITHOUT logging an exposure — the read-only
// counterpart to Get (spec step 7 opt-out). Same lookup semantics as Get.
func (a Assignment) Peek(field string, fallback any) any {
	return a.lookup(field, fallback)
}

func (a Assignment) lookup(field string, fallback any) any {
	if a.params != nil {
		if v, ok := a.params[field]; ok {
			return v
		}
	}
	return fallback
}

// NewAssignment builds an enrolled Assignment. For module implementations (the
// experiments module); application code gets Assignments from
// Universe(name).Assign(). onExpose fires once, on the first Get.
func NewAssignment(name, group string, params map[string]any, onExpose func()) Assignment {
	if params == nil {
		params = map[string]any{}
	}
	exposed := false
	return Assignment{Name: name, Group: group, Enrolled: true, params: params, onExpose: onExpose, exposed: &exposed}
}

// DefaultsAssignment builds a not-enrolled Assignment that resolves Get to the
// universe defaults (or the caller's fallback). For module implementations.
func DefaultsAssignment(defaults map[string]any) Assignment {
	if defaults == nil {
		defaults = map[string]any{}
	}
	return Assignment{params: defaults}
}

// StickyEntry is one persisted sticky assignment for a (unit, experiment) pair:
// the chosen group plus the 8-char salt prefix that minted it. A salt change on
// the experiment moves the prefix, which is the reshuffle key — a stored entry
// whose S no longer matches the live salt prefix is ignored and re-bucketed.
type StickyEntry struct {
	G string `json:"g"` // group name
	S string `json:"s"` // 8-char salt prefix that produced G
}

// StickyBucketStore is a pluggable sticky-bucketing store for the server (doc 20
// §2). It is keyed by the bucketing unit (the pickIdentifier-resolved id); the
// value is that unit's per-experiment assignments. When no store is supplied to
// the client, experiment assignment is purely deterministic (today's behaviour).
//
// Implementations must be safe for concurrent use — eval reads and writes the
// store from request goroutines.
type StickyBucketStore interface {
	// Get returns the unit's per-experiment assignments (keyed by experiment
	// name), or nil if the unit has none.
	Get(unit string) map[string]StickyEntry
	// Set records (or overwrites) the assignment for one (unit, experiment).
	Set(unit, experiment string, entry StickyEntry)
}

// Bootstrap is the SSR-evaluated payload for one request: every loaded gate,
// config and experiment evaluated for the user, ready to ride the
// SSR bootstrap <script> tag's data-* attributes. Killswitches are folded
// into per-gate evaluation (a killed gate reads false in Flags), so the
// standalone Killswitches map is empty for this SDK.
type Bootstrap struct {
	Flags        map[string]bool         `json:"flags"`
	Configs      map[string]any          `json:"configs"`
	Experiments  map[string]BootstrapExp `json:"experiments"`
	Killswitches map[string]any          `json:"killswitches"`
	// Universes carries per-universe param defaults so the browser can resolve
	// universe(name).get(field) to a default even when the unit is not enrolled
	// anywhere in the universe. Only universes referenced by a loaded experiment
	// appear.
	Universes map[string]BootstrapUniverse `json:"universes"`
}

// BootstrapExp is one experiment's assignment, keyed to match the browser SDK's
// window.__SE_BOOTSTRAP shape. Universe is the experiment's universe name so the
// client can resolve universe(name).assign() by finding the enrolled experiment.
// Params (when enrolled) is ALREADY merged (universeDefaults ⊕ variant).
type BootstrapExp struct {
	InExperiment bool   `json:"inExperiment"`
	Group        string `json:"group"`
	Params       any    `json:"params"`
	Universe     string `json:"universe"`
}

// BootstrapUniverse is one universe's SSR handoff: the flattened param defaults.
type BootstrapUniverse struct {
	Defaults map[string]any `json:"defaults"`
}

// TagOptions tunes the emitted <script> tags. EVERY field is optional: an unset
// field falls back to the matching Options value passed to Configure, so a
// template can call the tag helpers with no options at all.
type TagOptions struct {
	// AnonID is the stable anonymous bucketing id the server evaluated against.
	// Emitted as data-anon-id; the runtime writes it to the __se_anon_id
	// cookie and window.__SE_BOOTSTRAP so the browser buckets identically to SSR.
	// Bootstrap tag only.
	AnonID string
	// I18nProfile recorded on the tag (defaults to Options.Profile, else
	// "en:prod"). Read by the i18n and bootstrap tags.
	I18nProfile string
	// ClientKey is the PUBLIC client key put on the i18n / devtools tags
	// (defaults to Options.ClientKey). NEVER the server key.
	ClientKey string
	// ProjectID for the devtools tag (defaults to Options.ProjectID).
	ProjectID string
	// BaseURL overrides the CDN base for the tag src + data-api-url
	// (defaults to Options.CDNBaseURL, else https://cdn.shipeasy.ai).
	BaseURL string
	// NoDefer drops the `defer` attribute from the devtools tag. The overlay is
	// deferred by default — a developer tool is never needed for first paint.
	NoDefer bool
	// HideUntilReady adds data-hide-until-ready="true" to the i18n loader tag:
	// the loader hides the page until translations are installed, so a
	// browser-rendered page never flashes raw keys. I18nScriptTag /
	// I18nHeadTags only.
	HideUntilReady bool
}

// BootstrapTagOptions is the former name of TagOptions, kept as an alias so
// existing call sites keep compiling.
type BootstrapTagOptions = TagOptions

// firstTagOptions collapses the variadic options every tag helper takes: callers
// pass zero options (everything from Configure) or exactly one.
func firstTagOptions(opts []TagOptions) TagOptions {
	if len(opts) == 0 {
		return TagOptions{}
	}
	return opts[0]
}

// Snapshot is the in-memory source for ConfigureForOffline: the parsed bodies of
// GET /sdk/flags and GET /sdk/experiments. Either may be nil.
type Snapshot struct {
	Flags       any
	Experiments any
}

// DefaultI18nCacheTTL is how long a fetched i18n strings blob is reused before
// the next read refetches it (Options.I18nCacheTTL overrides).
const DefaultI18nCacheTTL = 60 * time.Second
