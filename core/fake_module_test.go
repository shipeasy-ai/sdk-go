package core

import (
	"context"
	"sync"
)

// fakeModule stands in for a real module in core's own tests (core cannot
// import the module packages — they import core). Every flag reads true, every
// config "v", every assignment enrolls in "exp"/"treatment"; panics makes every
// read panic, to drive recoverRead.
type fakeModule struct {
	name   string
	panics bool
	feeds  []string
	loaded *sync.Map // path -> body, when feeds are registered
}

func (m fakeModule) Name() string { return m.name }

func (m fakeModule) Start(rt *Runtime) any {
	for _, p := range m.feeds {
		p := p
		rt.AddFeed(p, func(body []byte) error {
			if m.loaded != nil {
				m.loaded.Store(p, string(body))
			}
			return nil
		})
	}
	return &fakeInstance{m: m}
}

type fakeInstance struct {
	m        fakeModule
	mu       sync.Mutex
	tracked  []string
	cleared  int
	override map[string]bool
}

func (f *fakeInstance) boom() {
	if f.m.panics {
		panic("fake module: boom")
	}
}

func (f *fakeInstance) FlagDetail(ctx context.Context, name string, user User) FlagDetail {
	f.boom()
	if v, ok := f.override[name]; ok {
		return FlagDetail{Value: v, Reason: ReasonOverride}
	}
	return FlagDetail{Value: true, Reason: ReasonRuleMatch}
}

func (f *fakeInstance) Config(ctx context.Context, name string) (any, bool) {
	f.boom()
	return "v", true
}

func (f *fakeInstance) Killswitch(ctx context.Context, name, switchKey string) bool {
	f.boom()
	return true
}

func (f *fakeInstance) OverrideFlag(name string, value bool) {
	if f.override == nil {
		f.override = map[string]bool{}
	}
	f.override[name] = value
}

func (f *fakeInstance) OverrideConfig(name string, value any) {}

func (f *fakeInstance) Assign(ctx context.Context, universe string, user User) Assignment {
	f.boom()
	return NewAssignment("exp", "treatment", map[string]any{"k": 1}, nil)
}

func (f *fakeInstance) OverrideExperiment(name, group string, params any) {}

func (f *fakeInstance) ClearOverrides() {
	f.mu.Lock()
	f.cleared++
	f.override = nil
	f.mu.Unlock()
}

func (f *fakeInstance) Track(userID, eventName string, properties map[string]any) {
	f.mu.Lock()
	f.tracked = append(f.tracked, userID+":"+eventName)
	f.mu.Unlock()
}
