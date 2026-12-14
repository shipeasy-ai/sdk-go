package shipeasy

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// Cross-renderer message-formatting golden vectors. testdata/i18n-message-vectors.json
// is a byte-identical copy of the shipeasy monorepo's
// packages/core/src/i18n/__fixtures__/message-vectors.json — never edit it.
// Every renderer (sdk-ts i18n.t, the CDN loader's window.i18n.t, every server
// SDK's T) must turn message + vars in locale into exactly expected.

type messageVectors struct {
	Version int `json:"version"`
	Cases   []struct {
		Name     string         `json:"name"`
		Locale   string         `json:"locale"`
		Message  string         `json:"message"`
		Vars     map[string]any `json:"vars"`
		Expected string         `json:"expected"`
	} `json:"cases"`
}

func TestI18nMessageVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/i18n-message-vectors.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var v messageVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	if len(v.Cases) != 64 {
		t.Fatalf("expected 64 vectors, loaded %d", len(v.Cases))
	}
	for _, c := range v.Cases {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			if got := formatMessage(c.Message, c.Vars, c.Locale); got != c.Expected {
				t.Errorf("formatMessage(%q, %v, %q)\n got  %q\n want %q", c.Message, c.Vars, c.Locale, got, c.Expected)
			}
		})
	}
}

func TestI18nOrdinalCategory(t *testing.T) {
	for _, tc := range []struct {
		locale string
		n      float64
		want   string
	}{
		{"en", 1, "one"}, {"en", 2, "two"}, {"en", 3, "few"}, {"en", 4, "other"},
		{"en", 11, "other"}, {"en", 12, "other"}, {"en", 13, "other"},
		{"en", 21, "one"}, {"en", 112, "other"}, {"en", 1.5, "other"}, {"en", -1, "one"},
		{"fr", 1, "one"}, {"fr", 2, "other"}, {"ms", 1, "one"}, {"vi", 1, "one"},
		{"sv", 2, "one"}, {"sv", 12, "other"}, {"sv", 22, "one"},
		{"it", 8, "many"}, {"it", 11, "many"}, {"it", 800, "many"}, {"it", 9, "other"},
		{"ca", 3, "one"}, {"ca", 2, "two"}, {"ca", 4, "few"}, {"ca", 5, "other"},
		{"hu", 5, "one"}, {"uk", 23, "few"}, {"uk", 13, "other"},
		{"be", 22, "few"}, {"be", 12, "other"},
		{"ru", 1, "other"}, {"de", 1, "other"}, {"ja", 2, "other"}, {"pl", 3, "other"},
		{"ru:prod", 3, "other"}, {"pt-BR", 1, "other"}, {"xx", 2, "two"},
	} {
		if got := ordinalCategory(tc.locale, tc.n); got != tc.want {
			t.Errorf("ordinalCategory(%q, %v) = %q want %q", tc.locale, tc.n, got, tc.want)
		}
	}
}

func TestI18nMessageGoValues(t *testing.T) {
	d := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, msg string
		vars      map[string]any
		locale    string
		want      string
	}{
		{"time.Time date", "{d, date}", map[string]any{"d": d}, "ru", "05.03.2026"},
		{"*time.Time date", "{d, date, long}", map[string]any{"d": &d}, "de", "5.3.2026"},
		{"zero time verbatim", "{d, date}", map[string]any{"d": time.Time{}}, "en", "{d, date}"},
		{"time of day", "{d, time}", map[string]any{"d": time.Date(2026, 3, 5, 15, 4, 0, 0, time.UTC)}, "en", "3:04 PM"},
		{"date-only ISO", "{d, date}", map[string]any{"d": "2026-03-05"}, "en", "3/5/2026"},
		{"bool select", "{b, select, true {yes} other {no}}", map[string]any{"b": true}, "en", "yes"},
		{"int64 plural", "{n, plural, one {# item} other {# items}}", map[string]any{"n": int64(2000)}, "fr", "2 000 items"},
		{"json.Number", "{n, number}", map[string]any{"n": json.Number("1234.5")}, "en", "1,234.5"},
		{"percent de", "{p, number, percent}", map[string]any{"p": 0.5}, "de", "50 %"},
		{"percent rounds half up", "{p, number, percent}", map[string]any{"p": 0.075}, "en", "8%"},
		{"percent tr", "{p, number, percent}", map[string]any{"p": 0.25}, "tr", "%25"},
		{"negative integer", "{n, number, integer}", map[string]any{"n": -2.5}, "en", "-3"},
		{"hex string is a number", "{n, number}", map[string]any{"n": "0x10"}, "en", "16"},
		{"Infinity is not a number", "{n, number}", map[string]any{"n": "Infinity"}, "en", "{n, number}"},
		{"float string form", "{n}", map[string]any{"n": 1e21}, "en", "1e+21"},
		{"small float form", "{n}", map[string]any{"n": 1.5e-7}, "en", "1.5e-7"},
		{"nil vars", "{n} {{n}}", nil, "en", "{n} {{n}}"},
		{"dotted legacy name is literal", "{{user.name}}", map[string]any{"user.name": "x"}, "en", "{{user.name}}"},
		{"selectordinal offset is a selector", "{n, selectordinal, offset:1 other {#}}", map[string]any{"n": 3}, "en", "{n, selectordinal, offset:1 other {#}}"},
		{"plural without branches", "{n, plural}", map[string]any{"n": 3}, "en", "{n, plural}"},
		{"NBSP between branches", "{n, plural, one {a} other {b}}", map[string]any{"n": 2}, "en", "b"},
	} {
		if got := formatMessage(tc.msg, tc.vars, tc.locale); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

// The public T / TFallback path renders values and fallbacks with the same
// formatter.
func TestI18nTRendersSelectAndDate(t *testing.T) {
	s := newI18nServer(t, map[string]any{"ru:prod": map[string]any{"locale": "ru", "strings": map[string]any{
		"reply": "{g, select, female {Она ответила} male {Он ответил} other {Они ответили}}",
		"due":   "Срок {d, date}",
		"place": "{n, selectordinal, other {#-е место}}",
	}}})
	eng := i18nEngine(t, s)
	ru := TagOptions{I18nProfile: "ru:prod"}
	eq(t, "select", eng.T("reply", map[string]any{"g": "female"}, ru), "Она ответила")
	eq(t, "select other", eng.T("reply", map[string]any{"g": "x"}, ru), "Они ответили")
	eq(t, "select missing", eng.T("reply", nil, ru), "{g, select, female {Она ответила} male {Он ответил} other {Они ответили}}")
	eq(t, "date ISO", eng.T("due", map[string]any{"d": "2026-03-05T12:00:00Z"}, ru), "Срок 05.03.2026")
	eq(t, "date time.Time", eng.T("due", map[string]any{"d": time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}, ru), "Срок 13.12.2026")
	eq(t, "selectordinal", eng.T("place", map[string]any{"n": 1200}, ru), "1 200-е место")
	eq(t, "fallback select", eng.TFallback("nope", "{g, select, male {He} other {They}} replied", map[string]any{"g": "male"}, ru), "He replied")
	eq(t, "fallback date", eng.TFallback("nope", "Due {d, date}", map[string]any{"d": time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)}, TagOptions{I18nProfile: "en:prod"}), "Due 3/5/2026")
}
