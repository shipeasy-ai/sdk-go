// Package experiments is the Shipeasy experiments module: universes,
// Universe(name).Assign(), auto-logged exposures and sticky bucketing.
//
// List Module in the one configure call; assignment goes through the core
// Client:
//
//	core.Configure(core.Options{
//	    APIKey:  os.Getenv("SHIPEASY_SERVER_KEY"),
//	    Modules: []core.Module{experiments.Module},
//	})
//	a := core.NewClient(core.User{"user_id": "u_1"}).Universe("checkout").Assign()
//	color := a.Get("button_color", "blue")
//
// Experiments evaluate targeting and holdout gates with the SDK's internal
// rules evaluator, so this module fetches /sdk/flags as well as
// /sdk/experiments — but it never loads the flags module, and
// Client.GetFlag still needs flags.Module.
package experiments

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/shipeasy-ai/sdk-go/core"
	"github.com/shipeasy-ai/sdk-go/internal/rules"
)

// Module is the experiments module descriptor for Options.Modules.
var Module core.Module = module{}

type module struct{}

func (module) Name() string { return "experiments" }

func (module) Start(rt *core.Runtime) any {
	return &instance{
		rt:     rt,
		store:  rules.Attach(rt, true),
		sticky: rt.Options().StickyStore,
	}
}

// instance is the experiments module on one engine.
type instance struct {
	rt    *core.Runtime
	store *rules.Store
	// sticky, when set, locks in assignments per bucketing unit so a later
	// weight/allocation change can't reshuffle an enrolled user (a salt change
	// still reshuffles). Absent ⇒ deterministic.
	sticky core.StickyBucketStore

	mu           sync.RWMutex
	expOverrides map[string]core.ExperimentResult

	// exposureSeen dedups auto-logged exposures across Assign() calls in one
	// process (uid:experiment:group). Bounded — cleared at ~5000 entries.
	exposureMu   sync.Mutex
	exposureSeen map[string]struct{}
}

// OverrideExperiment forces enrolment in group with params for experiment name.
func (x *instance) OverrideExperiment(name, group string, params any) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.expOverrides == nil {
		x.expOverrides = map[string]core.ExperimentResult{}
	}
	x.expOverrides[name] = core.ExperimentResult{InExperiment: true, Group: group, Params: params}
}

// ClearOverrides drops every experiment override.
func (x *instance) ClearOverrides() {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.expOverrides = nil
}

// Assign assigns user within universeName. A universe is a mutual-exclusion
// pool, so the unit lands in AT MOST ONE experiment; an un-enrolled unit still
// resolves Get() to the universe defaults. Signed-cookie experiment overrides
// on ctx apply (a programmatic OverrideExperiment wins over a cookie override
// for the same experiment; a cookie group resolves its params from the blob's
// variant when it exists, else carries none).
func (x *instance) Assign(ctx context.Context, universeName string, user core.User) core.Assignment {
	x.rt.Emit("experiment", universeName)

	cookieExps := x.store.RequestOverrides(ctx).Exps()
	flags, exps := x.store.Blobs()

	x.mu.RLock()
	var expOv map[string]core.ExperimentResult
	if len(x.expOverrides) > 0 || len(cookieExps) > 0 {
		expOv = make(map[string]core.ExperimentResult, len(x.expOverrides)+len(cookieExps))
		for k, g := range cookieExps {
			r := core.ExperimentResult{InExperiment: true, Group: g}
			if exps != nil {
				if e, ok := exps.Experiments[k]; ok {
					for _, grp := range e.Groups {
						if grp.Name == g {
							r.Params = grp.Params
						}
					}
				}
			}
			expOv[k] = r
		}
		for k, v := range x.expOverrides {
			expOv[k] = v
		}
	}
	x.mu.RUnlock()

	var paramDefaults map[string]any
	if exps != nil {
		if uni, ok := exps.Universes[universeName]; ok {
			paramDefaults = rules.ParamDefaultsFromSchema(uni.ParamSchema)
		}
	}
	notEnrolled := core.DefaultsAssignment(paramDefaults)
	if exps == nil {
		return notEnrolled
	}

	// Candidate running experiments in this universe. Deterministic order:
	// pool-slice offset asc (slices are disjoint so <=1 matches under pooling),
	// then name. A universe-held-out or unallocated unit falls through to the
	// defaults-only handle.
	type cand struct {
		name string
		exp  rules.Experiment
	}
	candidates := make([]cand, 0)
	for name, e := range exps.Experiments {
		if e.Universe == universeName && e.Status == "running" {
			candidates = append(candidates, cand{name: name, exp: e})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		oi, oj := 0, 0
		if candidates[i].exp.PoolOffsetBp != nil {
			oi = *candidates[i].exp.PoolOffsetBp
		}
		if candidates[j].exp.PoolOffsetBp != nil {
			oj = *candidates[j].exp.PoolOffsetBp
		}
		if oi != oj {
			return oi < oj
		}
		return candidates[i].name < candidates[j].name
	})

	for _, cd := range candidates {
		exp := cd.exp
		var ov *core.ExperimentResult
		if r, ok := expOv[cd.name]; ok {
			ov = &r
		}
		st := rules.ClassifyOne(cd.name, &exp, flags, exps, user, x.sticky, ov)
		if st.State == rules.StateGroup {
			params, _ := st.Params.(map[string]any)
			// On-read exposure (spec step 7): the single exposure fires on the
			// first param read via Get, not here at assign time.
			name, group := cd.name, st.Group
			return core.NewAssignment(name, group, params, func() { x.postExposure(user, name, group) })
		}
		// "holdout"/"out": try the next candidate — under pooling only one slice
		// can match, so the loop naturally lands on the winner (or falls through).
	}
	return notEnrolled
}

// postExposure POSTs a single exposure for an enrolled (user, experiment, group).
// Deduped per process (bounded set) so repeated Assign() calls in one server
// don't spam /collect. Fire-and-forget; no-op in local mode. Exposures ride
// core's /collect transport — they do not need the events module.
func (x *instance) postExposure(user core.User, experimentName, group string) {
	if x.rt.LocalMode() {
		return
	}
	uid := ""
	if v, ok := user["user_id"]; ok && v != nil {
		uid = fmt.Sprintf("%v", v)
	} else if v, ok := user["anonymous_id"]; ok && v != nil {
		uid = fmt.Sprintf("%v", v)
	}
	dedupKey := uid + ":" + experimentName + ":" + group
	x.exposureMu.Lock()
	if x.exposureSeen == nil {
		x.exposureSeen = map[string]struct{}{}
	}
	if _, seen := x.exposureSeen[dedupKey]; seen {
		x.exposureMu.Unlock()
		return
	}
	if len(x.exposureSeen) > 5000 {
		x.exposureSeen = map[string]struct{}{}
	}
	x.exposureSeen[dedupKey] = struct{}{}
	x.exposureMu.Unlock()

	event := map[string]any{
		"type":       "exposure",
		"experiment": experimentName,
		"group":      group,
		"ts":         time.Now().UnixMilli(),
	}
	if v, ok := user["user_id"]; ok && v != nil {
		event["user_id"] = v
	}
	if v, ok := user["anonymous_id"]; ok && v != nil {
		event["anonymous_id"] = v
	}
	body, err := json.Marshal(map[string]any{"events": []any{event}})
	if err != nil {
		return
	}
	x.rt.PostCollect(body, "exposure send")
}

// Bootstrap fills the SSR payload's Experiments and Universes for user.
// Programmatic experiment overrides win.
func (x *instance) Bootstrap(user core.User, b *core.Bootstrap) {
	x.mu.RLock()
	expOv := make(map[string]core.ExperimentResult, len(x.expOverrides))
	for k, v := range x.expOverrides {
		expOv[k] = v
	}
	x.mu.RUnlock()

	flags, exps := x.store.Blobs()
	if exps == nil {
		return
	}
	for name := range exps.Experiments {
		e := exps.Experiments[name]
		uniName := e.Universe
		// Per-universe param defaults so the client can resolve
		// universe(name).get() even when the unit is not enrolled anywhere.
		if _, seen := b.Universes[uniName]; !seen {
			var defaults map[string]any
			if uni, ok := exps.Universes[uniName]; ok {
				defaults = rules.ParamDefaultsFromSchema(uni.ParamSchema)
			}
			if defaults == nil {
				defaults = map[string]any{}
			}
			b.Universes[uniName] = core.BootstrapUniverse{Defaults: defaults}
		}
		var ov *core.ExperimentResult
		if r, ok := expOv[name]; ok {
			ov = &r
		}
		st := rules.ClassifyOne(name, &e, flags, exps, user, x.sticky, ov)
		if st.State == rules.StateGroup {
			params := st.Params
			if params == nil {
				params = map[string]any{}
			}
			b.Experiments[name] = core.BootstrapExp{InExperiment: true, Group: st.Group, Params: params, Universe: uniName}
		} else {
			b.Experiments[name] = core.BootstrapExp{InExperiment: false, Group: "control", Params: map[string]any{}, Universe: uniName}
		}
	}
}
