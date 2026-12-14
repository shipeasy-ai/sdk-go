package shipeasy

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Message formatting for T / TFallback — the ICU MessageFormat subset every
// Shipeasy renderer implements identically: sdk-ts's `i18n.t()`
// (src/client/i18n-message.ts), the CDN loader's `window.i18n.t` and every
// server SDK. The cross-renderer contract is the golden vectors in
// testdata/i18n-message-vectors.json (vendored byte-for-byte from the shipeasy
// monorepo's packages/core/src/i18n/__fixtures__/message-vectors.json — never
// edit the copy).
//
//	{{name}}                         legacy interpolation (String(value))
//	{name}                           ICU simple argument (String(value))
//	{n, number}                      locale number; styles: integer, percent
//	{d, date} / {d, time}            locale date / time of day (styles short,
//	                                 medium, long, full parse but render the
//	                                 default form: I18nFormatter has no
//	                                 month-name data)
//	{n, plural, [offset:k] =0 {…} one {…} other {…}}
//	{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}
//	{g, select, female {…} male {…} other {…}}
//	#                                inside a plural/selectordinal branch: the
//	                                 number (minus offset), locale-formatted
//
// Branch bodies are messages themselves, so blocks nest. Variable VALUES are
// never parsed — a value containing braces renders as-is.
//
// Never panics. An argument whose variable is missing (absent or nil), whose
// value can't be formatted, or whose block doesn't parse (unbalanced braces,
// unknown type, no matching branch and no `other`) renders as its own source
// text, verbatim. Braces that don't open an argument (`{"a":1}`, a lone `{`)
// are literal text. There is no apostrophe quoting: `'{'` is a quote, a brace
// and a quote.

// messageLocale normalises a locale or profile name: "ru:prod" → "ru"; a
// missing or malformed tag → "en".
func messageLocale(locale string) string {
	if l := localeFromProfile(locale); l != "" {
		return l
	}
	return "en"
}

// isJSSpace is JavaScript's `\s`: Unicode White_Space minus U+0085, plus U+FEFF.
func isJSSpace(r rune) bool {
	return (unicode.IsSpace(r) && r != 0x85) || r == 0xFEFF
}

// isWordByte is the ASCII `\w` class.
func isWordByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// skipSpace returns the index of the first non-whitespace rune at or after i.
func skipSpace(s string, i int) int {
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !isJSSpace(r) {
			return i
		}
		i += size
	}
	return i
}

func skipWord(s string, i int) int {
	for i < len(s) && isWordByte(s[i]) {
		i++
	}
	return i
}

// readBraced reads the balanced `{...}` opening at s[open]. It returns the
// inner text and the index just past the closing brace; ok is false when the
// braces never balance.
func readBraced(s string, open int) (body string, end int, ok bool) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[open+1 : i], i + 1, true
			}
		}
	}
	return "", 0, false
}

// argHead splits an argument body into `name`, `, type` and `, rest`
// (`^\s*(\w+)\s*(?:,\s*(\w+)\s*(?:,([\s\S]*))?)?$`). hasType / hasRest report
// whether those parts are present; ok is false when the body is not an argument.
func argHead(body string) (name, typ, rest string, hasType, hasRest, ok bool) {
	i := skipSpace(body, 0)
	j := skipWord(body, i)
	if j == i {
		return
	}
	name = body[i:j]
	i = skipSpace(body, j)
	if i == len(body) {
		ok = true
		return
	}
	if body[i] != ',' {
		return
	}
	i = skipSpace(body, i+1)
	j = skipWord(body, i)
	if j == i {
		return
	}
	typ, hasType = body[i:j], true
	i = skipSpace(body, j)
	if i == len(body) {
		ok = true
		return
	}
	if body[i] != ',' {
		return
	}
	rest, hasRest, ok = body[i+1:], true, true
	return
}

// branchSet is the `selector {body}` pairs of a plural/select block; the first
// occurrence of a selector wins.
type branchSet struct {
	bodies map[string]string
	offset float64
}

func (b branchSet) get(sel string) (string, bool) {
	s, ok := b.bodies[sel]
	return s, ok
}

// parseBranches parses `[offset:k] sel {body} sel {body} …`; ok is false when
// the spec is malformed or has no branch.
func parseBranches(spec string, allowOffset bool) (branchSet, bool) {
	b := branchSet{bodies: map[string]string{}}
	i := 0
	for i < len(spec) {
		i = skipSpace(spec, i)
		if i >= len(spec) {
			break
		}
		selStart := i
		for i < len(spec) && spec[i] != '{' {
			r, size := utf8.DecodeRuneInString(spec[i:])
			if isJSSpace(r) {
				break
			}
			i += size
		}
		selector := spec[selStart:i]
		if allowOffset && len(b.bodies) == 0 && strings.HasPrefix(selector, "offset:") {
			k, ok := jsStringToNumber(selector[len("offset:"):])
			if !ok {
				return branchSet{}, false
			}
			b.offset = k
			continue
		}
		i = skipSpace(spec, i)
		if selector == "" || i >= len(spec) || spec[i] != '{' {
			return branchSet{}, false
		}
		body, end, ok := readBraced(spec, i)
		if !ok {
			return branchSet{}, false
		}
		if _, dup := b.bodies[selector]; !dup {
			b.bodies[selector] = body
		}
		i = end
	}
	return b, len(b.bodies) > 0
}

var (
	jsDecimalRe = regexp.MustCompile(`^[+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
	jsRadixRe   = regexp.MustCompile(`^0(?:[xX][0-9a-fA-F]+|[oO][0-7]+|[bB][01]+)$`)
)

// jsStringToNumber is JavaScript's Number(string) restricted to finite
// results: surrounding whitespace is ignored, "" is 0, decimal / exponent /
// 0x / 0o / 0b literals parse, anything else (and ±Infinity) is not a number.
func jsStringToNumber(s string) (float64, bool) {
	s = strings.TrimFunc(s, isJSSpace)
	if s == "" {
		return 0, true
	}
	if jsRadixRe.MatchString(s) {
		n, ok := new(big.Int).SetString(s, 0)
		if !ok {
			return 0, false
		}
		f, _ := new(big.Float).SetInt(n).Float64()
		return f, !math.IsInf(f, 0)
	}
	if !jsDecimalRe.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

// messageNumber is a variable as a finite number: a Go number, a json.Number,
// or a numeric string ("2500", " 1.5 ").
func messageNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case string:
		if strings.TrimFunc(n, isJSSpace) == "" {
			return 0, false
		}
		return jsStringToNumber(n)
	case json.Number:
		return messageNumber(string(n))
	}
	return numericVar(v)
}

// jsMaxDateMs is the ECMAScript time-value range: ±8.64e15 ms from the epoch.
const jsMaxDateMs = 8.64e15

var isoLayouts = []struct {
	layout string
	local  bool // no zone designator: local time, like JS date-time forms
}{
	{time.RFC3339Nano, false},
	{"2006-01-02T15:04Z07:00", false},
	{"2006-01-02T15:04:05.999999999", true},
	{"2006-01-02T15:04", true},
	{"2006-01-02", false},
	{"2006-01", false},
	{"2006", false},
}

// messageDate is a variable as an instant: a time.Time (non-zero), epoch
// milliseconds (any Go number or json.Number), or an ISO-8601 string. A
// string with a zone designator — and a date-only one, which is UTC — keeps
// that zone; a date-time without one is local time.
func messageDate(v any) (time.Time, bool) {
	switch d := v.(type) {
	case time.Time:
		return d, !d.IsZero()
	case *time.Time:
		if d == nil {
			return time.Time{}, false
		}
		return *d, !d.IsZero()
	case string:
		s := strings.TrimFunc(d, isJSSpace)
		for _, l := range isoLayouts {
			var t time.Time
			var err error
			if l.local {
				t, err = time.ParseInLocation(l.layout, s, time.Local)
			} else {
				t, err = time.Parse(l.layout, s)
			}
			if err == nil {
				return t, true
			}
		}
		return time.Time{}, false
	case json.Number:
		f, ok := jsStringToNumber(string(d))
		if !ok {
			return time.Time{}, false
		}
		return epochMs(f)
	}
	if f, ok := numericVar(v); ok {
		return epochMs(f)
	}
	return time.Time{}, false
}

func epochMs(f float64) (time.Time, bool) {
	if math.Abs(f) > jsMaxDateMs {
		return time.Time{}, false
	}
	return time.UnixMilli(int64(f)), true
}

// jsNumberString is JavaScript's String(number): integral values without a
// fraction ("3"), exponent form below 1e-6 and from 1e21 ("1e+21").
func jsNumberString(f float64, bitSize int) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	}
	if a := math.Abs(f); a >= 1e21 || a < 1e-6 {
		s := strconv.FormatFloat(f, 'e', -1, bitSize)
		e := strings.IndexByte(s, 'e')
		exp, err := strconv.Atoi(s[e+1:])
		if err != nil {
			return s
		}
		sign := "+"
		if exp < 0 {
			sign, exp = "-", -exp
		}
		return s[:e] + "e" + sign + strconv.Itoa(exp)
	}
	return strconv.FormatFloat(f, 'f', -1, bitSize)
}

// messageString is a variable as text — String(value) in the reference
// renderer. Numbers are never locale-formatted here.
func messageString(v any) string {
	switch n := v.(type) {
	case string:
		return n
	case json.Number:
		if f, ok := jsStringToNumber(string(n)); ok {
			return jsNumberString(f, 64)
		}
		return string(n)
	case float64:
		return jsNumberString(n, 64)
	case float32:
		return jsNumberString(float64(n), 32)
	case int:
		return strconv.FormatInt(int64(n), 10)
	case int8:
		return strconv.FormatInt(int64(n), 10)
	case int16:
		return strconv.FormatInt(int64(n), 10)
	case int32:
		return strconv.FormatInt(int64(n), 10)
	case int64:
		return strconv.FormatInt(n, 10)
	case uint:
		return strconv.FormatUint(uint64(n), 10)
	case uint8:
		return strconv.FormatUint(uint64(n), 10)
	case uint16:
		return strconv.FormatUint(uint64(n), 10)
	case uint32:
		return strconv.FormatUint(uint64(n), 10)
	case uint64:
		return strconv.FormatUint(n, 10)
	case bool:
		return strconv.FormatBool(n)
	}
	return fmt.Sprint(v)
}

type messageCtx struct {
	vars   map[string]any
	locale string
	fmt    I18nFormatter
}

// renderArg renders the argument `{body}` whose full text is source. ok is
// false when body isn't an argument at all (the caller then treats `{` as text).
func renderArg(body, source string, ctx *messageCtx, pound *string) (out string, ok bool) {
	name, typ, rest, hasType, hasRest, isArg := argHead(body)
	if !isArg {
		return "", false
	}
	v := ctx.vars[name]
	if v == nil {
		return source, true
	}
	style := strings.TrimFunc(rest, isJSSpace)
	if !hasType {
		return messageString(v), true
	}
	switch typ {
	case "number":
		n, ok := messageNumber(v)
		if !ok {
			return source, true
		}
		switch style {
		case "integer":
			return ctx.fmt.formatNumber(n, 0, 0), true
		case "percent":
			return ctx.fmt.percent(n), true
		}
		return ctx.fmt.Number(n), true
	case "date", "time":
		// Styles (short/medium/long/full) render the default form: the
		// built-in formatter carries no month or weekday names.
		d, ok := messageDate(v)
		if !ok {
			return source, true
		}
		if typ == "date" {
			return ctx.fmt.Date(d), true
		}
		return ctx.fmt.Time(d), true
	case "plural", "selectordinal":
		n, ok := messageNumber(v)
		if !ok || !hasRest {
			return source, true
		}
		b, ok := parseBranches(rest, typ == "plural")
		if !ok {
			return source, true
		}
		shown := n - b.offset
		chosen, found := b.get("=" + jsNumberString(n, 64))
		if !found {
			cat := pluralCategory(ctx.locale, shown)
			if typ == "selectordinal" {
				cat = ordinalCategory(ctx.locale, shown)
			}
			chosen, found = b.get(cat)
		}
		if !found {
			chosen, found = b.get("other")
		}
		if !found {
			return source, true
		}
		hash := ctx.fmt.Number(shown)
		return renderMessage(chosen, ctx, &hash), true
	case "select":
		if !hasRest {
			return source, true
		}
		b, ok := parseBranches(rest, false)
		if !ok {
			return source, true
		}
		chosen, found := b.get(messageString(v))
		if !found {
			chosen, found = b.get("other")
		}
		if !found {
			return source, true
		}
		return renderMessage(chosen, ctx, pound), true
	}
	return source, true
}

// legacyArgEnd is the index just past a `{{name}}` starting at s[i], or -1.
func legacyArgEnd(s string, i int) (name string, end int) {
	if !strings.HasPrefix(s[i:], "{{") {
		return "", -1
	}
	j := skipWord(s, i+2)
	if j == i+2 || !strings.HasPrefix(s[j:], "}}") {
		return "", -1
	}
	return s[i+2 : j], j + 2
}

func renderMessage(s string, ctx *messageCtx, pound *string) string {
	var out strings.Builder
	i := 0
	for i < len(s) {
		ch := s[i]
		if ch == '#' && pound != nil {
			out.WriteString(*pound)
			i++
			continue
		}
		if ch != '{' {
			j := i + 1
			for j < len(s) && s[j] != '{' && !(s[j] == '#' && pound != nil) {
				j++
			}
			out.WriteString(s[i:j])
			i = j
			continue
		}
		if name, end := legacyArgEnd(s, i); end >= 0 {
			if v := ctx.vars[name]; v != nil {
				out.WriteString(messageString(v))
			} else {
				out.WriteString(s[i:end])
			}
			i = end
			continue
		}
		if body, end, ok := readBraced(s, i); ok {
			if rendered, isArg := renderArg(body, s[i:end], ctx, pound); isArg {
				out.WriteString(rendered)
				i = end
				continue
			}
		}
		out.WriteByte('{')
		i++
	}
	return out.String()
}

// formatMessage formats one message: interpolates `{{name}}` / `{name}` and
// expands ICU number/date/time/plural/selectordinal/select arguments for
// locale (a BCP 47 tag or a `<locale>:<env>` profile name).
func formatMessage(message string, vars map[string]any, locale string) string {
	if !strings.Contains(message, "{") {
		return message
	}
	loc := messageLocale(locale)
	if vars == nil {
		vars = map[string]any{}
	}
	return renderMessage(message, &messageCtx{vars: vars, locale: loc, fmt: I18nFormatter{Locale: loc}}, nil)
}
