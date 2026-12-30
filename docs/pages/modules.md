# Modules — link only what you use

The SDK is one core package plus six module packages. Import core and the
modules you use, list them in `Configure`, and nothing else is compiled into
your binary — no flag evaluator in an errors-only service, no ICU formatter
outside i18n, no intake client unless you file bugs.

```go
import (
    "github.com/shipeasy-ai/sdk-go/core"
    "github.com/shipeasy-ai/sdk-go/flags"
    seerrors "github.com/shipeasy-ai/sdk-go/errors" // alias: the package is named errors
)

func main() {
    core.Configure(core.Options{
        APIKey:  os.Getenv("SHIPEASY_SERVER_KEY"),
        Modules: []core.Module{flags.Module, seerrors.Module}, // the modules to start
    })
}
```

Reads are unchanged — `core.NewClient(user)` returns the same `Client` with the
same methods (`GetFlag`, `GetConfig`, `GetKillswitch`, `Universe(name).Assign()`,
`Track`), and each module's package-level helpers (`seerrors.See`, `i18n.T`, …)
resolve the engine `Configure` built.

## The six modules

| Module | Import path | `Options.Modules` entry | Covers | Fetches |
| --- | --- | --- | --- | --- |
| flags | `github.com/shipeasy-ai/sdk-go/flags` | `flags.Module` | `GetFlag`, `GetFlagOr`, `GetFlagDetail`, `GetConfig`, `GetConfigOr`, `GetKillswitch`, `OverrideFlag` / `OverrideConfig` | `/sdk/flags` |
| experiments | `github.com/shipeasy-ai/sdk-go/experiments` | `experiments.Module` | `Universe(name).Assign()`, exposures, `OverrideExperiment`, sticky bucketing (`experiments.NewInMemoryStickyStore`) | `/sdk/experiments` and `/sdk/flags` (targeting and holdout gates) |
| events | `github.com/shipeasy-ai/sdk-go/events` | `events.Module` | `Track` | nothing |
| errors | `github.com/shipeasy-ai/sdk-go/errors` | `seerrors.Module` | `See` / `SeeViolation` / `SeeContext` / `ControlFlowException`, extras, `IsExpected` | nothing |
| i18n | `github.com/shipeasy-ai/sdk-go/i18n` | `i18n.Module` | `T`, `TFallback`, `I18nLocale`, `I18nFormat`, `I18nStringsFor`, `I18nHeadTags` / `I18nScriptTag` / `I18nInlineData` | the label file, on first render |
| bugreports | `github.com/shipeasy-ai/sdk-go/bugreports` | `bugreports.Module` | `SubmitPublicBug`, `SubmitPublicFeature` — public intake with the client key | nothing |

**Core** (`github.com/shipeasy-ai/sdk-go/core`) is the shared part every module
builds on: `Options`, the network switch, logging, usage telemetry, the SDK's
own error reporting, user identity (the `Attributes` transform, the anonymous id
and `Middleware`), the `/collect` transport, `Client`, the init / poll lifecycle
(`OnChange`), and the test / offline constructors. It holds no feature logic and
imports no module package.

`experiments` evaluates targeting and holdout gates with the same internal
evaluator as `flags`, so it fetches the flags blob too — but it never imports
the flags package, and `Client.GetFlag` still needs `flags.Module`.

The SDK has no third-party dependencies — every module is standard library
only — so "link only what you use" is about binary size and what runs, not about
your `go.sum`. Go links only the packages you import: a module you never import
is not in your binary at all.

## `Options.Modules`

`Modules` is the explicit list of modules to start. Only listed modules fetch,
poll and answer: an errors-only service makes no `/sdk/flags` or
`/sdk/experiments` request, and a service with no flags or experiments module
runs no poll loop.

| You call | `Modules` unset (`nil`) means |
| --- | --- |
| `shipeasy.Configure` (the all-in-one package) | every module — the behaviour before modules existed |
| `core.Configure` | none: list what you use (the SDK warns once) |

An explicit empty slice (`Modules: []core.Module{}`) starts nothing, quietly. A
`nil` entry is dropped with a warning; a module listed twice starts once.

`ConfigureForTesting` / `ConfigureForOffline` take the same list in
`TestOptions.Modules` / `OfflineOptions.Modules`.

### Calling a module you did not configure

Nothing panics. The call logs **one** warning per module and API — naming the
import path and the `Options.Modules` entry to add — and returns the same
default as a client that has not fetched yet:

| Call | Without its module |
| --- | --- |
| `GetFlag(name)` | `false` |
| `GetFlagOr(name, def)` | `def` |
| `GetFlagDetail(name)` | `Value: false`, reason `CLIENT_NOT_READY` |
| `GetConfig(name)` | `(nil, false)` |
| `GetConfigOr(name, def)` | `def` |
| `GetKillswitch(name)` | `false` |
| `Universe(name).Assign()` | a not-enrolled `Assignment` (`Get` returns the fallback) |
| `Track(...)` | nothing sent |
| `seerrors.See(err)...` | a no-op chain, nothing sent |
| `i18n.T(key, vars)` | the key |
| `i18n.TFallback(key, fallback, vars)` | the rendered fallback |
| `i18n.I18nHeadTags()` / `I18nScriptTag()` / `I18nInlineData()` | `""` |
| `bugreports.SubmitPublicBug(...)` | `bugreports.ErrNotConfigured` |
| `BootstrapScriptTag(user)` | a tag carrying only what the configured modules contribute |

The test helpers are the exception: `OverrideFlag` / `OverrideConfig` without
`flags.Module`, or `OverrideExperiment` without `experiments.Module`, **panic**
with the same message — an override that silently does nothing hides a broken
test.

## Keep the all-in-one package

`import shipeasy "github.com/shipeasy-ai/sdk-go"` still re-exports everything —
`Configure`, `NewClient`, the `See` family, `T`, the overrides, the SSR tags —
and starts every module when `Options.Modules` is unset. Every existing
integration keeps working without a change:

```go
shipeasy.Configure(shipeasy.Options{APIKey: os.Getenv("SHIPEASY_SERVER_KEY")})
```

Importing it links all six modules. You can still narrow what runs: setting
`Options.Modules` under the all-in-one package starts only the listed modules
(the others are compiled in, but they fetch and answer nothing).

The all-in-one package and core share one configuration — `shipeasy.Options` is
`core.Options`, `shipeasy.NewClient` is `core.NewClient` — so code written
against either works with the other.

## Public bug and feature intake — `bugreports`

`bugreports` files a ticket onto your project's ops queue with the **public
client key** (`Options.ClientKey`, an `sdk_client_…` key with the
`tickets:public_create` scope) — the same intake the browser SDK and the
[Admin API client](admin-api.md) use, without adding the Admin client's
separate Go module.

```go
// Assumes core.Configure ran at startup with ClientKey set and
// bugreports.Module in Modules.
ticket, err := bugreports.SubmitPublicBug(ctx, bugreports.Bug{
    Title:            "Checkout 500s on Safari",  // required
    StepsToReproduce: "Open the cart on iOS Safari and tap the price row.",
    Priority:         "high",                     // nice_to_have | medium | high | critical
    Tags:             []string{"ios", "checkout"},
    User:             map[string]any{"user_id": u.ID}, // snapshots what the reporter had on
})
if err != nil {
    // ErrNoClientKey, ErrNetworkDisabled, ErrPublicTicketsDisabled (403), …
}
fmt.Println(ticket.Number, ticket.Deduped)
```

When the report is for one of your customers only, name them with `Scope`. Triage can
then limit the change to them, behind a feature flag Shipeasy creates:

```go
bugreports.SubmitPublicFeature(ctx, bugreports.FeatureRequest{
    Title: "PO number on invoices",
    Scope: &bugreports.Scope{Attr: "org_id", Value: org.ID, Label: org.Name},
})
```

`SubmitPublicFeature(ctx, bugreports.FeatureRequest{Title: ...})` files a
feature request. Items are filed as `pending_approval`, and a repeat of an open
ticket's title dedupes onto it (`Deduped: true`). Like every other request it
honours the network switch: outside production (or in a test / offline engine)
it returns `ErrNetworkDisabled` and sends nothing.

## OpenFeature

The [OpenFeature provider](openfeature.md) imports the all-in-one package, so
using it links every module. It resolves flags and configs, so it needs
`flags.Module` started.
