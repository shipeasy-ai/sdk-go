// Package i18n is the Shipeasy i18n module: server-side T() with plurals and
// the ICU message subset, locale-aware formatting, and the SSR head tags that
// hand the same strings to the browser loader.
//
//	core.Configure(core.Options{
//	    APIKey:    os.Getenv("SHIPEASY_SERVER_KEY"),
//	    ClientKey: os.Getenv("SHIPEASY_CLIENT_KEY"), // public key the strings fetch uses
//	    Profile:   "en:prod",
//	    Modules:   []core.Module{i18n.Module},
//	})
//	i18n.T("cart.count", map[string]any{"count": 3})
//
// The module fetches the profile's strings from the CDN on the first render
// (cached per profile); it never fetches /sdk/flags or /sdk/experiments.
package i18n

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/shipeasy-ai/sdk-go/core"
)

// Module is the i18n module descriptor for Options.Modules.
var Module core.Module = module{}

type module struct{}

func (module) Name() string { return "i18n" }

func (module) Start(rt *core.Runtime) any { return &instance{rt: rt} }

// TagOptions tunes a call: the profile, the client key and the CDN base. Every
// field is optional and falls back to what Configure was given.
type TagOptions = core.TagOptions

// instance is the i18n module on one engine: the strings cache.
type instance struct {
	rt *core.Runtime

	// i18nCache holds fetched strings blobs per (client key, CDN, profile) for
	// the TTL (0 ⇒ DefaultI18nCacheTTL, negative ⇒ no caching). Guarded by i18nMu.
	i18nMu    sync.Mutex
	i18nCache map[string]*i18nEntry
}

// Server-side i18n: fetch a profile's published strings, translate with T, and
// render the head tags that hand the same strings to the browser loader. Parity
// with sdk-ruby's i18n view helpers and sdk-ts's i18n facade
// (shipeasy #743 / #744 / #740).
//
// Publishing is PROFILE-WIDE: the whole profile is snapshotted into one blob
// served from GET {cdn}/sdk/i18n/strings?profile=<profile>, authenticated with
// the PUBLIC client key. There is no sub-profile unit to select.

// DefaultI18nCacheTTL is how long a fetched strings blob is reused before the
// next read refetches it (Options.I18nCacheTTL overrides).
const DefaultI18nCacheTTL = core.DefaultI18nCacheTTL

// i18nFetchTimeout bounds one strings fetch. T runs inside a page render, so a
// slow CDN must cost the request a bounded wait, not the HTTP client's full
// timeout (which a caller-supplied client may not even set).
const i18nFetchTimeout = 5 * time.Second

// i18nFailureTTL caps how long a FAILED fetch is remembered. Without it every
// render would block on a fresh fetch while the CDN is down (and log a line per
// request); with it a recovered CDN is picked up within seconds.
const i18nFailureTTL = 10 * time.Second

// I18nStrings is a profile's published strings blob.
type I18nStrings struct {
	// Locale is the BCP 47 locale the blob is for ("ru"). May be empty.
	Locale string
	// Strings maps a key to its translated value.
	Strings map[string]string
}

type i18nEntry struct {
	blob *I18nStrings
	// inline is the blob re-encoded for the inline-data <script> (HTML-safe).
	inline  string
	expires time.Time
	// ready is closed once the in-flight fetch for this entry finishes, so
	// concurrent renders on a cold cache share ONE request.
	ready chan struct{}
}

func (c *instance) i18nTTL() time.Duration {
	if ttl := c.rt.Options().I18nCacheTTL; ttl != 0 {
		return ttl
	}
	return DefaultI18nCacheTTL
}

// i18nFetch returns the strings blob for the resolved profile (cached per
// (client key, profile) for the TTL), or nil when it cannot be fetched. Never
// panics or returns an error: a failure is logged at warn and read as "no
// translations", so T falls back to the key.
func (c *instance) i18nFetch(o TagOptions) (*I18nStrings, string) {
	if c.rt.LocalMode() {
		// Network off (test/offline engines, or the non-production default):
		// no fetch — T returns keys verbatim, the render-keys-only behaviour
		// tests want.
		return nil, ""
	}
	key := c.rt.ClientKey(o.ClientKey)
	if key == "" {
		c.rt.WarnMissingTagSetting("T", "ClientKey", key)
		return nil, ""
	}
	profile := c.rt.Profile(o.I18nProfile)
	base := c.rt.CDNBase(o.BaseURL)
	cacheKey := key + "\x00" + base + "\x00" + profile

	for {
		c.i18nMu.Lock()
		if c.i18nCache == nil {
			c.i18nCache = map[string]*i18nEntry{}
		}
		e := c.i18nCache[cacheKey]
		if e != nil && e.ready != nil {
			ch := e.ready
			c.i18nMu.Unlock()
			<-ch // another goroutine is fetching this profile; share its result
			continue
		}
		if e != nil && time.Now().Before(e.expires) {
			c.i18nMu.Unlock()
			return e.blob, e.inline
		}
		mine := &i18nEntry{ready: make(chan struct{})}
		c.i18nCache[cacheKey] = mine
		c.i18nMu.Unlock()

		blob, inline, err := c.fetchI18nStrings(base, key, profile)
		ttl := c.i18nTTL()
		if err != nil {
			c.rt.Logf(core.LogLevelWarn, "i18n: failed to fetch strings for profile %q: %v", profile, err)
			if ttl > i18nFailureTTL {
				ttl = i18nFailureTTL
			}
		}
		c.i18nMu.Lock()
		mine.blob, mine.inline = blob, inline
		mine.expires = time.Now().Add(ttl)
		close(mine.ready)
		mine.ready = nil
		if ttl <= 0 {
			delete(c.i18nCache, cacheKey) // caching disabled
		}
		c.i18nMu.Unlock()
		return blob, inline
	}
}

func (c *instance) fetchI18nStrings(base, key, profile string) (blob *I18nStrings, inline string, err error) {
	defer func() {
		if r := recover(); r != nil {
			blob, inline, err = nil, "", fmt.Errorf("panic: %v", r)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), i18nFetchTimeout)
	defer cancel()
	u := base + "/sdk/i18n/strings?profile=" + url.QueryEscape(profile)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("X-SDK-Key", key)
	req.Header.Set("Accept", "application/json")
	hc := c.rt.HTTPClient()
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, "", err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, "", fmt.Errorf("HTTP %d fetching %s", res.StatusCode, u)
	}
	return parseI18nBlob(body)
}

// parseI18nBlob decodes `{ "locale": ..., "strings": {...} }` and re-encodes it
// for the inline <script>. Non-string values in "strings" are dropped from the
// typed view but kept in the inline copy, which the browser loader reads as-is.
func parseI18nBlob(body []byte) (*I18nStrings, string, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, "", err
	}
	if raw == nil {
		return nil, "", fmt.Errorf("strings blob is not an object")
	}
	blob := &I18nStrings{Strings: map[string]string{}}
	if l, ok := raw["locale"].(string); ok {
		blob.Locale = l
	}
	if m, ok := raw["strings"].(map[string]any); ok {
		for k, v := range m {
			if s, ok := v.(string); ok {
				blob.Strings[k] = s
			}
		}
	}
	inline, err := json.Marshal(raw)
	if err != nil {
		return nil, "", err
	}
	return blob, escapeInlineJSON(string(inline)), nil
}

// escapeInlineJSON makes JSON safe inside a <script> element: a value holding
// `</script>` or `<!--` must not end the element. encoding/json already writes
// <, > and & as < / > / & and U+2028/2029 as escapes; this
// re-asserts it so the guarantee never depends on an encoder setting.
func escapeInlineJSON(s string) string {
	return strings.NewReplacer(
		"<", `<`, ">", `>`, "&", `&`,
		" ", ` `, " ", ` `,
	).Replace(s)
}

// localeTagRe: a profile name whose head isn't a BCP 47-shaped tag (a custom
// `marketing` profile) names no locale. Same rule as sdk-ts localeFromProfile
// and the CDN loader.
var localeTagRe = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)

// localeFromProfile is the language a profile serves: "ru" for "ru:prod",
// "pt-BR" for "pt-BR:staging", "" for "marketing".
func localeFromProfile(profile string) string {
	head := profile
	if i := strings.IndexByte(head, ':'); i >= 0 {
		head = head[:i]
	}
	if localeTagRe.MatchString(head) {
		return head
	}
	return ""
}

// ---------------------------------------------------------- per-engine API

// Translator is the i18n API bound to one engine. For callers that manage an
// engine explicitly; application code uses the package-level T and friends.
type Translator struct {
	e    *core.Engine
	inst *instance
}

// For returns the i18n API bound to engine e. When e was not configured with
// this module, every call warns once and returns its not-ready default.
func For(e *core.Engine) *Translator {
	t := &Translator{e: e}
	if e != nil {
		t.inst, _ = core.RuntimeOf(e).Instance("i18n").(*instance)
	}
	return t
}

// ready reports whether the module is configured, warning once per API when not.
func (t *Translator) ready(api string) bool {
	if t.inst != nil {
		return true
	}
	if t.e != nil {
		core.RuntimeOf(t.e).WarnMissing("i18n", api)
	}
	return false
}

func firstTagOptions(opts []TagOptions) TagOptions {
	if len(opts) == 0 {
		return TagOptions{}
	}
	return opts[0]
}

// profileFor resolves the profile without the module (for the defaults).
func (t *Translator) profileFor(o TagOptions) string {
	if t.e != nil {
		return core.RuntimeOf(t.e).Profile(o.I18nProfile)
	}
	if o.I18nProfile != "" {
		return o.I18nProfile
	}
	return "en:prod"
}

// I18nStringsFor returns the published strings blob for the profile (from
// TagOptions.I18nProfile, else Options.Profile, else "en:prod"), cached per
// profile for Options.I18nCacheTTL. ok is false when the blob could not be
// fetched (or the network is off, or the module is not configured) — never an
// error, never a panic.
func (t *Translator) I18nStringsFor(opts ...TagOptions) (blob I18nStrings, ok bool) {
	if !t.ready("I18nStringsFor") {
		return I18nStrings{}, false
	}
	defer core.RecoverRead(t.inst.rt, "I18nStringsFor", &ok)
	b, _ := t.inst.i18nFetch(firstTagOptions(opts))
	if b == nil {
		return I18nStrings{}, false
	}
	return *b, true
}

// I18nLocale is the BCP 47 locale of the profile: the fetched blob's locale,
// else the profile's language ("ru" for "ru:prod"), else "en".
func (t *Translator) I18nLocale(opts ...TagOptions) (locale string) {
	o := firstTagOptions(opts)
	if !t.ready("I18nLocale") {
		return t.localeOf(nil, o)
	}
	locale = "en"
	defer core.RecoverRead(t.inst.rt, "I18nLocale", &locale)
	blob, _ := t.inst.i18nFetch(o)
	return t.localeOf(blob, o)
}

func (t *Translator) localeOf(blob *I18nStrings, o TagOptions) string {
	if blob != nil && blob.Locale != "" {
		return blob.Locale
	}
	if l := localeFromProfile(t.profileFor(o)); l != "" {
		return l
	}
	return "en"
}

// T translates key for the profile. The value is an ICU message rendered with
// vars — `{{name}}` / `{name}`, `{n, number}`, `{d, date}` / `{d, time}`,
// `plural` / `selectordinal` / `select` blocks — the same subset and output as
// every Shipeasy renderer (see formatMessage). A numeric "count" also picks
// the plural form — key.<category> (CLDR rule for the locale), then
// key.other, then key. A missing key — or a profile whose strings cannot be
// fetched — returns the key itself, rendered with the same vars. Use TFallback
// for a human-readable default instead. With the network off — test and
// offline engines, or a non-production process by default — no strings are
// fetched and T returns the key VERBATIM: stable data for tests and snapshots.
func (t *Translator) T(key string, vars map[string]any, opts ...TagOptions) (out string) {
	o := firstTagOptions(opts)
	if !t.ready("T") {
		return formatMessage(key, vars, t.localeOf(nil, o))
	}
	out = key
	defer core.RecoverRead(t.inst.rt, "T", &out)
	return t.translate(key, nil, vars, o)
}

// TFallback is T with a default: when the key is missing, or the profile's
// strings cannot be fetched, fallback is returned — rendered with the same
// ICU message rules as a published value (the sdk-ts
// `i18n.t(key, fallback, vars)` / sdk-ruby `I18n.t(key, fallback, vars)`
// contract). An empty fallback is honoured as "". With the network off it
// still returns the key verbatim, like T.
func (t *Translator) TFallback(key, fallback string, vars map[string]any, opts ...TagOptions) (out string) {
	o := firstTagOptions(opts)
	if !t.ready("TFallback") {
		return formatMessage(fallback, vars, t.localeOf(nil, o))
	}
	out = key
	defer core.RecoverRead(t.inst.rt, "TFallback", &out)
	return t.translate(key, &fallback, vars, o)
}

// translate is shared by T and TFallback; fallback nil ⇒ the key stands in.
func (t *Translator) translate(key string, fallback *string, vars map[string]any, o TagOptions) string {
	if t.inst.rt.LocalMode() {
		// Render-keys-only: no fetch, no interpolation, so assertions never
		// depend on published copy.
		return key
	}
	blob, _ := t.inst.i18nFetch(o)
	locale := t.localeOf(blob, o)
	value := key
	found := false
	if blob != nil {
		for _, k := range pluralCandidateKeys(key, vars, locale) {
			if v, ok := blob.Strings[k]; ok {
				value, found = v, true
				break
			}
		}
	}
	if !found && fallback != nil {
		value = *fallback
	}
	return formatMessage(value, vars, locale)
}

// I18nScriptTag returns the i18n loader <script> tag. The loader fetches and
// installs translations for the profile using the PUBLIC client key (safe to
// embed in HTML). Pair it with BootstrapScriptTag in your document head.
//
// Every argument is OPTIONAL: with no options the tag carries the ClientKey,
// Profile and CDNBaseURL passed to Configure; TagOptions.I18nProfile picks the
// profile for this one tag. Prefer I18nHeadTags, which also inlines the strings
// for the SAME profile. "" when the module is not configured.
func (t *Translator) I18nScriptTag(opts ...TagOptions) string {
	if !t.ready("I18nScriptTag") {
		return ""
	}
	rt := t.inst.rt
	o := firstTagOptions(opts)
	base := rt.CDNBase(o.BaseURL)
	key := rt.ClientKey(o.ClientKey)
	rt.WarnMissingTagSetting("I18nScriptTag", "ClientKey", key)
	attrs := attr("data-key", key) + ` ` + attr("data-profile", rt.Profile(o.I18nProfile))
	if o.HideUntilReady {
		attrs += ` ` + attr("data-hide-until-ready", "true")
	}
	return `<script src="` + html.EscapeString(base+"/sdk/i18n/loader.js") + `" ` + attrs + `></script>`
}

func attr(name, val string) string {
	return name + `="` + html.EscapeString(val) + `"`
}

// I18nInlineData returns `<script id="i18n-data" type="application/json">` with
// the profile's strings blob, so the browser loader installs translations on
// first paint without a round trip. Empty when the blob cannot be fetched.
func (t *Translator) I18nInlineData(opts ...TagOptions) (out string) {
	if !t.ready("I18nInlineData") {
		return ""
	}
	defer core.RecoverRead(t.inst.rt, "I18nInlineData", &out)
	_, inline := t.inst.i18nFetch(firstTagOptions(opts))
	if inline == "" {
		return ""
	}
	return `<script id="i18n-data" type="application/json">` + inline + `</script>`
}

// I18nHeadTags is I18nInlineData + I18nScriptTag for the SAME profile. Both
// halves must name one profile: the loader re-fetches whatever its
// data-profile names, so a loader left on the configured profile would replace
// the inlined per-user language with the default one (shipeasy #740).
func (t *Translator) I18nHeadTags(opts ...TagOptions) (out string) {
	if !t.ready("I18nHeadTags") {
		return ""
	}
	defer core.RecoverRead(t.inst.rt, "I18nHeadTags", &out)
	o := firstTagOptions(opts)
	o.I18nProfile = t.inst.rt.Profile(o.I18nProfile)
	tag := t.I18nScriptTag(o)
	if inline := t.I18nInlineData(o); inline != "" {
		return inline + "\n" + tag
	}
	return tag
}

// I18nFormat returns a formatter bound to the profile's locale (I18nLocale).
func (t *Translator) I18nFormat(opts ...TagOptions) I18nFormatter {
	return I18nFormatter{Locale: t.I18nLocale(opts...)}
}

// ---------------------------------------------------------- package facade

// T translates key with the configured engine — call Configure first. vars may
// be nil; pass a TagOptions to pick the profile for this call (e.g. the
// request user's language):
//
//	i18n.T("cart.count", map[string]any{"count": 3}, i18n.TagOptions{I18nProfile: "ru:prod"})
func T(key string, vars map[string]any, opts ...TagOptions) string {
	return For(core.RequireConfigured("T")).T(key, vars, opts...)
}

// TFallback is T with a default rendered when the key is missing or the
// profile cannot be fetched, from the configured engine:
//
//	i18n.TFallback("email.welcome.subject", "Welcome, {{name}}", map[string]any{"name": name})
func TFallback(key, fallback string, vars map[string]any, opts ...TagOptions) string {
	return For(core.RequireConfigured("TFallback")).TFallback(key, fallback, vars, opts...)
}

// I18nLocale is the BCP 47 locale of the profile (blob locale, else the
// profile's language, else "en"), from the configured engine.
func I18nLocale(opts ...TagOptions) string {
	return For(core.RequireConfigured("I18nLocale")).I18nLocale(opts...)
}

// I18nFormat returns date/time/number/currency/list/relative formatters bound
// to the profile's locale, from the configured engine.
func I18nFormat(opts ...TagOptions) I18nFormatter {
	return For(core.RequireConfigured("I18nFormat")).I18nFormat(opts...)
}

// I18nInlineData returns the inline strings <script id="i18n-data"> for the
// profile, from the configured engine ("" when it cannot be fetched).
func I18nInlineData(opts ...TagOptions) string {
	return For(core.RequireConfigured("I18nInlineData")).I18nInlineData(opts...)
}

// I18nHeadTags returns the inline strings + loader tags for ONE profile, from
// the configured engine. Emit it in the document <head>.
func I18nHeadTags(opts ...TagOptions) string {
	return For(core.RequireConfigured("I18nHeadTags")).I18nHeadTags(opts...)
}

// I18nScriptTag returns the i18n loader <script> tag (public client key) for
// SSR, from the configured engine. Every argument is optional: with no options
// the tag carries the ClientKey, Profile and CDNBaseURL passed to Configure.
func I18nScriptTag(opts ...TagOptions) string {
	return For(core.RequireConfigured("I18nScriptTag")).I18nScriptTag(opts...)
}

// I18nStringsFor returns the profile's published strings blob from the
// configured engine; ok is false when it could not be fetched.
func I18nStringsFor(opts ...TagOptions) (I18nStrings, bool) {
	return For(core.RequireConfigured("I18nStringsFor")).I18nStringsFor(opts...)
}
