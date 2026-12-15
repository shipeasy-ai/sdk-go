// Package shipeasy is the all-in-one entry of the Shipeasy server SDK: core plus
// every module (flags, experiments, events, errors, i18n, bugreports), started
// by default. Existing integrations keep working unchanged:
//
//	shipeasy.Configure(shipeasy.Options{APIKey: os.Getenv("SHIPEASY_SERVER_KEY")})
//	on := shipeasy.NewClient(user).GetFlag("new_checkout")
//
// To pay only for what you use, import github.com/shipeasy-ai/sdk-go/core and
// the module packages you need instead, and list them in Options.Modules:
//
//	core.Configure(core.Options{
//	    APIKey:  os.Getenv("SHIPEASY_SERVER_KEY"),
//	    Modules: []core.Module{flags.Module, seerrors.Module},
//	})
//
// Everything here is a re-export of core or a module package, so the two styles
// share one SDK instance.
package shipeasy

import (
	"context"
	"net/http"

	"github.com/shipeasy-ai/sdk-go/bugreports"
	"github.com/shipeasy-ai/sdk-go/core"
	seerrors "github.com/shipeasy-ai/sdk-go/errors"
	"github.com/shipeasy-ai/sdk-go/events"
	"github.com/shipeasy-ai/sdk-go/experiments"
	"github.com/shipeasy-ai/sdk-go/flags"
	"github.com/shipeasy-ai/sdk-go/i18n"
	"github.com/shipeasy-ai/sdk-go/internal/rules"
)

// AllModules returns every module, in the order the all-in-one entry starts
// them. It is what Options.Modules defaults to here.
func AllModules() []Module {
	return []Module{flags.Module, experiments.Module, events.Module, seerrors.Module, i18n.Module, bugreports.Module}
}

func withDefaultModules(m []Module) []Module {
	if m == nil {
		return AllModules()
	}
	return m
}

// ---- core types ----

type (
	// Module is one feature module (see core.Module).
	Module = core.Module
	// Options configures the SDK. Modules nil ⇒ every module.
	Options = core.Options
	// TestOptions seeds ConfigureForTesting. Modules nil ⇒ every module.
	TestOptions = core.TestOptions
	// OfflineOptions seeds ConfigureForOffline. Modules nil ⇒ every module.
	OfflineOptions      = core.OfflineOptions
	Snapshot            = core.Snapshot
	User                = core.User
	Client              = core.Client
	BoundUniverseHandle = core.BoundUniverseHandle
	UniverseHandle      = core.UniverseHandle
	FlagDetail          = core.FlagDetail
	Assignment          = core.Assignment
	ExperimentResult    = core.ExperimentResult
	ExperimentOverride  = core.ExperimentOverride
	StickyEntry         = core.StickyEntry
	StickyBucketStore   = core.StickyBucketStore
	TagOptions          = core.TagOptions
	BootstrapTagOptions = core.BootstrapTagOptions
	Bootstrap           = core.Bootstrap
	BootstrapExp        = core.BootstrapExp
	BootstrapUniverse   = core.BootstrapUniverse
)

const (
	LogLevelSilent = core.LogLevelSilent
	LogLevelError  = core.LogLevelError
	LogLevelWarn   = core.LogLevelWarn
	LogLevelInfo   = core.LogLevelInfo
	LogLevelDebug  = core.LogLevelDebug

	ReasonClientNotReady = core.ReasonClientNotReady
	ReasonFlagNotFound   = core.ReasonFlagNotFound
	ReasonOff            = core.ReasonOff
	ReasonOverride       = core.ReasonOverride
	ReasonRuleMatch      = core.ReasonRuleMatch
	ReasonDefault        = core.ReasonDefault

	AnonIDCookie          = core.AnonIDCookie
	CorrelationHeader     = core.CorrelationHeader
	OverridesHeader       = core.OverridesHeader
	OverrideCookieName    = core.OverrideCookieName
	DevOverrideCookieName = core.DevOverrideCookieName
	DefaultI18nCacheTTL   = core.DefaultI18nCacheTTL
	InvalidDate           = i18n.InvalidDate
)

// SDKVersion is the SDK's own version, reported as sdk_version on see() events.
var SDKVersion = core.SDKVersion

// ---- Engine ----

// Engine is the process-wide SDK instance (see core.Engine), plus the errors
// and i18n methods it has always had. An internal detail: application code uses
// Configure + NewClient(user) and the package-level helpers.
type Engine struct {
	*core.Engine
}

const barrelKey = "shipeasy.barrel"

// wrap returns the one *Engine for ce (the same pointer on every call).
func wrap(ce *core.Engine) *Engine {
	if ce == nil {
		return nil
	}
	return core.RuntimeOf(ce).Shared(barrelKey, func() any { return &Engine{Engine: ce} }).(*Engine)
}

func unwrap(e *Engine) *core.Engine {
	if e == nil {
		return nil
	}
	return e.Engine
}

// Configure builds the one process-wide engine (first call wins) with every
// module unless opts.Modules lists fewer, and starts its fetch lifecycle. See
// core.Configure.
func Configure(opts Options) *Engine {
	opts.Modules = withDefaultModules(opts.Modules)
	return wrap(core.Configure(opts))
}

// ConfiguredEngine returns the engine Configure built, or nil.
func ConfiguredEngine() *Engine { return wrap(core.ConfiguredEngine()) }

// NewEngine constructs an explicitly-managed engine (every module unless
// opts.Modules lists fewer). Prefer Configure.
func NewEngine(opts Options) *Engine {
	opts.Modules = withDefaultModules(opts.Modules)
	return wrap(core.NewEngine(opts))
}

// ConfigureForTesting configures Shipeasy in test mode — no network, ever —
// with every module unless opts.Modules lists fewer. See core.ConfigureForTesting.
func ConfigureForTesting(opts TestOptions) *Engine {
	opts.Modules = withDefaultModules(opts.Modules)
	return wrap(core.ConfigureForTesting(opts))
}

// ConfigureForOffline configures Shipeasy offline from a snapshot, with every
// module unless opts.Modules lists fewer. See core.ConfigureForOffline.
func ConfigureForOffline(opts OfflineOptions) (*Engine, error) {
	opts.Modules = withDefaultModules(opts.Modules)
	e, err := core.ConfigureForOffline(opts)
	return wrap(e), err
}

// NewTestClient returns a no-network, immediately-usable engine with every
// module. Seed it with the Override* setters.
func NewTestClient() *Engine { return wrap(core.NewTestClient(AllModules()...)) }

// NewOfflineClient reads a snapshot file into a no-network engine with every
// module.
func NewOfflineClient(path string) (*Engine, error) {
	e, err := core.NewOfflineClient(path, AllModules()...)
	return wrap(e), err
}

// NewOfflineClientFromSnapshot builds a no-network engine with every module
// from in-memory /sdk/flags and /sdk/experiments bodies (either may be nil).
func NewOfflineClientFromSnapshot(flags, experiments any) *Engine {
	return wrap(core.NewOfflineClientFromSnapshot(flags, experiments, AllModules()...))
}

// SetDefaultEngine registers the engine backing the package-level see() family.
// NewEngine and Configure call it automatically (last constructed wins).
func SetDefaultEngine(e *Engine) { core.SetDefaultEngine(unwrap(e)) }

// ---- Engine: errors module ----

// See reports a handled error via this engine. Terminate with .To(outcome).
func (e *Engine) See(problem any) *SeeChain { return seerrors.For(e.Engine).See(problem) }

// SeeViolation reports a non-exception problem via this engine.
func (e *Engine) SeeViolation(name string) *SeeChain {
	return seerrors.For(e.Engine).SeeViolation(name)
}

// SeeContext is See bound to a request context (carries the correlation token).
func (e *Engine) SeeContext(ctx context.Context, problem any) *SeeChain {
	return seerrors.For(e.Engine).SeeContext(ctx, problem)
}

// SeeViolationContext is SeeViolation bound to a request context.
func (e *Engine) SeeViolationContext(ctx context.Context, name string) *SeeChain {
	return seerrors.For(e.Engine).SeeViolationContext(ctx, name)
}

// ControlFlowException marks an error as expected control flow — reports nothing.
func (e *Engine) ControlFlowException(err error) *ControlFlowChain {
	return seerrors.ControlFlowException(err)
}

// ---- Engine: i18n module ----

// T translates key for the profile (see i18n.T).
func (e *Engine) T(key string, vars map[string]any, opts ...TagOptions) string {
	return i18n.For(e.Engine).T(key, vars, opts...)
}

// TFallback is T with a rendered default (see i18n.TFallback).
func (e *Engine) TFallback(key, fallback string, vars map[string]any, opts ...TagOptions) string {
	return i18n.For(e.Engine).TFallback(key, fallback, vars, opts...)
}

// I18nScriptTag returns the i18n loader <script> tag.
func (e *Engine) I18nScriptTag(opts ...TagOptions) string {
	return i18n.For(e.Engine).I18nScriptTag(opts...)
}

// I18nHeadTags returns the inline strings + loader tags for one profile.
func (e *Engine) I18nHeadTags(opts ...TagOptions) string {
	return i18n.For(e.Engine).I18nHeadTags(opts...)
}

// I18nInlineData returns the inline strings <script id="i18n-data">.
func (e *Engine) I18nInlineData(opts ...TagOptions) string {
	return i18n.For(e.Engine).I18nInlineData(opts...)
}

// I18nLocale is the BCP 47 locale of the profile.
func (e *Engine) I18nLocale(opts ...TagOptions) string {
	return i18n.For(e.Engine).I18nLocale(opts...)
}

// I18nFormat returns formatters bound to the profile's locale.
func (e *Engine) I18nFormat(opts ...TagOptions) I18nFormatter {
	return i18n.For(e.Engine).I18nFormat(opts...)
}

// I18nStringsFor returns the profile's published strings blob.
func (e *Engine) I18nStringsFor(opts ...TagOptions) (I18nStrings, bool) {
	return i18n.For(e.Engine).I18nStringsFor(opts...)
}

// ---- core helpers ----

// NewClient binds a user to the configured engine (see core.NewClient).
func NewClient(user any) *Client { return core.NewClient(user) }

// NewClientContext is NewClient(user).WithContext(ctx).
func NewClientContext(ctx context.Context, user any) *Client {
	return core.NewClientContext(ctx, user)
}

// OverrideFlag forces GetFlag(name) -> value for the current configuration.
func OverrideFlag(name string, value bool) { core.OverrideFlag(name, value) }

// OverrideConfig forces GetConfig(name) -> value for the current configuration.
func OverrideConfig(name string, value any) { core.OverrideConfig(name, value) }

// OverrideExperiment forces enrolment in group with params.
func OverrideExperiment(name, group string, params any) {
	core.OverrideExperiment(name, group, params)
}

// ClearOverrides drops every flag/config/experiment override.
func ClearOverrides() { core.ClearOverrides() }

// OnChange registers a listener fired after a background poll fetches new data.
func OnChange(fn func()) (cancel func()) { return core.OnChange(fn) }

// BootstrapScriptTag returns the SSR bootstrap <script> tag for a request.
func BootstrapScriptTag(user User, opts ...TagOptions) string {
	return core.BootstrapScriptTag(user, opts...)
}

// DevtoolsScriptTag returns the devtools overlay <script> tag.
func DevtoolsScriptTag(opts ...TagOptions) string { return core.DevtoolsScriptTag(opts...) }

// Middleware mints the anonymous bucketing cookie, parks the correlation token
// and the DevTools override cookies on the request context (see core.Middleware).
func Middleware(next http.Handler) http.Handler { return core.Middleware(next) }

// AnonID returns the anonymous bucketing id Middleware resolved, or "".
func AnonID(r *http.Request) string { return core.AnonID(r) }

// MintAnonID returns a fresh opaque bucketing id (a UUIDv4).
func MintAnonID() string { return core.MintAnonID() }

// ReadOrMintAnonID returns the request's bucketing id, minting one when absent.
func ReadOrMintAnonID(r *http.Request) (id string, minted bool) { return core.ReadOrMintAnonID(r) }

// SetAnonIDCookie persists the anon id as a first-party cookie.
func SetAnonIDCookie(w http.ResponseWriter, r *http.Request, id string) {
	core.SetAnonIDCookie(w, r, id)
}

// WithRequestOverrides returns a context carrying the request's DevTools
// override cookies, for apps that don't use Middleware.
func WithRequestOverrides(ctx context.Context, cookieHeader string, overridesHeader ...string) context.Context {
	return core.WithRequestOverrides(ctx, cookieHeader, overridesHeader...)
}

// Murmur3 is the 32-bit murmur3 hash every Shipeasy SDK buckets with.
func Murmur3(key string) uint32 { return rules.Murmur3(key) }

// ---- experiments module ----

// NewInMemoryStickyStore returns a process-local sticky-bucketing store.
func NewInMemoryStickyStore(seed ...map[string]map[string]StickyEntry) StickyBucketStore {
	return experiments.NewInMemoryStickyStore(seed...)
}

// ---- errors module ----

type (
	SeeChain         = seerrors.SeeChain
	ControlFlowChain = seerrors.ControlFlowChain
	ControlFlowTail  = seerrors.ControlFlowTail
	Violation        = seerrors.Violation
)

// NewViolation constructs a Violation value.
func NewViolation(name string) Violation { return seerrors.NewViolation(name) }

// See reports a handled error via the default engine. Terminate with .To(outcome).
func See(problem any) *SeeChain { return seerrors.See(problem) }

// SeeViolation reports a non-exception problem via the default engine.
func SeeViolation(name string) *SeeChain { return seerrors.SeeViolation(name) }

// SeeContext is See for code that has the request's context.
func SeeContext(ctx context.Context, problem any) *SeeChain {
	return seerrors.SeeContext(ctx, problem)
}

// SeeViolationContext is SeeViolation for code that has the request's context.
func SeeViolationContext(ctx context.Context, name string) *SeeChain {
	return seerrors.SeeViolationContext(ctx, name)
}

// ControlFlowException marks an error as expected control flow (reports nothing).
func ControlFlowException(err error) *ControlFlowChain { return seerrors.ControlFlowException(err) }

// IsExpected reports whether err was marked via ControlFlowException.
func IsExpected(err error) bool { return seerrors.IsExpected(err) }

// ---- i18n module ----

type (
	I18nStrings         = i18n.I18nStrings
	I18nFormatter       = i18n.I18nFormatter
	I18nNumberOptions   = i18n.I18nNumberOptions
	I18nRelativeOptions = i18n.I18nRelativeOptions
)

// T translates key with the configured engine.
func T(key string, vars map[string]any, opts ...TagOptions) string { return i18n.T(key, vars, opts...) }

// TFallback is T with a rendered default.
func TFallback(key, fallback string, vars map[string]any, opts ...TagOptions) string {
	return i18n.TFallback(key, fallback, vars, opts...)
}

// I18nLocale is the BCP 47 locale of the profile.
func I18nLocale(opts ...TagOptions) string { return i18n.I18nLocale(opts...) }

// I18nFormat returns formatters bound to the profile's locale.
func I18nFormat(opts ...TagOptions) I18nFormatter { return i18n.I18nFormat(opts...) }

// I18nInlineData returns the inline strings <script id="i18n-data">.
func I18nInlineData(opts ...TagOptions) string { return i18n.I18nInlineData(opts...) }

// I18nHeadTags returns the inline strings + loader tags for one profile.
func I18nHeadTags(opts ...TagOptions) string { return i18n.I18nHeadTags(opts...) }

// I18nScriptTag returns the i18n loader <script> tag.
func I18nScriptTag(opts ...TagOptions) string { return i18n.I18nScriptTag(opts...) }

// I18nStringsFor returns the profile's published strings blob.
func I18nStringsFor(opts ...TagOptions) (I18nStrings, bool) { return i18n.I18nStringsFor(opts...) }

// ---- bugreports module ----

type (
	PublicBug     = bugreports.Bug
	PublicFeature = bugreports.FeatureRequest
	PublicTicket  = bugreports.Ticket
)

// SubmitPublicBug files a bug onto the project's ops queue with the public
// client key (see bugreports.SubmitPublicBug).
func SubmitPublicBug(ctx context.Context, bug PublicBug) (*PublicTicket, error) {
	return bugreports.SubmitPublicBug(ctx, bug)
}

// SubmitPublicFeature files a feature request onto the project's ops queue.
func SubmitPublicFeature(ctx context.Context, fr PublicFeature) (*PublicTicket, error) {
	return bugreports.SubmitPublicFeature(ctx, fr)
}
