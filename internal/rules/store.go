package rules

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/shipeasy-ai/sdk-go/core"
)

// Store is one engine's rules data: the /sdk/flags blob (gates, configs, kill
// switches, the override verify key) and, when the experiments module is
// configured, the /sdk/experiments blob. flags and experiments share it via
// core's per-engine Shared slot, so listing both costs one fetch per blob.
type Store struct {
	rt    *core.Runtime
	mu    sync.RWMutex
	flags *flagsBlob
	exps  *expsBlob
}

const storeKey = "rules.store"

// Attach returns the engine's Store, registering the /sdk/flags feed (always —
// experiments needs gates for targeting and holdout) and, with withExps, the
// /sdk/experiments feed. Feeds are fetched in registration order.
func Attach(rt *core.Runtime, withExps bool) *Store {
	s := rt.Shared(storeKey, func() any { return &Store{rt: rt} }).(*Store)
	rt.AddFeed(core.FlagsFeed, s.loadFlags)
	if withExps {
		rt.AddFeed(core.ExperimentsFeed, s.loadExps)
	}
	return s
}

func (s *Store) loadFlags(body []byte) error {
	var b flagsBlob
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	s.SetFlags(&b)
	return nil
}

func (s *Store) loadExps(body []byte) error {
	var b expsBlob
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	s.SetExps(&b)
	return nil
}

// SetFlags replaces the flags blob.
func (s *Store) SetFlags(b *FlagsBlob) {
	s.mu.Lock()
	s.flags = b
	s.mu.Unlock()
}

// SetExps replaces the experiments blob.
func (s *Store) SetExps(b *ExpsBlob) {
	s.mu.Lock()
	s.exps = b
	s.mu.Unlock()
}

// Flags returns the current flags blob (nil before the first fetch).
func (s *Store) Flags() *FlagsBlob {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.flags
}

// Exps returns the current experiments blob (nil before the first fetch).
func (s *Store) Exps() *ExpsBlob {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.exps
}

// Blobs returns both blobs under one lock.
func (s *Store) Blobs() (*FlagsBlob, *ExpsBlob) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.flags, s.exps
}

// ---- request-scoped DevTools overrides ----

// Overrides is a verified request-scoped override set (signed se_ov, plus the
// unsigned se_ov_dev cookie when DevOverrides is on). Gates covers feature
// gates AND kill switches.
type Overrides = requestOverrides

// Gate returns the overridden value of gate / kill switch name.
func (o *Overrides) Gate(name string) (bool, bool) {
	if o == nil {
		return false, false
	}
	v, ok := o.gates[name]
	return v, ok
}

// Config returns the overridden value of config name.
func (o *Overrides) Config(name string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.configs[name]
	return v, ok
}

// Exps returns the overridden experiment → group map (nil when none).
func (o *Overrides) Exps() map[string]string {
	if o == nil {
		return nil
	}
	return o.exps
}

// RequestOverrides returns the verified overrides for the request bound to ctx
// (verified once per request), or nil.
func (s *Store) RequestOverrides(ctx context.Context) *Overrides {
	v := s.rt.RequestMemo(ctx, "rules.overrides", func(cookie, header string) any {
		return s.overridesFromCookie(cookie, header)
	})
	ov, _ := v.(*requestOverrides)
	return ov
}

// overridesFromCookie verifies the Cookie header (or bare se_ov value) against
// the project's override key. Returns nil when overrides are disabled or
// invalid.
//
// overridesHeader is the X-Shipeasy-Overrides value (cookie-header syntax): for
// each cookie name the Cookie header wins and the custom header fills in when
// the cookie is absent. The same verification and guards apply to both.
func (s *Store) overridesFromCookie(cookieHeader, overridesHeader string) *requestOverrides {
	// Precedence (per name): signed se_ov > unsigned se_ov_dev. The dev cookie is
	// not even looked at unless DevOverrides is on in a non-production process.
	var dev *requestOverrides
	if s.rt.DevOverrides() {
		v := extractDevOverrideCookie(cookieHeader)
		if v == "" {
			v = extractDevOverrideCookie(overridesHeader)
		}
		dev = decodeDevOverrideCookie(v)
	}
	signed := s.signedOverrides(cookieHeader, overridesHeader)
	switch {
	case signed == nil:
		return dev
	case dev == nil:
		return signed
	}
	for k, v := range signed.gates {
		dev.gates[k] = v
	}
	for k, v := range signed.configs {
		dev.configs[k] = v
	}
	for k, v := range signed.exps {
		dev.exps[k] = v
	}
	return dev
}

func (s *Store) signedOverrides(cookieHeader, overridesHeader string) *requestOverrides {
	val := extractOverrideCookie(cookieHeader)
	if val == "" {
		val = extractOverrideCookie(overridesHeader)
	}
	if val == "" {
		return nil
	}
	flags := s.Flags()
	if flags == nil || flags.OverrideKey == "" || flags.OverrideKeyID == "" {
		return nil
	}
	ov, err := verifyOverrideCookie(val, flags.OverrideKey, flags.OverrideKeyID, time.Now())
	if err != nil {
		return nil
	}
	return ov
}
