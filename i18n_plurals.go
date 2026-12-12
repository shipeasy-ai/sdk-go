package shipeasy

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Plural selection for T, mirroring sdk-ts's `i18n.t()` and sdk-ruby's
// Shipeasy::I18n::Plurals:
//
//  1. Suffix keys — with a numeric `count`, T("q.count", {"count": 5}) looks up
//     `q.count.<category>` (zero/one/two/few/many/other), then `q.count.other`,
//     then `q.count`.
//  2. ICU blocks in a value — `{count, plural, =0 {…} one {# …} other {# …}}`;
//     `#` is the count and an exact `=N` branch wins over the category.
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

// pluralCategory is the CLDR cardinal category of n in locale.
func pluralCategory(locale string, n float64) string {
	rule, ok := pluralRules[localeLang(locale)]
	if !ok {
		rule = ruleOneOther
	}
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

// varString renders an interpolated / `#` value: integral floats drop the
// ".0" (3.0 → "3"), other numbers use their shortest exact form.
func varString(v any) string {
	switch n := v.(type) {
	case string:
		return n
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(n), 'f', -1, 32)
	case nil:
		return ""
	}
	if f, ok := numericVar(v); ok {
		if f == math.Trunc(f) && math.Abs(f) < 1e15 {
			return strconv.FormatInt(int64(f), 10)
		}
	}
	return fmt.Sprint(v)
}

var interpolationRe = regexp.MustCompile(`\{\{([^{}]+)\}\}`)

// interpolate replaces each `{{name}}` with vars[name] in ONE pass, so a value
// that itself contains `{{other}}` is never re-expanded (and the result does not
// depend on map iteration order). Unknown names are left verbatim.
func interpolate(s string, vars map[string]any) string {
	if len(vars) == 0 || !strings.Contains(s, "{{") {
		return s
	}
	return interpolationRe.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := vars[m[2:len(m)-2]]; ok {
			return varString(v)
		}
		return m
	})
}

var icuPluralHead = regexp.MustCompile(`\{\s*(\w+)\s*,\s*plural\s*,`)

// formatICUPlurals expands ICU plural blocks. A malformed block, or one whose
// variable is missing / not a number, is left verbatim.
func formatICUPlurals(text string, vars map[string]any, locale string) string {
	if !strings.Contains(text, "plural") {
		return text
	}
	var out strings.Builder
	last, pos := 0, 0
	for pos <= len(text) {
		loc := icuPluralHead.FindStringSubmatchIndex(text[pos:])
		if loc == nil {
			break
		}
		start, headEnd := pos+loc[0], pos+loc[1]
		name := text[pos+loc[2] : pos+loc[3]]
		pos = headEnd
		blockEnd := balancedEnd(text, start)
		v, ok := numericVar(vars[name])
		if blockEnd < 0 || !ok {
			continue
		}
		branches, ok := parsePluralBranches(text[headEnd : blockEnd-1])
		if !ok {
			continue
		}
		num := varString(v)
		chosen, found := branches["="+num]
		if !found {
			chosen, found = branches[pluralCategory(locale, v)]
		}
		if !found {
			chosen, found = branches["other"]
		}
		if !found {
			continue
		}
		out.WriteString(text[last:start])
		out.WriteString(strings.ReplaceAll(formatICUPlurals(chosen, vars, locale), "#", num))
		last, pos = blockEnd, blockEnd
	}
	if last == 0 {
		return text
	}
	out.WriteString(text[last:])
	return out.String()
}

// balancedEnd is the index just past the `}` closing the `{` at open, or -1.
func balancedEnd(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

func parsePluralBranches(spec string) (map[string]string, bool) {
	branches := map[string]string{}
	i := 0
	for {
		for i < len(spec) && isSpaceByte(spec[i]) {
			i++
		}
		if i >= len(spec) {
			break
		}
		selStart := i
		for i < len(spec) && spec[i] != '{' && !isSpaceByte(spec[i]) {
			i++
		}
		selector := spec[selStart:i]
		for i < len(spec) && isSpaceByte(spec[i]) {
			i++
		}
		if selector == "" || i >= len(spec) || spec[i] != '{' {
			return nil, false
		}
		end := balancedEnd(spec, i)
		if end < 0 {
			return nil, false
		}
		branches[selector] = spec[i+1 : end-1]
		i = end
	}
	return branches, true
}
