// Package errors is the Shipeasy errors module: See() — structured error
// reporting that documents an error's product consequence, not just its stack.
//
//	if err := chargeCard(order); err != nil {
//	    seerrors.See(err).CausesThe("checkout").Extras(map[string]any{
//	        "order_id": order.ID,
//	    }).To("use the backup processor")
//	}
//
// Import it under a name that doesn't shadow the standard library:
//
//	import seerrors "github.com/shipeasy-ai/sdk-go/errors"
//
//	core.Configure(core.Options{
//	    APIKey:  os.Getenv("SHIPEASY_SERVER_KEY"),
//	    Modules: []core.Module{seerrors.Module},
//	})
//
// Dispatch model: .To(outcome) is the terminal — it builds the wire event and
// fire-and-forgets the POST to /collect. CausesThe() and Extras() are chainable
// setters that may be called in any order BEFORE .To(). .To() also accepts the
// extras inline as trailing arguments — .To(outcome, extras) — merged like a
// final .Extras() call. If a chain never calls .To(), nothing is sent.
//
// If you don't know the consequence of an error, don't handle it here.
//
// The module fetches nothing; it posts to /collect only when you report.
package errors

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/shipeasy-ai/sdk-go/core"
	"github.com/shipeasy-ai/sdk-go/internal/seewire"
)

// Module is the errors module descriptor for Options.Modules.
var Module core.Module = module{}

type module struct{}

func (module) Name() string { return "errors" }

func (module) Start(rt *core.Runtime) any {
	return &instance{rt: rt, limiter: seewire.NewLimiter()}
}

// instance is the errors module on one engine.
type instance struct {
	rt *core.Runtime
	// limiter bounds see() network chatter (30s dedup + 25/process cap).
	limiter *seewire.Limiter
}

// Violation is a non-exception problem. The Name is a stable fingerprint key —
// put variable data in Extras(), never in the name.
type Violation = seewire.Violation

// NewViolation constructs a Violation value. Pass it to See(), or use the
// SeeViolation chain entrypoints, which build it for you.
func NewViolation(name string) Violation { return Violation{Name: name} }

// ---- Fluent chains ----

// SeeChain accumulates the consequence (subject) + extras for a problem. The
// terminal .To(outcome) builds the event and fire-and-forgets the report. It is
// idempotent: a second .To() is a no-op.
type SeeChain struct {
	client  *instance
	problem any
	subject string
	outcome string
	extras  map[string]any
	corrID  string
	done    bool
}

// CausesThe sets the consequence subject (e.g. "checkout").
func (s *SeeChain) CausesThe(subject string) *SeeChain {
	if s == nil {
		return s
	}
	s.subject = subject
	return s
}

// Extras merges sanitizable key→value context. Repeat calls merge (later wins).
func (s *SeeChain) Extras(extras map[string]any) *SeeChain {
	if s == nil || len(extras) == 0 {
		return s
	}
	if s.extras == nil {
		s.extras = make(map[string]any, len(extras))
	}
	for k, v := range extras {
		s.extras[k] = v
	}
	return s
}

// To is the terminal: it sets the outcome, builds the event, and fire-and-forgets
// the report. Idempotent. Reporting never blocks or panics into caller code.
//
// Any extras maps passed inline are merged like a final .Extras() call (later
// map wins), so .To(outcome, extras) is equivalent to .Extras(extras).To(outcome)
// — there is no ordering trap to remember.
func (s *SeeChain) To(outcome string, extras ...map[string]any) {
	if s == nil || s.done {
		return
	}
	for _, e := range extras {
		s.Extras(e)
	}
	s.done = true
	s.outcome = outcome
	if s.client == nil {
		return // no-op chain (see() before any engine, or errors not configured)
	}
	s.client.dispatch(s)
}

// ControlFlowChain marks an error as expected control flow and reports NOTHING.
// .Because(reason) returns a tail with an optional .Extras() for local debugging.
type ControlFlowChain struct {
	err error
}

// Because marks the error expected (best-effort) and returns a tail. Reports
// nothing. The reason conventionally starts with "because" — not enforced.
func (c *ControlFlowChain) Because(reason string) *ControlFlowTail {
	if c == nil {
		return &ControlFlowTail{}
	}
	markExpected(c.err, reason, nil)
	return &ControlFlowTail{err: c.err, reason: reason}
}

// ControlFlowTail carries the marked error so .Extras() can attach local-only
// debug context. Nothing here is ever transmitted.
type ControlFlowTail struct {
	err    error
	reason string
}

// Extras stores additional local-only debug context on the expected-error mark.
// Never sent over the network.
func (t *ControlFlowTail) Extras(extras map[string]any) *ControlFlowTail {
	if t == nil || t.err == nil {
		return t
	}
	markExpected(t.err, t.reason, extras)
	return t
}

// ---- Expected-error marks (control flow) ----
//
// Go has no way to stamp metadata onto an arbitrary error value (Python uses
// setattr). We keep a package-level map keyed by the error pointer instead. It
// is best-effort and bounded only by process lifetime; control_flow is meant
// for narrow, deliberate uses, so unbounded growth is not a practical concern.

type expectedMark struct {
	Because string
	Extras  map[string]any
}

var expectedMarks sync.Map // map[error]expectedMark

func markExpected(err error, because string, extras map[string]any) {
	if err == nil {
		return
	}
	mark := expectedMark{Because: because}
	if clean := seewire.SanitizeExtras(extras); clean != nil {
		mark.Extras = clean
	}
	expectedMarks.Store(err, mark)
}

// IsExpected reports whether err was marked as expected control flow via
// ControlFlowException(err).Because(...). Useful for tests and local assertions.
func IsExpected(err error) bool {
	if err == nil {
		return false
	}
	_, ok := expectedMarks.Load(err)
	return ok
}

// ---- Per-engine reporter ----

// Reporter is the see() family bound to one engine. For callers that manage an
// engine explicitly; application code uses the package-level See.
type Reporter struct {
	e    *core.Engine
	inst *instance
}

// For returns the see() family bound to engine e. When e is nil, or was not
// configured with this module, it warns once and every chain it builds is a
// no-op.
func For(e *core.Engine) *Reporter {
	if e == nil {
		return &Reporter{}
	}
	inst, _ := core.RuntimeOf(e).Instance("errors").(*instance)
	return &Reporter{e: e, inst: inst}
}

func (r *Reporter) chain(api string, problem any, ctx context.Context) *SeeChain {
	if r == nil || r.inst == nil {
		if r != nil && r.e != nil {
			// e was built without this module: one warning per API.
			core.RuntimeOf(r.e).WarnMissing("errors", api)
		}
		return &SeeChain{problem: problem}
	}
	s := &SeeChain{client: r.inst, problem: problem}
	if ctx != nil {
		s.corrID = core.CorrelationID(ctx)
	}
	return s
}

// See reports a handled error (or a thrown non-error problem). Fire-and-forget;
// never blocks or panics into the request path. Terminate with .To(outcome).
func (r *Reporter) See(problem any) *SeeChain { return r.chain("See", problem, nil) }

// SeeViolation reports a non-exception problem. The name is a stable fingerprint
// key — put variable data in .Extras(), never the name.
func (r *Reporter) SeeViolation(name string) *SeeChain {
	return r.chain("SeeViolation", Violation{Name: name}, nil)
}

// SeeContext is See bound to a request context: the report carries the
// browser's correlation token that Middleware parked on ctx (if any).
func (r *Reporter) SeeContext(ctx context.Context, problem any) *SeeChain {
	return r.chain("SeeContext", problem, ctx)
}

// SeeViolationContext is SeeViolation bound to a request context.
func (r *Reporter) SeeViolationContext(ctx context.Context, name string) *SeeChain {
	return r.chain("SeeViolationContext", Violation{Name: name}, ctx)
}

// ControlFlowException marks an error as expected control flow — reports nothing.
func (r *Reporter) ControlFlowException(err error) *ControlFlowChain {
	return &ControlFlowChain{err: err}
}

// dispatch builds the wire event and fire-and-forgets the POST to /collect.
// No-op in local mode. Spam-guarded. Never panics into caller code.
func (x *instance) dispatch(s *SeeChain) {
	if x.rt.LocalMode() {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			x.rt.Logf(core.LogLevelError, "see() send failed: %v", r)
		}
	}()
	subject := s.subject
	if subject == "" {
		subject = seewire.DefaultSubject
	}
	outcome := s.outcome
	if outcome == "" {
		outcome = seewire.DefaultOutcome
	}
	ev := seewire.Build(s.problem, subject, outcome, x.rt.StripPrivate(s.extras), x.rt.Env())
	ev.CorrelationID = seewire.CleanCorrelationID(s.corrID)
	if x.limiter != nil && !x.limiter.ShouldSend(ev) {
		return
	}
	body, err := json.Marshal(map[string]any{"events": []seewire.Event{ev}})
	if err != nil {
		x.rt.Logf(core.LogLevelWarn, "see() marshal failed: %v", err)
		return
	}
	x.rt.PostCollect(body, "see()")
}

// ---- Package-level API (the default engine) ----

// defaultReporter resolves the engine backing the package-level see() family
// (the last one NewEngine / Configure built). Before any engine exists it logs
// a warning and returns nil — callers then hand back a no-op chain.
func defaultReporter(api string) *Reporter {
	e := core.DefaultEngine()
	if e == nil {
		core.Logf(core.LogLevelWarn, "see() called before an engine was created — error dropped")
		return nil
	}
	inst, _ := core.RuntimeOf(e).Instance("errors").(*instance)
	if inst == nil {
		core.RuntimeOf(e).WarnMissing("errors", api)
	}
	return &Reporter{e: e, inst: inst}
}

// See reports a handled error via the default engine (the last one
// constructed). Before any engine exists — or when the errors module is not
// configured — it logs one warning and returns a no-op chain. It never panics.
func See(problem any) *SeeChain {
	if r := defaultReporter("See"); r != nil && r.inst != nil {
		return r.See(problem)
	}
	return &SeeChain{problem: problem}
}

// SeeViolation reports a non-exception problem via the default engine.
func SeeViolation(name string) *SeeChain {
	if r := defaultReporter("SeeViolation"); r != nil && r.inst != nil {
		return r.SeeViolation(name)
	}
	return &SeeChain{problem: Violation{Name: name}}
}

// SeeContext is See for code that has the request's context.Context. Middleware
// parks the browser SDK's X-SE-Correlation token on the request context; a
// report made with that context carries it as `correlation_id`, which is how
// Shipeasy links the browser's error to this server exception. With a context
// that carries no token it behaves exactly like See.
//
//	seerrors.SeeContext(r.Context(), err).CausesThe("checkout").To("use cached prices")
func SeeContext(ctx context.Context, problem any) *SeeChain {
	if r := defaultReporter("SeeContext"); r != nil && r.inst != nil {
		return r.SeeContext(ctx, problem)
	}
	return &SeeChain{problem: problem}
}

// SeeViolationContext is SeeViolation for code that has the request's context;
// see SeeContext.
func SeeViolationContext(ctx context.Context, name string) *SeeChain {
	if r := defaultReporter("SeeViolationContext"); r != nil && r.inst != nil {
		return r.SeeViolationContext(ctx, name)
	}
	return &SeeChain{problem: Violation{Name: name}}
}

// ControlFlowException marks an error as expected control flow (reports nothing).
// Works without an engine — it only marks the error value.
func ControlFlowException(err error) *ControlFlowChain {
	return &ControlFlowChain{err: err}
}
