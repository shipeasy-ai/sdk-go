# Installation

The SDK is a standard Go module. Minimum runtime: **Go 1.21**.

```bash
go get github.com/shipeasy-ai/sdk-go
```

Import it (the package name is `shipeasy`; alias the import to match):

```go
import shipeasy "github.com/shipeasy-ai/sdk-go"
```

### Link only the modules you use

The SDK is one core package plus six modules — flags, experiments, events,
errors, i18n and bugreports. `github.com/shipeasy-ai/sdk-go` links all of them.
To link only what you use, import core and those modules and list them in
`Configure`:

```go
import (
    "github.com/shipeasy-ai/sdk-go/core"
    "github.com/shipeasy-ai/sdk-go/flags"
    seerrors "github.com/shipeasy-ai/sdk-go/errors"
)

core.Configure(core.Options{
    APIKey:  os.Getenv("SHIPEASY_SERVER_KEY"),
    Modules: []core.Module{flags.Module, seerrors.Module},
})
```

Only listed modules fetch and answer; a call into one you did not list logs one
warning and returns its not-ready default. See [Modules](modules.md).

## Configure once, bind per request

`Configure` is the front door — call it **once** at process start. It stores the
api key for the whole process and kicks off a fire-and-forget one-shot fetch, so
the first `NewClient(user).GetFlag()` resolves against real rules without an
explicit init. Then build a cheap user-bound `Client` per request and call with
**no** user argument.

```go
shipeasy.Configure(shipeasy.Options{
    // Server key. Keep it server-side — never embed it in the browser.
    APIKey: os.Getenv("SHIPEASY_SERVER_KEY"),

    // Optional: maps YOUR user value (any shape) to the Shipeasy attribute
    // map used for every evaluation. Applied ONCE in NewClient. Omit it and
    // the value passed to NewClient is used as-is (a shipeasy.User / map).
    Attributes: func(u any) shipeasy.User {
        acct := u.(*Account)
        return shipeasy.User{"user_id": acct.ID, "plan": acct.Plan}
    },
})

// Per request — bind the user once, then call with NO user argument:
c := shipeasy.NewClient(acct)        // acct is your own *Account
if c.GetFlag("new_checkout") { /* ... */ }
```

`Configure` is **first-config-wins** (idempotent). `NewClient` **panics** if
`Configure` has not run.

### `Options` reference

Every field is optional except `APIKey`.

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `APIKey` | `string` | — | Server key. Authenticates blob fetches and `/collect`. Keep it server-side. |
| `Modules` | `[]Module` | every module (`shipeasy.Configure`); none, with a warning (`core.Configure`) | The modules to start — only these fetch, poll and answer. See [Modules](modules.md). |
| `Attributes` | `func(any) User` | identity | Transform from your user type to a `User`. Applied **once** in `NewClient(user)`. Omit it to pass a `User`/`map[string]any` straight through. |
| `Poll` | `bool` | `false` | Background poll: an initial fetch plus periodic refresh for a long-running server. Default does a one-shot fetch (serverless-friendly). |
| `NoInitialFetch` | `bool` | `false` | Suppress even the one-shot fetch (the `init=false` escape hatch). Ignored when `Poll` is true. |
| `BaseURL` | `string` | `https://api.shipeasy.ai` | Edge API origin for the flag/experiment blobs. |
| `Env` | `string` | `"prod"` | Published env reported in usage + `See()` telemetry. Also the fallback signal for the environment-derived egress defaults when no `SHIPEASY_ENV`/`APP_ENV`/`GO_ENV`/`ENV` is set. |
| `IsNetworkEnabled` | `*bool` | env-derived | Master egress switch: when off the SDK makes **no** outbound request at all (fetch, `Track`, exposure, internal reports, telemetry) and reads return code defaults / overrides. `nil` ⇒ ON in production, OFF everywhere else (see [Environment-derived egress](configuration.md#environment-derived-egress-defaults)); pass `&true`/`&false` to force it. |
| `IsTrackingEnabled` | `*bool` | env-derived | Usage telemetry / any-outside-logging switch. `nil` ⇒ ON in production, OFF elsewhere; forced off whenever `IsNetworkEnabled` is off. Pass `&true`/`&false` to force it. |
| `DisableTelemetry` | `bool` | `false` | **Deprecated** — prefer `IsTrackingEnabled`. `true` still forces telemetry off; `false` defers to `IsTrackingEnabled` / the env default (it no longer forces telemetry on). |
| `DisableInternalErrorReporting` | `bool` | `false` | Turn off the SDK's internal self-monitoring channel (SDK bugs "on our end", never your project). See [Configuration](configuration.md#fail-safe-reads--the-loglevel-option). Always off in test/offline mode. |
| `TelemetryURL` | `string` | default beacon host | Override the usage beacon host. |
| `PrivateAttributes` | `[]string` | — | Event-property keys stripped from every outbound `/collect` payload (`Track`, exposure, `See` extras). |
| `StickyStore` | `StickyBucketStore` | `nil` | Lock in experiment assignments per bucketing unit. See [Advanced](advanced.md). |
| `LogLevel` | `string` | `"warn"` | SDK log verbosity: `silent`, `error`, `warn`, `info`, `debug`. Gates the `[shipeasy] ` background-failure logs. See [Configuration](configuration.md#fail-safe-reads--the-loglevel-option). |
| `ClientKey` | `string` | — | **Public** client key (`sdk_client_…`) — the default the SSR i18n / devtools tags carry. Never the server key. See [Advanced](advanced.md#ssr-bootstrap). |
| `Profile` | `string` | `"en:prod"` | Default i18n profile the SSR tags carry. See [i18n](i18n.md). |
| `ProjectID` | `string` | — | Your project id (`proj_…`) — read by `DevtoolsScriptTag`. See [Advanced](advanced.md#devtools-overlay-tag). |
| `CDNBaseURL` | `string` | `https://cdn.shipeasy.ai` | CDN origin the SSR tags are built against, and that `T` fetches i18n strings from. |
| `I18nCacheTTL` | `time.Duration` | `60s` | How long `T` / `I18nHeadTags` reuse a profile's fetched strings. Negative disables caching. See [i18n](i18n.md). |

The full init/poll vs one-shot semantics and change listeners live on the
[Configuration](configuration.md) page.

### Server key from the environment

The SDK authenticates with your project's **server** key. Read it from the
environment — never hard-code it:

```bash
export SHIPEASY_SERVER_KEY="sk_server_..."
```

## Anonymous visitors — `Middleware` + `AnonID`

For logged-out traffic you need a *stable* unit so a fractional rollout buckets
the same on the server and in the browser. `shipeasy.Middleware` mints a
first-party `__se_anon_id` cookie (a cross-SDK contract — the browser SDK reads
the same cookie) for any request that lacks one and exposes it via
`shipeasy.AnonID(r)`. Wrap your router once; in each handler pass the id as the
bucketing unit when the visitor is logged out:

```go
user := shipeasy.User{"anonymous_id": shipeasy.AnonID(r)} // or {"user_id": ...} once logged in
```

`Middleware` also verifies the signed DevTools override cookie once per request;
bind clients with `shipeasy.NewClient(user).WithContext(r.Context())` so a
signed-in DevTools user's overrides reach server-side reads (see
[Advanced](advanced.md#devtools-overrides-on-server-reads)).

The framework sections below show exactly where `Middleware` and `Configure` go.

## net/http

```go
package main

import (
    "net/http"
    "os"

    shipeasy "github.com/shipeasy-ai/sdk-go"
)

func main() {
    // Once, at process start.
    shipeasy.Configure(shipeasy.Options{APIKey: os.Getenv("SHIPEASY_SERVER_KEY")})

    mux := http.NewServeMux()
    mux.HandleFunc("/", handler)

    // Wrap the mux so every request gets the __se_anon_id cookie.
    http.ListenAndServe(":8080", shipeasy.Middleware(mux))
}

func handler(w http.ResponseWriter, r *http.Request) {
    // Bind the user once per request (cheap).
    c := shipeasy.NewClient(shipeasy.User{"anonymous_id": shipeasy.AnonID(r)})
    if c.GetFlag("new_checkout") {
        // new behaviour
    }
}
```

## Gin

`shipeasy.Middleware` is a standard `func(http.Handler) http.Handler`, so adapt
it with `gin.WrapH`, or read the id directly from the request inside a handler.

```go
package main

import (
    "net/http"
    "os"

    "github.com/gin-gonic/gin"
    shipeasy "github.com/shipeasy-ai/sdk-go"
)

func main() {
    shipeasy.Configure(shipeasy.Options{APIKey: os.Getenv("SHIPEASY_SERVER_KEY")})

    r := gin.Default()

    // Run the anon-id middleware as a Gin middleware: mint/read the cookie,
    // then hand the (mutated) request to the next handler in the chain.
    r.Use(func(ctx *gin.Context) {
        shipeasy.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
            ctx.Request = req // carries the resolved AnonID in its context
        })).ServeHTTP(ctx.Writer, ctx.Request)
        ctx.Next()
    })

    r.GET("/", func(ctx *gin.Context) {
        c := shipeasy.NewClient(shipeasy.User{"anonymous_id": shipeasy.AnonID(ctx.Request)})
        if c.GetFlag("new_checkout") {
            // new behaviour
        }
        ctx.String(http.StatusOK, "ok")
    })

    r.Run(":8080")
}
```

## Echo

```go
package main

import (
    "net/http"
    "os"

    "github.com/labstack/echo/v4"
    shipeasy "github.com/shipeasy-ai/sdk-go"
)

func main() {
    shipeasy.Configure(shipeasy.Options{APIKey: os.Getenv("SHIPEASY_SERVER_KEY")})

    e := echo.New()

    // Echo accepts a standard net/http middleware via echo.WrapMiddleware.
    e.Use(echo.WrapMiddleware(shipeasy.Middleware))

    e.GET("/", func(ctx echo.Context) error {
        c := shipeasy.NewClient(shipeasy.User{"anonymous_id": shipeasy.AnonID(ctx.Request())})
        if c.GetFlag("new_checkout") {
            // new behaviour
        }
        return ctx.String(http.StatusOK, "ok")
    })

    e.Start(":8080")
}
```

## Chi

Chi's middleware signature *is* `func(http.Handler) http.Handler`, so
`shipeasy.Middleware` plugs straight in:

```go
package main

import (
    "net/http"
    "os"

    "github.com/go-chi/chi/v5"
    shipeasy "github.com/shipeasy-ai/sdk-go"
)

func main() {
    shipeasy.Configure(shipeasy.Options{APIKey: os.Getenv("SHIPEASY_SERVER_KEY")})

    r := chi.NewRouter()
    r.Use(shipeasy.Middleware) // plugs in directly — no adapter needed

    r.Get("/", func(w http.ResponseWriter, req *http.Request) {
        c := shipeasy.NewClient(shipeasy.User{"anonymous_id": shipeasy.AnonID(req)})
        if c.GetFlag("new_checkout") {
            // new behaviour
        }
        w.Write([]byte("ok"))
    })

    http.ListenAndServe(":8080", r)
}
```

## Background polling for long-running servers

By default `Configure` does a one-shot background fetch — no polling. A
long-running server that wants flags to stay fresh without a redeploy opts into
the background poll loop by setting `Poll: true`. You never start the fetch
yourself — `Configure` owns the lifecycle either way:

```go
shipeasy.Configure(shipeasy.Options{
    APIKey: os.Getenv("SHIPEASY_SERVER_KEY"),
    Poll:   true, // initial fetch + periodic refresh (default: one-shot)
})
```

See [Configuration](configuration.md) for the one-shot vs poll details and change
listeners (`OnChange`).

## OpenFeature provider (optional, separate module)

The OpenFeature provider lives in its own nested module so the base SDK does not
pull in `github.com/open-feature/go-sdk` for consumers that don't use it:

```bash
go get github.com/shipeasy-ai/sdk-go/openfeature
```

```go
import shipeasyof "github.com/shipeasy-ai/sdk-go/openfeature"
```

After `shipeasy.Configure(...)`, register `shipeasyof.NewGlobalProvider()` — it
resolves the engine `Configure` built. See the [OpenFeature](openfeature.md) page
for wiring.
