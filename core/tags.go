package core

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
)

// defaultCDNBase is the CDN origin that serves the static loader scripts
// (/sdk/runtime.js, /sdk/i18n/loader.js). Distinct from defaultBaseURL, which
// is the edge API the client fetches flag/experiment blobs from.
const defaultCDNBase = "https://cdn.shipeasy.ai"

// Evaluate builds the bootstrap payload for a user by evaluating every loaded
// gate, config (flags module) and experiment (experiments module). Local
// overrides (OverrideFlag/Config/Experiment) win, matching the per-key getters.
// No telemetry is emitted (a batch evaluate is not a per-flag exposure).
func (c *Engine) Evaluate(user User) (b Bootstrap) {
	b = Bootstrap{
		Flags:        map[string]bool{},
		Configs:      map[string]any{},
		Experiments:  map[string]BootstrapExp{},
		Killswitches: map[string]any{},
		Universes:    map[string]BootstrapUniverse{},
	}
	defer recoverRead(c, "Evaluate", &b)
	// Each configured module fills its own part: flags → Flags/Configs,
	// experiments → Experiments/Universes. A module not configured leaves its
	// maps empty.
	for _, name := range c.moduleOrder {
		if bs, ok := c.modules[name].(bootstrapper); ok {
			bs.Bootstrap(user, &b)
		}
	}
	return b
}

// BootstrapScriptTag returns the cross-platform SSR bootstrap <script> tag for a
// request: /sdk/runtime.js reads its data-* attributes, installs
// window.shipeasy, republishes window.__SE_BOOTSTRAP for the npm client SDK and
// writes the anon cookie. No SDK key is embedded — the server key must never
// reach the browser.
//
// This used to point at /sdk/bootstrap.js, which did nothing the runtime does
// not; both marker attributes are emitted so the npm client SDK still finds the
// tag by data-se-bootstrap while the runtime finds itself by data-se-boot.
// Every argument is OPTIONAL: a nil user renders an anonymous request, and each
// unset TagOptions field falls back to what Configure was given.
func (c *Engine) BootstrapScriptTag(user User, opts ...TagOptions) string {
	o := firstTagOptions(opts)
	b := c.Evaluate(user)
	base := c.cdnBaseFor(o.BaseURL)
	profile := c.profileFor(o.I18nProfile)
	attrs := []string{
		"data-se-bootstrap",
		"data-se-boot",
		attr("data-flags", jsonStr(b.Flags)),
		attr("data-configs", jsonStr(b.Configs)),
		attr("data-experiments", jsonStr(b.Experiments)),
		attr("data-killswitches", jsonStr(b.Killswitches)),
		attr("data-i18n-profile", profile),
		attr("data-api-url", base),
	}
	if o.AnonID != "" {
		attrs = append(attrs, attr("data-anon-id", o.AnonID))
	}
	// Carry the server-identified user so the browser SDK adopts the same
	// identity on first paint (no anon→identified flip). anonymous_id is
	// dropped — it already rides data-anon-id.
	if du, ok := identityAttrs(user); ok {
		attrs = append(attrs, attr("data-user", du))
	}
	return `<script src="` + html.EscapeString(base+"/sdk/runtime.js") + `" ` +
		strings.Join(attrs, " ") + `></script>`
}

// DevtoolsScriptTag returns the devtools overlay <script> tag. se-devtools.js is
// a hosted, self-executing bundle — nothing to install — that reads the project
// and the PUBLIC client key off the tag. The overlay opens with Shift+Alt+S or
// on any page loaded with ?se=1.
//
// Every argument is OPTIONAL: with no options the tag carries the ProjectID,
// ClientKey and CDNBaseURL passed to Configure. The tag is deferred unless
// TagOptions.NoDefer is set — a developer tool never belongs on the critical
// rendering path.
func (c *Engine) DevtoolsScriptTag(opts ...TagOptions) string {
	o := firstTagOptions(opts)
	base := c.cdnBaseFor(o.BaseURL)
	pid := o.ProjectID
	if pid == "" {
		pid = c.projectID
	}
	key := c.clientKeyFor(o.ClientKey)
	c.warnMissingTagSetting("DevtoolsScriptTag", "ProjectID", pid)
	c.warnMissingTagSetting("DevtoolsScriptTag", "ClientKey", key)
	attrs := attr("data-project-id", pid) + ` ` + attr("data-client-api-key", key)
	if !o.NoDefer {
		attrs += ` defer`
	}
	return `<script src="` + html.EscapeString(base+"/se-devtools.js") + `" ` +
		attrs + `></script>`
}

// cdnBaseFor resolves the CDN origin for a tag: the per-call override, else the
// configured CDNBaseURL, else the platform default.
func (c *Engine) cdnBaseFor(override string) string {
	if override == "" {
		override = c.cdnBaseURL
	}
	return cdnBase(override)
}

// profileFor resolves the i18n profile a tag carries: the per-call override,
// else the configured Profile, else the platform default.
func (c *Engine) profileFor(override string) string {
	if override != "" {
		return override
	}
	if c.profile != "" {
		return c.profile
	}
	return "en:prod"
}

// clientKeyFor resolves the PUBLIC client key a tag carries.
func (c *Engine) clientKeyFor(override string) string {
	if override != "" {
		return override
	}
	return c.clientKey
}

// warnMissingTagSetting logs once per (helper, setting) when a tag is built
// without a key/id. It is not an error — the tag renders, and the browser bundle
// reports what it needs — but it is never what the caller wanted, and a helper
// that runs on every render must not log a line per request.
func (c *Engine) warnMissingTagSetting(fnName, setting, value string) {
	if value != "" {
		return
	}
	c.warnOnce("tag:"+fnName+"."+setting, fmt.Sprintf("%s: no %s — pass it in TagOptions, or set Options.%s in Configure; the tag will render without it", fnName, setting, setting))
}

func cdnBase(override string) string {
	base := override
	if base == "" {
		base = defaultCDNBase
	}
	return strings.TrimRight(base, "/")
}

func attr(name, val string) string {
	return name + `="` + html.EscapeString(val) + `"`
}

// identityAttrs returns the JSON object of the user's identity traits for the
// data-user attribute, dropping anonymous_id (it rides data-anon-id) and any
// nil values. The bool is false when nothing is left after filtering (an
// anonymous or empty user) so no PII rides the tag. Go's json.Marshal sorts
// map keys, so the output is deterministic.
func identityAttrs(user User) (string, bool) {
	if len(user) == 0 {
		return "", false
	}
	traits := make(map[string]any, len(user))
	for k, v := range user {
		if k == "anonymous_id" || v == nil {
			continue
		}
		traits[k] = v
	}
	if len(traits) == 0 {
		return "", false
	}
	b, err := json.Marshal(traits)
	if err != nil {
		return "", false
	}
	return string(b), true
}

func jsonStr(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
