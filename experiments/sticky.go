package experiments

import (
	"sync"

	"github.com/shipeasy-ai/sdk-go/core"
)

// inMemoryStickyStore is a process-local, Map-backed core.StickyBucketStore. Handy
// for tests and single-process servers; not shared across instances.
type inMemoryStickyStore struct {
	mu sync.RWMutex
	m  map[string]map[string]core.StickyEntry
}

// NewInMemoryStickyStore returns a process-local sticky store. An optional seed
// preloads assignments (the outer key is the unit, the inner key the experiment
// name); the store copies the seed so the caller's map is not retained.
func NewInMemoryStickyStore(seed ...map[string]map[string]core.StickyEntry) core.StickyBucketStore {
	m := map[string]map[string]core.StickyEntry{}
	if len(seed) > 0 && seed[0] != nil {
		for unit, exps := range seed[0] {
			inner := map[string]core.StickyEntry{}
			for exp, e := range exps {
				inner[exp] = e
			}
			m[unit] = inner
		}
	}
	return &inMemoryStickyStore{m: m}
}

func (s *inMemoryStickyStore) Get(unit string) map[string]core.StickyEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries, ok := s.m[unit]
	if !ok {
		return nil
	}
	// Return a copy so callers can't mutate the store's internal map.
	out := make(map[string]core.StickyEntry, len(entries))
	for k, v := range entries {
		out[k] = v
	}
	return out
}

func (s *inMemoryStickyStore) Set(unit, experiment string, entry core.StickyEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inner, ok := s.m[unit]
	if !ok {
		inner = map[string]core.StickyEntry{}
		s.m[unit] = inner
	}
	inner[experiment] = entry
}
