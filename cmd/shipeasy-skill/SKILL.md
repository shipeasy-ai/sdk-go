---
name: shipeasy-go
description: Use Shipeasy (feature flags, configs, kill switches, A/B experiments, i18n) from Go. Covers Configure() + NewClient(user), the module list (core + flags/experiments/events/errors/i18n/bugreports), GetFlag/GetConfig/Universe().Assign()/GetKillswitch, Track, testing, OpenFeature.
---

# Shipeasy Go SDK

Server-side Go SDK for Shipeasy. Evaluation is local against a cached blob — no
network on the hot path. Min Go 1.21.

> The documented surface is exactly **`Configure()`** (setup) and the bound
> **`NewClient(user)`** (use), plus the package-level helpers below. For deeper
> docs, fetch any page/snippet from the manifest at
> <https://shipeasy-ai.github.io/sdk-go/manifest.json> (raw URLs below).

## Install

```bash
go get github.com/shipeasy-ai/sdk-go
```

```go
import shipeasy "github.com/shipeasy-ai/sdk-go"
```

### Modules — link only what you use

The SDK is core + six module packages: `flags` (flags, configs, kill switches),
`experiments` (universes, exposures, sticky bucketing), `events` (`Track`),
`errors` (`See` family — import as `seerrors`), `i18n` (`T`, tags, formatters),
`bugreports` (public bug/feature intake, client key). The all-in-one
`shipeasy` package links and starts all six. To link only some, import
`github.com/shipeasy-ai/sdk-go/core` + those modules and list them — ONE
configure call:

```go
core.Configure(core.Options{
    APIKey:  os.Getenv("SHIPEASY_SERVER_KEY"),
    Modules: []core.Module{flags.Module, seerrors.Module}, // only these fetch/poll/answer
})
c := core.NewClient(user)          // same Client as shipeasy.NewClient
seerrors.See(err).CausesThe("checkout").To("retry")
```

Under `core`, unset `Modules` starts nothing (one warning). Calling a module you
did not list never panics: it logs one warning naming the import + entry to add
and returns the not-ready default (`GetFlag` false, `T` the key, `Track` no-op).
Test helpers (`OverrideFlag` / `OverrideExperiment`, seeded `TestOptions`)
panic without their module. Reference:
<https://shipeasy-ai.github.io/sdk-go/pages/modules.md>

## Configure once, bind per request

```go
// Once at process start. The api key lives here.
shipeasy.Configure(shipeasy.Options{
    APIKey: os.Getenv("SHIPEASY_SERVER_KEY"),
    // Optional: map YOUR user type → the Shipeasy attribute map.
    Attributes: func(u any) shipeasy.User {
        acct := u.(*Account)
        return shipeasy.User{"user_id": acct.ID, "plan": acct.Plan}
    },
    // Poll: true,  // long-running server: keep flags fresh with a background poll
})

// Per request: bind the user once, call with NO user argument.
c := shipeasy.NewClient(acct)            // or NewClient(shipeasy.User{"user_id": "u_123"})
```

`Configure` is first-config-wins and owns the fetch lifecycle (one-shot by
default; `Poll: true` for a background refresh — you never call `Init` yourself).
`NewClient` panics if called before `Configure`.

**Egress is quiet outside production.** `IsNetworkEnabled`/`IsTrackingEnabled`
(both `*bool`) default ON in production and OFF everywhere else, so dev/CI runs
make no outbound request. "Production" = `SHIPEASY_ENV`/`APP_ENV`/`GO_ENV`/`ENV`
being `production`/`prod`, else the `Env` option (defaults `"prod"`). Force it with
`x := true; Options{IsNetworkEnabled: &x}`. Reference:
<https://shipeasy-ai.github.io/sdk-go/pages/configuration.md>

## Evaluate

```go
c := shipeasy.NewClient(acct)                        // construct once per callsite
on := c.GetFlag("new_checkout")                      // bool
on = c.GetFlagOr("new_checkout", true)               // fallback only when UNEVALUATABLE
d := c.GetFlagDetail("new_checkout")                 // d.Value, d.Reason

cfg, ok := c.GetConfig("billing_copy")               // (any, bool)
fallback := c.GetConfigOr("billing_copy", map[string]any{"cta": "Buy"})

paused := c.GetKillswitch("payments_paused")         // true = killed
// Named switch: GetKillswitch(name, switchKey) — an unconfigured key falls back
// to the kill switch's top-level value.
```

`GetFlagOr` returns the fallback only on reason `CLIENT_NOT_READY` /
`FLAG_NOT_FOUND` — a gate that evaluates to `false` returns `false`. Reference:
<https://shipeasy-ai.github.io/sdk-go/pages/flags.md> ·
<https://shipeasy-ai.github.io/sdk-go/pages/killswitches.md>

## Experiments + track (Client-only, end to end)

Experiments are read by **universe** — a mutual-exclusion pool; a unit lands in
<=1 experiment. `Assign()` is side-effect free; the single (deduped) exposure
fires on the first enrolled `Get(...)`. Use `Peek(field, fallback)` to read a
param without logging one.

```go
c := shipeasy.NewClient(acct)                        // construct once per callsite
a := c.Universe("checkout").Assign()                 // Assignment (no getExperiment); no exposure yet
// a.Enrolled bool, a.Name/a.Group string ("" when not enrolled)
color := a.Get("color", "blue")                      // variant ?? universe default ?? fallback; first enrolled read logs the exposure
_ = a.Peek("color", "blue")                          // same lookup, logs NO exposure

c.Track("purchase", map[string]any{"amount": 49})    // conversion for the bound user
```

Reference: <https://shipeasy-ai.github.io/sdk-go/pages/experiments.md> · track
snippet <https://shipeasy-ai.github.io/sdk-go/snippets/metrics/track.md>

## Anonymous traffic

```go
http.ListenAndServe(":8080", shipeasy.Middleware(mux)) // mints __se_anon_id cookie
// in a handler:
c := shipeasy.NewClient(shipeasy.User{"anonymous_id": shipeasy.AnonID(r)})
```

## DevTools overrides on server reads

`shipeasy.Middleware` verifies the signed `se_ov` DevTools cookie once per
request. Bind the client to the request context so overrides apply:
`shipeasy.NewClient(user).WithContext(r.Context())`. Without the middleware use
`ctx := shipeasy.WithRequestOverrides(r.Context(), r.Header.Get("Cookie"))` and
`shipeasy.NewClientContext(ctx, user)`. Precedence: `Override*` > signed cookie >
normal evaluation (reason `ReasonOverride`). Fails closed (needs the project's
override key served by Shipeasy, a valid unexpired signature); unsigned
`?se_gate_` URL params alone are client-only.

Local dev only: `Options{DevOverrides: true}` (default false) also honors the
unsigned `se_ov_dev` cookie the browser SDK writes for `?se_gate_x=true`, and only
in a non-production process (otherwise ignored with one warning). Signed `se_ov`
wins per name.

Cross-subdomain APIs: the browser SDK domain-scopes the cookies, or send
`getOverrideHeaders()` (`X-Shipeasy-Overrides`, cookie syntax); `Middleware`
reads it, or pass `r.Header.Get(shipeasy.OverridesHeader)` as the third arg of
`WithRequestOverrides`. Cookie wins per name; same verification and guards.

## Error reporting — See()

```go
if err := chargeCard(o); err != nil {
    // .To(...) is the terminal — sends the report; extras fold in inline.
    // NEVER .CausesThe(x).Extras(m).To(y) — it splits the consequence sentence.
    shipeasy.See(err).CausesThe("checkout").
        To("use the backup processor", map[string]any{"order_id": o.ID})
}
// Expected control flow reports NOTHING:
shipeasy.ControlFlowException(err).Because("because empty-state path")
```

Inside an HTTP handler prefer `shipeasy.SeeContext(r.Context(), err)` (and
`SeeViolationContext`): `shipeasy.Middleware` parks the browser SDK's
`X-SE-Correlation` header on the request context, so the report carries
`correlation_id` and Shipeasy links the browser's error to this server
exception. Same chain otherwise; plain `See(err)` just can't be linked.

Reference: <https://shipeasy-ai.github.io/sdk-go/pages/error-reporting.md> · snippet
<https://shipeasy-ai.github.io/sdk-go/snippets/ops/see.md>

## Testing (zero network)

```go
// Seed values up front; reads go through the ordinary NewClient(user). Replaces
// prior config, so each test can reconfigure freely.
shipeasy.ConfigureForTesting(shipeasy.TestOptions{
    Flags:       map[string]bool{"new_checkout": true},
    Configs:     map[string]any{"billing_copy": map[string]any{"cta": "Buy now"}},
    Experiments: map[string]shipeasy.ExperimentOverride{"checkout_button": {Group: "treatment", Params: map[string]any{"color": "green"}}},
})
c := shipeasy.NewClient(shipeasy.User{"user_id": "u_1"})
c.GetFlag("new_checkout") // true

shipeasy.OverrideFlag("new_checkout", false) // flip on the spot
shipeasy.ClearOverrides()                    // drop every override (incl. the seed)

// Offline: evaluate the REAL rules from a snapshot or JSON file, no network.
_, _ = shipeasy.ConfigureForOffline(shipeasy.OfflineOptions{Path: "shipeasy-snapshot.json"})
```

Reference: <https://shipeasy-ai.github.io/sdk-go/pages/testing.md>

## OpenFeature (separate nested module)

```bash
go get github.com/shipeasy-ai/sdk-go/openfeature
```

```go
import shipeasyof "github.com/shipeasy-ai/sdk-go/openfeature"

// Assumes shipeasy.Configure(...) ran — the global provider resolves it.
_ = openfeature.SetProviderAndWait(shipeasyof.NewGlobalProvider())
// boolean flags → gates; string/float/int/object → dynamic configs.
```

Reference: <https://shipeasy-ai.github.io/sdk-go/pages/openfeature.md>

## i18n

Translate on the server with `shipeasy.T(key, vars, opts...)` — a numeric
`"count"` picks the CLDR plural form (`key.one` / `.few` / `.many` / `.other`,
then `key`), a missing key returns the key. Values are ICU messages, rendered
identically to the browser loader and every SDK: `{{name}}` / `{name}`,
`{n, number[, integer|percent]}`, `{d, date}` / `{d, time}` (`time.Time`, epoch
ms or ISO string), `{n, plural, [offset:k] =0 {…} one {# …} other {# …}}`,
`{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}`,
`{g, select, female {…} other {…}}`; `#` = locale-formatted number of the
innermost plural. A missing var or malformed block renders its source text; no
apostrophe quoting.
`shipeasy.TFallback(key, fallback, vars, opts...)` returns `fallback` (rendered
with the same vars + plural rules) when the key is missing or the profile is
unreachable. Network off (`ConfigureForTesting`, non-production default) ⇒ both
return the key verbatim. `shipeasy.I18nLocale()` is the
profile's locale; `shipeasy.I18nFormat()` returns `Date` / `Time` / `Number` /
`Currency` / `List` / `ListOr` / `Relative` / `RelativeAmount` in that locale.
In the page `<head>` emit `shipeasy.I18nHeadTags()` (inline strings + loader
tag for ONE profile; `I18nInlineData` / `I18nScriptTag` are the halves). Every
helper takes an optional `shipeasy.TagOptions` — `I18nProfile` picks the
per-request profile, `HideUntilReady` hides the page until strings install; the
public `ClientKey`, `Profile` and `I18nCacheTTL` (default 60s) come from
`Configure`. Same pattern for `shipeasy.BootstrapScriptTag(user)` and
`shipeasy.DevtoolsScriptTag()` (devtools overlay: Shift+Alt+S or `?se=1`).
Reference:
<https://shipeasy-ai.github.io/sdk-go/pages/i18n.md>

## Change listeners

`shipeasy.OnChange(func(){ /* reloaded */ })` fires after a background poll
fetches new data — requires `Configure(shipeasy.Options{Poll: true})`. Reference:
<https://shipeasy-ai.github.io/sdk-go/pages/advanced.md>
