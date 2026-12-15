package i18n

import "testing"

func TestI18nICUMalformedAndNested(t *testing.T) {
	if got := formatMessage("{n, plural, one {x}", map[string]any{"n": 1}, "en"); got != "{n, plural, one {x}" {
		t.Errorf("unbalanced block: %q", got)
	}
	if got := formatMessage("{n, plural, one {x} other {y}}", nil, "en"); got != "{n, plural, one {x} other {y}}" {
		t.Errorf("missing var: %q", got)
	}
	got := formatMessage("{n, plural, one {a {m, plural, one {# m} other {# ms}}} other {# n}}", map[string]any{"n": 1, "m": 3}, "en")
	if got != "a 3 ms" {
		t.Errorf("nested: %q", got)
	}
}

func TestI18nPluralCategoryFamilies(t *testing.T) {
	for _, tc := range []struct {
		locale string
		n      float64
		want   string
	}{
		{"pl", 22, "few"}, {"pl", 25, "many"}, {"cs", 3, "few"}, {"cs", 1.5, "many"},
		{"fr", 0, "one"}, {"ar", 2, "two"}, {"ar", 0, "zero"}, {"ar", 11, "many"},
		{"ja", 1, "other"}, {"xx-unknown", 1, "one"}, {"ru:prod", 5, "many"},
		{"pt-BR", 1, "one"}, {"en", -1, "one"},
	} {
		if got := pluralCategory(tc.locale, tc.n); got != tc.want {
			t.Errorf("pluralCategory(%q, %v) = %q want %q", tc.locale, tc.n, got, tc.want)
		}
	}
}

func TestI18nLocaleFromProfile(t *testing.T) {
	for in, want := range map[string]string{
		"ru:prod": "ru", "pt-BR:staging": "pt-BR", "zh-Hant:prod": "zh-Hant", "marketing": "", "": "",
	} {
		if got := localeFromProfile(in); got != want {
			t.Errorf("localeFromProfile(%q) = %q want %q", in, got, want)
		}
	}
}

func TestParseI18nBlobRejectsNonObject(t *testing.T) {
	if _, _, err := parseI18nBlob([]byte("[1,2]")); err == nil {
		t.Fatal("non-object blob should fail")
	}
}
