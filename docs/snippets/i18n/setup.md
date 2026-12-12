Emit the i18n head tags for the `{{PROFILE}}` profile: the strings inline plus the browser loader (public client key), both for the same profile. Assumes `Configure()` ran at startup — see Installation.

```go
// I18nHeadTags is package-level — it runs off the global Configure(). Emit the
// returned markup in your document <head>. EVERY argument is optional: the
// PUBLIC client key, profile and CDN origin come from Configure(Options{
// ClientKey: ..., Profile: "{{PROFILE}}", ProjectID: ...}).
//   TagOptions{}   optional: I18nProfile (per-request language), ClientKey,
//                  BaseURL, HideUntilReady — pass one to override a single call
head := shipeasy.I18nHeadTags(shipeasy.TagOptions{I18nProfile: "{{PROFILE}}"})

// Devtools overlay (Shift+Alt+S or ?se=1) — opens only for a signed-in
// Shipeasy session, so gating it on staff/env is optional.
devtools := shipeasy.DevtoolsScriptTag()
_, _ = head, devtools
```
