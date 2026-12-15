package core

import (
	"context"
	"sync"
)

// Request-scoped DevTools overrides.
//
// When a signed-in DevTools overlay overrides a gate, config or experiment, it
// mirrors the override into the signed `se_ov` cookie, which the browser sends
// on every same-origin request. Middleware (or WithRequestOverrides, for apps
// that don't use it) parks the request's raw Cookie / X-Shipeasy-Overrides
// values on the request context; a Client bound to that context with
// WithContext hands them to the flags and experiments modules, which verify
// the cookie against the project's override key ONCE per request and apply it.
//
// Fail closed: overrides apply only when Shipeasy served the project's override
// key (overrideKey / overrideKeyId in the flags payload), the signature is
// valid and the cookie is unexpired. Precedence on a read is programmatic
// Override* > signed cookie > normal evaluation. Outside a request scope, or
// with no key, behaviour is unchanged.

// OverridesHeader is the request header carrying the override cookies (cookie-
// header syntax) for APIs that don't receive the frontend's cookies — a
// different subdomain or token auth. The Cookie header wins per cookie name.
const OverridesHeader = "X-Shipeasy-Overrides"

// OverrideCookieName is the signed DevTools override cookie.
const OverrideCookieName = "se_ov"

// DevOverrideCookieName is the UNSIGNED dev-only override cookie the browser
// SDK writes for ?se_gate_x=true outside production. Honored only with
// Options.DevOverrides in a non-production process.
const DevOverrideCookieName = "se_ov_dev"

type requestScopeKey struct{}

type memoKey struct {
	e   *Engine
	key string
}

// requestScope is one request's raw override headers plus the per-engine
// values derived from them (computed lazily, at most once).
type requestScope struct {
	cookie string
	header string
	mu     sync.Mutex
	memo   map[memoKey]any
}

// WithRequestOverrides returns a context carrying the request's DevTools
// override cookies from cookieHeader (a full Cookie header or the bare se_ov
// value), for apps that don't use Middleware. The flags and experiments modules
// verify them once, on the first read. An absent, invalid, expired or
// unverifiable cookie means no overrides (and any inherited from ctx are
// cleared). Pass the result to Client.WithContext:
//
//	ctx := shipeasy.WithRequestOverrides(r.Context(), r.Header.Get("Cookie"))
//	c := shipeasy.NewClient(user).WithContext(ctx)
//
// For APIs on a different subdomain than the frontend (or token-auth APIs), pass
// the X-Shipeasy-Overrides header value as the optional third argument; the
// Cookie header wins per cookie name and the header fills in when absent:
//
//	ctx := shipeasy.WithRequestOverrides(r.Context(), r.Header.Get("Cookie"),
//	    r.Header.Get(shipeasy.OverridesHeader))
func WithRequestOverrides(ctx context.Context, cookieHeader string, overridesHeader ...string) context.Context {
	hdr := ""
	if len(overridesHeader) > 0 {
		hdr = overridesHeader[0]
	}
	return context.WithValue(ctx, requestScopeKey{}, &requestScope{cookie: cookieHeader, header: hdr})
}

func requestMemo(ctx context.Context, e *Engine, key string, compute func(cookieHeader, overridesHeader string) any) any {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(requestScopeKey{}).(*requestScope)
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := memoKey{e: e, key: key}
	if v, ok := s.memo[k]; ok {
		return v
	}
	v := compute(s.cookie, s.header)
	if s.memo == nil {
		s.memo = map[memoKey]any{}
	}
	s.memo[k] = v
	return v
}

// ---- Package-level default engine (backs the see() family) ----

var (
	defaultEngine   *Engine
	defaultEngineMu sync.RWMutex
)

// SetDefaultEngine registers the engine backing the package-level See(),
// SeeViolation(), and ControlFlowException() functions. NewEngine and Configure
// call this automatically (last constructed wins).
func SetDefaultEngine(e *Engine) {
	defaultEngineMu.Lock()
	defaultEngine = e
	defaultEngineMu.Unlock()
}

// DefaultEngine returns the engine backing the package-level see() family (the
// last one NewEngine / Configure built), or nil.
func DefaultEngine() *Engine {
	defaultEngineMu.RLock()
	defer defaultEngineMu.RUnlock()
	return defaultEngine
}
