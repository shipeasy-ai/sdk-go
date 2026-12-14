package shipeasy

import (
	"math"
	"strings"
)

// Plural selection for T, mirroring sdk-ts's `i18n.t()` and sdk-ruby's
// Shipeasy::I18n::Plurals:
//
//  1. Suffix keys — with a numeric `count`, T("q.count", {"count": 5}) looks up
//     `q.count.<category>` (zero/one/two/few/many/other), then `q.count.other`,
//     then `q.count`.
//  2. ICU `plural` / `selectordinal` blocks in a value — rendered by
//     formatMessage (i18n_message.go) with pluralCategory / ordinalCategory.
//
// Go's stdlib has no CLDR plural data and this module takes no dependencies, so
// the cardinal rules for common locales are inlined below — the SAME table as
// sdk-ruby's plurals.rb, so every server SDK picks the same form for the same
// count. Any other locale uses the English rule.

// pluralRule gets the absolute value n, its integer part i, and whether n is an
// integer (CLDR `v == 0`).
type pluralRule func(n float64, i int64, isInt bool) string

func ruleOneOther(_ float64, i int64, isInt bool) string {
	if isInt && i == 1 {
		return "one"
	}
	return "other"
}

func ruleOther(float64, int64, bool) string { return "other" }

// fr, pt: 0 and 1 (and anything in between) are "one".
func ruleZeroOne(_ float64, i int64, _ bool) string {
	if i == 0 || i == 1 {
		return "one"
	}
	return "other"
}

func ruleEastSlavic(_ float64, i int64, isInt bool) string {
	if !isInt {
		return "other"
	}
	m10, m100 := i%10, i%100
	switch {
	case m10 == 1 && m100 != 11:
		return "one"
	case m10 >= 2 && m10 <= 4 && !(m100 >= 12 && m100 <= 14):
		return "few"
	default:
		return "many"
	}
}

func rulePolish(_ float64, i int64, isInt bool) string {
	if !isInt {
		return "other"
	}
	m10, m100 := i%10, i%100
	switch {
	case i == 1:
		return "one"
	case m10 >= 2 && m10 <= 4 && !(m100 >= 12 && m100 <= 14):
		return "few"
	default:
		return "many"
	}
}

func ruleCzech(_ float64, i int64, isInt bool) string {
	if !isInt {
		return "many"
	}
	switch {
	case i == 1:
		return "one"
	case i >= 2 && i <= 4:
		return "few"
	default:
		return "other"
	}
}

func ruleArabic(_ float64, i int64, isInt bool) string {
	if !isInt {
		return "other"
	}
	m100 := i % 100
	switch {
	case i == 0:
		return "zero"
	case i == 1:
		return "one"
	case i == 2:
		return "two"
	case m100 >= 3 && m100 <= 10:
		return "few"
	case m100 >= 11 && m100 <= 99:
		return "many"
	default:
		return "other"
	}
}

var pluralRules = map[string]pluralRule{
	"en": ruleOneOther, "de": ruleOneOther, "nl": ruleOneOther, "sv": ruleOneOther,
	"da": ruleOneOther, "nb": ruleOneOther, "no": ruleOneOther, "fi": ruleOneOther,
	"et": ruleOneOther, "it": ruleOneOther, "es": ruleOneOther, "ca": ruleOneOther,
	"el": ruleOneOther, "hu": ruleOneOther, "tr": ruleOneOther, "bg": ruleOneOther,
	"he": ruleOneOther,
	"fr": ruleZeroOne, "pt": ruleZeroOne,
	"ru": ruleEastSlavic, "uk": ruleEastSlavic, "be": ruleEastSlavic,
	"pl": rulePolish,
	"cs": ruleCzech, "sk": ruleCzech,
	"ar": ruleArabic,
	"ja": ruleOther, "zh": ruleOther, "ko": ruleOther, "vi": ruleOther, "th": ruleOther,
	"id": ruleOther, "ms": ruleOther,
}

// localeLang is the lowercased language subtag of a locale or profile name:
// "ru:prod" → "ru", "pt-BR" → "pt", "zh_Hant" → "zh".
func localeLang(locale string) string {
	if i := strings.IndexAny(locale, ":_-"); i >= 0 {
		locale = locale[:i]
	}
	return strings.ToLower(locale)
}

// Ordinal rules (CLDR `type="ordinal"`, the `selectordinal` categories) for
// every language of the cardinal table. Languages not listed here — de, nl,
// ru, pl, ja, … — have no ordinal distinctions: everything is "other". The
// conditions use the integer value n, so a fractional number is "other".

func ordEnglish(_ float64, i int64, isInt bool) string {
	if !isInt {
		return "other"
	}
	m10, m100 := i%10, i%100
	switch {
	case m10 == 1 && m100 != 11:
		return "one"
	case m10 == 2 && m100 != 12:
		return "two"
	case m10 == 3 && m100 != 13:
		return "few"
	}
	return "other"
}

// fr, ms, vi: only 1 is "one" (1er, 2e).
func ordOnlyOne(_ float64, i int64, isInt bool) string {
	if isInt && i == 1 {
		return "one"
	}
	return "other"
}

func ordSwedish(_ float64, i int64, isInt bool) string {
	m10, m100 := i%10, i%100
	if isInt && (m10 == 1 || m10 == 2) && m100 != 11 && m100 != 12 {
		return "one"
	}
	return "other"
}

func ordItalian(_ float64, i int64, isInt bool) string {
	if isInt && (i == 11 || i == 8 || i == 80 || i == 800) {
		return "many"
	}
	return "other"
}

func ordCatalan(_ float64, i int64, isInt bool) string {
	if !isInt {
		return "other"
	}
	switch i {
	case 1, 3:
		return "one"
	case 2:
		return "two"
	case 4:
		return "few"
	}
	return "other"
}

func ordHungarian(_ float64, i int64, isInt bool) string {
	if isInt && (i == 1 || i == 5) {
		return "one"
	}
	return "other"
}

func ordUkrainian(_ float64, i int64, isInt bool) string {
	if isInt && i%10 == 3 && i%100 != 13 {
		return "few"
	}
	return "other"
}

func ordBelarusian(_ float64, i int64, isInt bool) string {
	m10, m100 := i%10, i%100
	if isInt && (m10 == 2 || m10 == 3) && m100 != 12 && m100 != 13 {
		return "few"
	}
	return "other"
}

var ordinalRules = map[string]pluralRule{
	"en": ordEnglish,
	"fr": ordOnlyOne, "ms": ordOnlyOne, "vi": ordOnlyOne,
	"sv": ordSwedish,
	"it": ordItalian,
	"ca": ordCatalan,
	"hu": ordHungarian,
	"uk": ordUkrainian,
	"be": ordBelarusian,
}

// pluralCategory is the CLDR cardinal category of n in locale.
func pluralCategory(locale string, n float64) string {
	rule, ok := pluralRules[localeLang(locale)]
	if !ok {
		rule = ruleOneOther
	}
	return applyPluralRule(rule, n)
}

// ordinalCategory is the CLDR ordinal category of n in locale (the
// `selectordinal` branch). A language missing from the cardinal table uses the
// English rules, like pluralCategory; one in it but not in ordinalRules has
// only "other".
func ordinalCategory(locale string, n float64) string {
	lang := localeLang(locale)
	rule, ok := ordinalRules[lang]
	if !ok {
		if _, known := pluralRules[lang]; known {
			rule = ruleOther
		} else {
			rule = ordEnglish
		}
	}
	return applyPluralRule(rule, n)
}

func applyPluralRule(rule pluralRule, n float64) string {
	a := math.Abs(n)
	if math.IsNaN(a) || math.IsInf(a, 0) {
		return "other"
	}
	fl := math.Floor(a)
	// Past int64 range every value is an integer anyway; clamp so the modulo
	// arithmetic in the rules stays well-defined instead of overflowing.
	i := int64(math.MaxInt64)
	if fl < 9.2e18 {
		i = int64(fl)
	}
	return rule(a, i, a == fl)
}

// numericVar reports v as a finite float64 when it is a Go number. Strings are
// NOT numbers here ("2" picks no plural form), matching sdk-ruby and sdk-ts.
func numericVar(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case int:
		f = float64(n)
	case int8:
		f = float64(n)
	case int16:
		f = float64(n)
	case int32:
		f = float64(n)
	case int64:
		f = float64(n)
	case uint:
		f = float64(n)
	case uint8:
		f = float64(n)
	case uint16:
		f = float64(n)
	case uint32:
		f = float64(n)
	case uint64:
		f = float64(n)
	case float32:
		f = float64(n)
	case float64:
		f = n
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// pluralCandidateKeys lists the keys to try, in order, for key given vars.
func pluralCandidateKeys(key string, vars map[string]any, locale string) []string {
	n, ok := numericVar(vars["count"])
	if !ok {
		return []string{key}
	}
	cat := pluralCategory(locale, n)
	if cat == "other" {
		return []string{key + ".other", key}
	}
	return []string{key + "." + cat, key + ".other", key}
}
