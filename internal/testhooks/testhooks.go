// Package testhooks exposes core internals to this module's own tests without
// adding them to core's public API. core fills the hooks in its init.
package testhooks

import "context"

// LoadSnapshot loads in-memory /sdk/flags and /sdk/experiments bodies into a
// *core.Engine's configured modules and marks it initialized.
var LoadSnapshot func(engine any, flags, experiments any) error

// FetchAll runs one fetch of every feed the *core.Engine's modules registered
// and reports whether any returned new data.
var FetchAll func(engine any) (bool, error)

// FireListeners runs the *core.Engine's OnChange listeners.
var FireListeners func(engine any)

// FeedPaths lists the endpoints the *core.Engine fetches, in order.
var FeedPaths func(engine any) []string

// LocalMode reports whether the *core.Engine makes no network calls.
var LocalMode func(engine any) bool

// ResetGlobals clears core's package-global Configure state.
var ResetGlobals func()

// MarkInitialized marks the *core.Engine as having completed its first fetch.
var MarkInitialized func(engine any)

// TelemetryDisabled reports whether the *core.Engine's usage telemetry is off.
var TelemetryDisabled func(engine any) bool

// LogLevel returns the *core.Engine's resolved log level.
var LogLevel func(engine any) string

// DevOverrides sets whether the *core.Engine honors the unsigned dev cookie.
var DevOverrides func(engine any, on bool)

// MakeInternalReportInert resets the SDK self-reporting channel to its inert
// placeholder key, so no test can POST to Shipeasy's own project.
var MakeInternalReportInert func()

// InstallGlobal installs a *core.Engine as the package-global (Configured)
// engine, identity attributes transform, replacing any previous one.
var InstallGlobal func(engine any)

// ClientAttributes returns a *core.Client's bound attribute map.
var ClientAttributes func(client any) map[string]any

// APIKey returns the *core.Engine's server key.
var APIKey func(engine any) string

// NewClientFor binds attributes to a specific *core.Engine (not the global
// one), returning a *core.Client.
var NewClientFor func(engine any, attributes map[string]any) any

// WithCorrelationID stores a correlation token on ctx the way Middleware does
// (validated). WithRawCorrelationID stores it unvalidated.
var (
	WithCorrelationID    func(ctx context.Context, token string) context.Context
	WithRawCorrelationID func(ctx context.Context, token string) context.Context
)
