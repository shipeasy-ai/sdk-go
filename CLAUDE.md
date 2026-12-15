# CLAUDE.md — shipeasy-go

Guidance for AI agents (and humans) working in this repository.

## What this is

`github.com/shipeasy-ai/sdk-go` — the **server** SDK for
[Shipeasy](https://shipeasy.ai): feature flags, dynamic configs, kill switches,
A/B experiments, metric tracking, `See()` error reporting, and SSR/i18n helpers.
Server-key only; never embed in a browser. Evaluation is local against a cached
blob. The OpenFeature provider lives in the nested module `./openfeature`.

## The documented public surface (this is a contract)

Users are taught exactly **two** things, and the docs must never drift from them:

1. **`Configure()`** — and its siblings `ConfigureForTesting()` /
   `ConfigureForOffline()` — for setup.
2. **`NewClient(user)`** — the cheap, user-bound handle for *all* reads
   (`GetFlag` / `GetFlagOr` / `GetFlagDetail` / `GetConfig` / `GetConfigOr` /
   `GetKillswitch` / `Track`, plus universe assignment via `Universe(name).Assign()`).

Plus the package-level helpers that let users avoid the heavyweight object:
`OverrideFlag` / `OverrideConfig` / `OverrideExperiment` / `ClearOverrides`,
`OnChange`, `BootstrapScriptTag` / `I18nScriptTag` / `I18nHeadTags` / `I18nInlineData` /
`DevtoolsScriptTag`, server-side i18n (`T` / `TFallback` / `I18nLocale` / `I18nFormat` /
`I18nStringsFor`), the global-form
`openfeature.NewGlobalProvider()`, and the `See()` family.

**The `Engine` type is an internal detail. Do NOT document it.** It stays public
(`NewEngine`) for advanced/back-compat use, but no page, snippet, skill, or the
README should tell a user to construct or call an `Engine`. New user-facing
capability should get a `Configure`-style or package-level affordance, then be
documented through that.

## Modules (layout)

The SDK is one core package plus six module packages (see `docs/pages/modules.md`
and the monorepo `sdk-design` skill, "every SDK is modular"):

- `core/` — shared infra only: `Options` (incl. `Modules []Module`), keys/base
  URLs, env + network switch, logging, telemetry, internal error reporting,
  identity (`Attributes`, anon id, `Middleware`), `/collect` transport
  (`Runtime.PostCollect`), `Client`, the module registry, init/poll lifecycle,
  test/offline constructors. **Core never imports a module package.** It reaches
  a module only through the per-engine instance `Module.Start(rt)` returns,
  via unexported interfaces in `core/module.go` that modules satisfy
  structurally.
- `flags/`, `experiments/`, `events/`, `errors/` (package `errors`; docs alias it
  `seerrors`), `i18n/`, `bugreports/` — each exports `Module`, registers the
  feeds it needs with `rt.AddFeed` (only `flags` → `/sdk/flags`, `experiments` →
  both), and owns all of its feature logic.
- `internal/rules` — the shared gate/experiment evaluator + blob store + signed
  override cookie, used by `flags` and `experiments` only. `internal/seewire` —
  the see() wire event, shared by core's internal reporting and `errors`.
  `internal/version` — the `SDK` version const (**bump it with `VERSION`**;
  `version_test.go` fails when they disagree). `internal/testhooks` — func vars
  core fills in `init()` so this module's tests reach internals without new
  public API.
- The root package (`shipeasy.go`) is the **all-in-one barrel**: type aliases +
  re-exports, `AllModules()`, and nil `Options.Modules` ⇒ every module. Its
  `Engine` wraps `*core.Engine` to keep the old `See`/`T`/`I18n*` methods.

Rules: a read on a missing module warns once per module+API
(`core.MissingModuleMessage`) and returns the not-ready default — never panics;
`Override*` test helpers panic. Isolation is tested: `TestModuleIsolation` runs
`go list -deps` on the single-module programs in `testdata/isolation/` and fails
if another module (or `internal/rules` outside flags/experiments) is linked.
Keep the base module free of third-party dependencies.

## HARD RULE: change the SDK → update the docs in the SAME change

`docs/` is the published, user-facing source of truth (rendered at
<https://shipeasy-ai.github.io/sdk-go/> and ingested by the Shipeasy CLI/MCP
`docs` tooling and the central docs portal). If you change the SDK's **public API
or behaviour**, you MUST update the docs in the same commit:

- New/changed/removed public function, method, field, default, or return shape →
  update the relevant `docs/pages/*.md`, the matching `docs/snippets/**`, and
  `docs/skill/SKILL.md`.
- New page / snippet / placeholder → also update `docs/manifest.json`.
- See [`docs/CLAUDE.md`](docs/CLAUDE.md) for the docs structure and conventions.

**`README.md` is generated — do not hand-edit it.** It is assembled from the docs
by `internal/genreadme` (which also syncs the embedded `cmd/shipeasy-skill/SKILL.md`).
After editing `docs/`, run:

```bash
go run ./internal/genreadme
```

CI (`.github/workflows/tests.yml`) re-runs it and fails if `README.md` or the
embedded skill is out of date, so commit the regenerated files.

## Versioning & release

- Bump the `VERSION` file and add a `CHANGELOG.md` entry.
- Publishing is **push-to-`main`**: the publish workflow self-tags `v$VERSION` and
  the Go module proxy serves it. A version-bumped push to `main` IS the release.

## Checks before you commit

- `go vet ./... && go test ./...` (base module) and the same in `openfeature/`
  (separate module). The suite is hermetic — no network. CI runs Go 1.21–1.23.
- New public behaviour ships with a test.
- Docs updated per the hard rule; `docs/manifest.json` stays valid JSON and every
  path it lists exists.
- `go run ./internal/genreadme` and commit the result (CI checks it's in sync).
