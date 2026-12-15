package core

import (
	"context"
	"sync"
)

// Global front door: Configure once at process start, then build a cheap
// user-bound Client per request with NewClient(user). This is the primary,
// idiomatic way to use the SDK; it mirrors the TS `configure()` + `new
// Client(user)` shape and the same two-part model across every Shipeasy SDK.
//
//	func main() {
//	    shipeasy.Configure(shipeasy.Options{
//	        APIKey: os.Getenv("SHIPEASY_SERVER_KEY"),
//	        // Optional: map YOUR user type to the Shipeasy attribute map.
//	        Attributes: func(u any) shipeasy.User {
//	            acct := u.(*Account)
//	            return shipeasy.User{"user_id": acct.ID, "plan": acct.Plan}
//	        },
//	    })
//	    // ... later, per request:
//	    on := shipeasy.NewClient(acct).GetFlag("new_checkout")
//	}
//
// When no Attributes transform is configured the identity transform is used:
// the value passed to NewClient is assumed to already BE a User (attribute map),
// so NewClient(shipeasy.User{"user_id": "u1", "plan": "pro"}) works as-is.

var (
	configureOnce   sync.Once
	globalEngine    *Engine
	globalAttrs     func(any) User
	globalEngineMu  sync.RWMutex
	identityAttrsFn = func(u any) User {
		switch v := u.(type) {
		case User:
			return v
		case map[string]any:
			return User(v)
		case nil:
			return User{}
		default:
			// Caller passed something that isn't already an attribute map and
			// didn't configure a transform. We can't bucket it, so degrade to an
			// empty map (evaluations behave as for an unidentified user) and warn.
			pkgLogf(LogLevelWarn, "NewClient called with a non-map user and no Attributes transform configured — pass a shipeasy.User or configure Options.Attributes")
			return User{}
		}
	}
)

// Configure builds the one process-wide Engine from opts and stores it (plus the
// optional Attributes transform) as the package global. It is first-config-wins
// (idempotent): the FIRST call builds and registers the engine and kicks off a
// fire-and-forget one-shot fetch (InitOnce-equivalent) so a later
// NewClient(user).GetFlag(...) resolves against real rules without an explicit
// init call; subsequent Configure calls are no-ops and return the already-built
// engine. Configure also registers the engine as the default backing
// package-level See() (NewEngine does the same).
//
// Long-running servers that want background polling (not just the one-shot
// fetch) can call Init on the returned engine instead, or use Engine() to fetch
// it later. Returns the global engine.
func Configure(opts Options) *Engine {
	configureOnce.Do(func() {
		attrs := opts.Attributes
		if attrs == nil {
			attrs = identityAttrsFn
		}
		eng := NewEngine(opts)

		globalEngineMu.Lock()
		globalEngine = eng
		globalAttrs = attrs
		globalEngineMu.Unlock()

		// Fetch lifecycle owned by Configure (the docs never tell a user to call
		// Init themselves):
		//   - Poll: initial fetch + periodic background refresh (long-running).
		//   - default: one-shot fire-and-forget fetch (serverless-friendly).
		//   - NoInitialFetch: skip even the one-shot (the init=false escape hatch).
		switch {
		case opts.Poll:
			go func() {
				if err := eng.Init(context.Background()); err != nil {
					eng.logf(LogLevelWarn, "Configure background poll initial fetch failed: %v", err)
				}
			}()
		case !opts.NoInitialFetch:
			go func() {
				if err := eng.InitOnce(context.Background()); err != nil {
					eng.logf(LogLevelWarn, "Configure initial fetch failed: %v", err)
				}
			}()
		}
	})
	return resolveGlobalEngine()
}

// ConfiguredEngine returns the process-wide engine built by Configure, or nil if
// Configure has not been called. Useful when you need the engine's full surface
// (Init, Track, OnChange, overrides, see) directly.
func ConfiguredEngine() *Engine { return resolveGlobalEngine() }

func resolveGlobalEngine() *Engine {
	globalEngineMu.RLock()
	defer globalEngineMu.RUnlock()
	return globalEngine
}

func resolveGlobalAttrs() func(any) User {
	globalEngineMu.RLock()
	defer globalEngineMu.RUnlock()
	if globalAttrs == nil {
		return identityAttrsFn
	}
	return globalAttrs
}

// Client is the lightweight, user-bound handle. It carries NO api key, opens NO
// connection, and runs NO poll timer — it delegates every evaluation to the
// single Engine built by Configure, with the bound attribute map. Build one per
// request/user; it is cheap.
//
//	c := shipeasy.NewClient(acct)
//	if c.GetFlag("new_checkout") { ... }
type Client struct {
	// attributes is the resolved Shipeasy attribute map for the bound user,
	// computed once in NewClient via the configured Attributes transform.
	attributes User
	engine     *Engine
	// ctx carries the request-scoped signed DevTools overrides (set by
	// Middleware / WithRequestOverrides). nil => no request scope.
	ctx context.Context
}

// WithContext returns a copy of the Client bound to ctx, so its reads honor the
// signed DevTools overrides Middleware (or WithRequestOverrides) put on that
// context. Precedence: programmatic Override* > signed cookie > normal
// evaluation. The receiver is unchanged; the copy is as cheap as NewClient.
//
//	c := shipeasy.NewClient(user).WithContext(r.Context())
func (c *Client) WithContext(ctx context.Context) *Client {
	cp := *c
	cp.ctx = ctx
	return &cp
}

// NewClientContext is NewClient(user).WithContext(ctx).
func NewClientContext(ctx context.Context, user any) *Client {
	return NewClient(user).WithContext(ctx)
}

// NewClient binds a user to the configured Engine. The configured Attributes
// transform is applied to user ONCE here and the resulting attribute map is
// stored; every method then evaluates against it with no user argument.
//
// NewClient panics if Configure has not been called — that is a programmer error
// (the api key lives in the global config), and failing loudly surfaces it
// immediately rather than silently returning false for every flag. The panic
// message is: "shipeasy: NewClient(user) called before Configure({APIKey: ...})".
func NewClient(user any) *Client {
	eng := resolveGlobalEngine()
	if eng == nil {
		panic("shipeasy: NewClient(user) called before Configure({APIKey: ...})")
	}
	attrs := resolveGlobalAttrs()(user)
	if attrs == nil {
		attrs = User{}
	}
	return &Client{attributes: attrs, engine: eng}
}

// readCtx is the context reads pass to modules: the bound request context, or
// Background when the Client is not bound to one.
func (c *Client) readCtx() context.Context {
	if c.ctx != nil {
		return c.ctx
	}
	return context.Background()
}

// GetFlag evaluates a gate for the bound user (flags module). Never panics into
// the caller: an unexpected panic is recovered, logged, and false is returned.
// Without the flags module it warns once and returns false.
func (c *Client) GetFlag(name string) (result bool) {
	defer recoverRead(c.engine, "Client.GetFlag", &result)
	if f := c.engine.flagsMod("Client.GetFlag"); f != nil {
		return f.FlagDetail(c.readCtx(), name, c.attributes).Value
	}
	return false
}

// GetFlagOr evaluates a gate for the bound user, returning def only when the
// flag cannot be evaluated (engine not ready, the gate is absent, or the flags
// module is not configured). Never panics into the caller.
func (c *Client) GetFlagOr(name string, def bool) (result bool) {
	result = def
	defer recoverRead(c.engine, "Client.GetFlagOr", &result)
	f := c.engine.flagsMod("Client.GetFlagOr")
	if f == nil {
		return def
	}
	d := f.FlagDetail(c.readCtx(), name, c.attributes)
	if d.Reason == ReasonClientNotReady || d.Reason == ReasonFlagNotFound {
		return def
	}
	return d.Value
}

// GetFlagDetail evaluates a gate for the bound user and reports why. Never panics
// into the caller: an unexpected panic is recovered, logged, and the safe
// default (Value:false, Reason:CLIENT_NOT_READY) is returned — the same default
// as when the flags module is not configured.
func (c *Client) GetFlagDetail(name string) (result FlagDetail) {
	result = FlagDetail{Value: false, Reason: ReasonClientNotReady}
	defer recoverRead(c.engine, "Client.GetFlagDetail", &result)
	if f := c.engine.flagsMod("Client.GetFlagDetail"); f != nil {
		return f.FlagDetail(c.readCtx(), name, c.attributes)
	}
	return result
}

// GetConfig returns a dynamic config value (configs are not user-scoped; this is
// exposed on Client for one-stop ergonomics). Never panics into the caller: an
// unexpected panic is recovered, logged, and (nil, false) is returned — as it is
// when the flags module is not configured.
func (c *Client) GetConfig(name string) (value any, ok bool) {
	value, ok = nil, false
	defer recoverRead(c.engine, "Client.GetConfig", &value)
	if f := c.engine.flagsMod("Client.GetConfig"); f != nil {
		return f.Config(c.readCtx(), name)
	}
	return nil, false
}

// GetConfigOr returns a dynamic config value, or def when the key is absent.
// Never panics into the caller: an unexpected panic is recovered, logged, and
// def is returned.
func (c *Client) GetConfigOr(name string, def any) (result any) {
	result = def
	defer recoverRead(c.engine, "Client.GetConfigOr", &result)
	f := c.engine.flagsMod("Client.GetConfigOr")
	if f == nil {
		return def
	}
	if v, ok := f.Config(c.readCtx(), name); ok {
		return v
	}
	return def
}

// Universe returns a reusable handle bound to universe name for the bound user:
// c.Universe("checkout").Assign(). A universe is a mutual-exclusion pool, so the
// unit lands in at most one experiment; Assign() picks it (auto-logging a single
// deduped exposure when enrolled) and returns an Assignment whose Get(field,
// fallback) resolves variant override ?? universe default ?? fallback. This is
// the sole experiment read path (there is no GetExperiment — you ask a universe,
// not an experiment).
func (c *Client) Universe(name string) *BoundUniverseHandle {
	return &BoundUniverseHandle{client: c, name: name}
}

// BoundUniverseHandle is a user-bound universe handle: Assign() takes no user
// argument and forwards the Client's bound attribute map.
type BoundUniverseHandle struct {
	client *Client
	name   string
}

// Assign assigns the bound user within the bound universe (experiments module).
// See Client.Universe. Never panics into the caller: an unexpected panic — or a
// missing experiments module — yields a not-enrolled Assignment.
func (h *BoundUniverseHandle) Assign() (result Assignment) {
	result = DefaultsAssignment(nil)
	defer recoverRead(h.client.engine, "Client.Universe.Assign", &result)
	if x := h.client.engine.experimentsMod("Client.Universe.Assign"); x != nil {
		return x.Assign(h.client.readCtx(), h.name, h.client.attributes)
	}
	return result
}

// GetKillswitch reports whether a kill switch is engaged (flags module). Kill
// switches are not user-scoped. An optional switchKey selects a named per-key
// override switch (the dashboard "switches" feature). Never panics into the
// caller: an unexpected panic is recovered, logged, and false is returned.
func (c *Client) GetKillswitch(name string, switchKey ...string) (result bool) {
	defer recoverRead(c.engine, "Client.GetKillswitch", &result)
	key := ""
	if len(switchKey) > 0 {
		key = switchKey[0]
	}
	if f := c.engine.flagsMod("Client.GetKillswitch"); f != nil {
		return f.Killswitch(c.readCtx(), name, key)
	}
	return false
}

// unitID derives the bucketing/identity unit for the bound user from the
// resolved attribute map: user_id wins, then anonymous_id, else empty. It is the
// id Track stamps on the outbound /collect event.
func (c *Client) unitID() string {
	if v, ok := c.attributes["user_id"]; ok && v != nil {
		if s, ok := v.(string); ok {
			return s
		}
	}
	if v, ok := c.attributes["anonymous_id"]; ok && v != nil {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// Track records a conversion/metric event for the bound user (events module).
// The unit id is derived from the bound attribute map (user_id, else
// anonymous_id). Properties are optional; private attributes are stripped
// before egress. Without the events module it warns once and sends nothing.
func (c *Client) Track(event string, props map[string]any) {
	if ev := c.engine.eventsMod("Client.Track"); ev != nil {
		ev.Track(c.unitID(), event, props)
	}
}
