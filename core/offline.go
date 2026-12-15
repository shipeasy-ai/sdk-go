package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"github.com/shipeasy-ai/sdk-go/internal/testhooks"
)

func init() {
	testhooks.LoadSnapshot = func(e any, flags, experiments any) error {
		return loadSnapshot(e.(*Engine), flags, experiments)
	}
	testhooks.FetchAll = func(e any) (bool, error) {
		return e.(*Engine).fetchAll(context.Background())
	}
	testhooks.FireListeners = func(e any) { e.(*Engine).fireListeners() }
	testhooks.FeedPaths = func(e any) []string {
		eng := e.(*Engine)
		eng.mu.RLock()
		defer eng.mu.RUnlock()
		out := make([]string, 0, len(eng.feeds))
		for _, f := range eng.feeds {
			out = append(out, f.path)
		}
		return out
	}
	testhooks.LocalMode = func(e any) bool { return e.(*Engine).localMode }
	testhooks.InstallGlobal = func(e any) { installGlobalEngine(e.(*Engine), nil) }
	testhooks.ClientAttributes = func(c any) map[string]any { return c.(*Client).attributes }
	testhooks.APIKey = func(e any) string { return e.(*Engine).apiKey }
	testhooks.NewClientFor = func(e any, attrs map[string]any) any {
		return &Client{attributes: User(attrs), engine: e.(*Engine)}
	}
	testhooks.WithCorrelationID = withCorrelationID
	testhooks.WithRawCorrelationID = func(ctx context.Context, token string) context.Context {
		return context.WithValue(ctx, correlationKey{}, token)
	}
	testhooks.MarkInitialized = func(e any) { e.(*Engine).initialized.Store(true) }
	testhooks.TelemetryDisabled = func(e any) bool { return e.(*Engine).telemetry.disabled }
	testhooks.LogLevel = func(e any) string { return e.(*Engine).logLevel }
	testhooks.DevOverrides = func(e any, on bool) { e.(*Engine).devOverrides = on }
	testhooks.MakeInternalReportInert = func() {
		internalReportMu.Lock()
		internalIngestKey = internalPlaceholderKey
		internalReportMu.Unlock()
	}
	testhooks.ResetGlobals = func() {
		globalEngineMu.Lock()
		globalEngine = nil
		globalAttrs = nil
		globalEngineMu.Unlock()
		configureOnce = sync.Once{}
		SetDefaultEngine(nil)
	}
}

// Offline + test engines. Both do ZERO network — no key, no polling, no
// telemetry — and are usable immediately.
//
// The offline snapshot file is JSON of the shape
//
//	{
//	  "flags":       <verbatim body of GET /sdk/flags>,
//	  "experiments": <verbatim body of GET /sdk/experiments>
//	}
//
// i.e. the two blobs exactly as the edge serves them. Each blob goes to the
// configured module that reads it (flags / experiments); a blob no configured
// module reads is ignored. Override* setters still apply on top.

type offlineSnapshot struct {
	Flags       json.RawMessage `json:"flags"`
	Experiments json.RawMessage `json:"experiments"`
}

// Feed paths a snapshot's two blobs are loaded into.
const (
	FlagsFeed       = "/sdk/flags"
	ExperimentsFeed = "/sdk/experiments"
)

// NewTestClient returns a no-network, immediately-usable engine with the given
// modules: telemetry is disabled, Init/InitOnce never fetch, Track is a no-op,
// and no API key is required. Seed behavior with the Override* setters.
func NewTestClient(modules ...Module) *Engine {
	return newLocalEngine(Options{Modules: modules})
}

// NewOfflineClient reads a snapshot file and returns a no-network engine with
// the given modules, preloaded with the blobs they read.
func NewOfflineClient(path string, modules ...Module) (*Engine, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("shipeasy: read offline snapshot %q: %w", path, err)
	}
	var snap offlineSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("shipeasy: parse offline snapshot %q: %w", path, err)
	}
	c := newLocalEngine(Options{Modules: modules})
	if len(snap.Flags) > 0 {
		if err := c.loadFeed(FlagsFeed, snap.Flags); err != nil {
			return nil, fmt.Errorf("shipeasy: parse offline flags blob: %w", err)
		}
	}
	if len(snap.Experiments) > 0 {
		if err := c.loadFeed(ExperimentsFeed, snap.Experiments); err != nil {
			return nil, fmt.Errorf("shipeasy: parse offline experiments blob: %w", err)
		}
	}
	return c, nil
}

// NewOfflineClientFromSnapshot builds a no-network engine from in-memory blobs.
// flags and experiments are the parsed bodies of /sdk/flags and
// /sdk/experiments (any value json.Marshal can round-trip into the blob
// shapes). Either may be nil.
func NewOfflineClientFromSnapshot(flags, experiments any, modules ...Module) *Engine {
	c := newLocalEngine(Options{Modules: modules})
	if flags != nil {
		if b, err := json.Marshal(flags); err == nil {
			_ = c.loadFeed(FlagsFeed, b)
		}
	}
	if experiments != nil {
		if b, err := json.Marshal(experiments); err == nil {
			_ = c.loadFeed(ExperimentsFeed, b)
		}
	}
	return c
}

// loadSnapshot loads in-memory blobs into an engine's configured modules, as
// NewOfflineClientFromSnapshot does, and marks it initialized. Test seam (see
// internal/testhooks) for tests that need a live engine seeded with rules.
func loadSnapshot(e *Engine, flags, experiments any) error {
	if flags != nil {
		b, err := json.Marshal(flags)
		if err != nil {
			return err
		}
		if err := e.loadFeed(FlagsFeed, b); err != nil {
			return err
		}
	}
	if experiments != nil {
		b, err := json.Marshal(experiments)
		if err != nil {
			return err
		}
		if err := e.loadFeed(ExperimentsFeed, b); err != nil {
			return err
		}
	}
	e.initialized.Store(true)
	return nil
}
