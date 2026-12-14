Translate on the server with `shipeasy.T` — a numeric `count` picks the plural form for the `{{PROFILE}}` locale, a missing key returns the key. Assumes `Configure()` ran at startup with the public `ClientKey` — see Installation.

```go
label := shipeasy.T("checkout.cta", nil)
// TFallback: the default copy, rendered with vars, when the key is missing.
hello := shipeasy.TFallback("greeting", "Hello {{name}}", map[string]any{"name": "Sam"})
items := shipeasy.T("cart.count", map[string]any{"count": 3},
    shipeasy.TagOptions{I18nProfile: "{{PROFILE}}"})
// ICU messages: select / plural / selectordinal / number / date arguments.
reply := shipeasy.TFallback("reply", "{g, select, female {She} other {They}} replied {d, date}",
    map[string]any{"g": "female", "d": time.Now()}) // e.g. "She replied 3/5/2026" in en

// Dates, numbers, money and lists in the same locale.
f := shipeasy.I18nFormat(shipeasy.TagOptions{I18nProfile: "{{PROFILE}}"})
total := f.Currency(42.5, "EUR")
_, _, _, _, _ = label, hello, items, reply, total
```
