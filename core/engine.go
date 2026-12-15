package core

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shipeasy-ai/sdk-go/internal/version"
)

const defaultBaseURL = "https://api.shipeasy.ai"

// SDKVersion is the SDK's own version (the VERSION file the publish workflow
// self-tags from). Reported as sdk_version on see() error events.
var SDKVersion = version.SDK

// Engine is the process-wide SDK instance: the key, the configured modules, the
// fetch/poll lifecycle, telemetry and the /collect transport. Configure builds
// it; application code reads through NewClient(user) and the package-level
// helpers, never the Engine itself.
//
// Engine holds no feature logic. Every read delegates to the module that owns
// it (flags, experiments, events, …); a read whose module was not configured
// warns once and returns the not-ready default.
type Engine struct {
	opts         Options
	apiKey       string
	baseURL      string
	http         *http.Client
	mu           sync.RWMutex
	pollInterval time.Duration
	stop         chan struct{}
	once         sync.Once
	initialized  atomic.Bool
	telemetry    *telemetry

	// env is the published env (e.g. "prod"), reported on see() error events.
	env string

	// localMode is set for test/offline engines and when the network master
	// switch is off: Init/InitOnce never fetch and nothing is sent, so the
	// engine does zero network and is usable immediately.
	localMode bool

	// feeds are the SDK endpoints the configured modules need fetched (the
	// flags module registers /sdk/flags; experiments both blobs). Guarded by mu.
	feeds []*feed

	// changeListeners fire after a background poll fetches NEW data (a 200, not
	// a 304). Guarded by mu. Never fired in localMode.
	changeListeners map[int]func()
	nextListenerID  int

	// privateAttributes are stripped from every outbound /collect payload.
	privateAttributes []string

	// logLevel is the resolved verbosity threshold (one of the LogLevel* keys).
	logLevel string

	// SSR tag defaults from Options. clientKey is the PUBLIC client key —
	// never the server key, which must not reach a browser.
	clientKey  string
	profile    string
	projectID  string
	cdnBaseURL string

	// devOverrides is true only when Options.DevOverrides was set AND the process
	// is non-production: the unsigned se_ov_dev cookie is then honored.
	devOverrides bool

	// modules maps a module name to its per-engine instance. Written once while
	// the engine is built, read-only afterwards.
	modules     map[string]any
	moduleOrder []string

	sharedMu sync.Mutex
	shared   map[string]any

	// warned dedups one-shot warnings (missing module, missing tag setting).
	warnMu sync.Mutex
	warned map[string]struct{}

	rt *Runtime
}

// feed is one SDK endpoint fetched on Init and on every poll, with its ETag
// and the module loader that parses a fresh 200 body.
type feed struct {
	path string
	etag string
	load func(body []byte) error
}

// NewEngine constructs the engine from opts and starts the listed modules. Most
// callers should use Configure (which also owns the fetch lifecycle) plus the
// bound Client(user) handle; NewEngine is for explicitly-managed instances.
func NewEngine(opts Options) *Engine {
	base := opts.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	hc := opts.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	env := opts.Env
	if env == "" {
		env = "prod"
	}
	telemetryURL := opts.TelemetryURL
	if telemetryURL == "" {
		telemetryURL = defaultTelemetryURL
	}

	// Environment-derived egress defaults. Both the master network switch and
	// usage telemetry default ON in production and OFF everywhere else; an
	// explicit option (a non-nil *bool) always overrides.
	prod := isProductionEnv(env)
	networkEnabled := prod
	if opts.IsNetworkEnabled != nil {
		networkEnabled = *opts.IsNetworkEnabled
	}
	trackingEnabled := prod
	if opts.IsTrackingEnabled != nil {
		trackingEnabled = *opts.IsTrackingEnabled
	}
	telemetryDisabled := !networkEnabled || !trackingEnabled || opts.DisableTelemetry

	c := &Engine{
		opts:              opts,
		apiKey:            opts.APIKey,
		baseURL:           base,
		http:              hc,
		pollInterval:      30 * time.Second,
		stop:              make(chan struct{}),
		telemetry:         newTelemetry(telemetryURL, opts.APIKey, "server", env, telemetryDisabled, hc),
		privateAttributes: opts.PrivateAttributes,
		env:               env,
		localMode:         !networkEnabled,
		logLevel:          resolveLogLevel(opts.LogLevel),
		clientKey:         opts.ClientKey,
		profile:           opts.Profile,
		projectID:         opts.ProjectID,
		cdnBaseURL:        opts.CDNBaseURL,
	}
	if opts.DevOverrides {
		if prod {
			c.logf(LogLevelWarn, "DevOverrides ignored: this process looks like production")
		} else {
			c.devOverrides = true
		}
	}
	c.attach(opts.Modules)
	// Register this engine as the default backing the package-level see()
	// funcs (last constructed wins — the server-SDK analog of shipeasy({key})).
	SetDefaultEngine(c)
	// Wire the internal self-monitoring channel (SDK bugs "on our end"). Forced
	// off when the network is disabled; the test/offline engines bypass this.
	setInternalReportContext(SDKVersion, networkEnabled && !opts.DisableInternalErrorReporting)
	return c
}

// newLocalEngine is the no-network, already-initialized base of the test and
// offline engines: telemetry off, Init/InitOnce/Track no-ops.
func newLocalEngine(opts Options) *Engine {
	c := &Engine{
		opts:         opts,
		baseURL:      defaultBaseURL,
		pollInterval: 30 * time.Second,
		stop:         make(chan struct{}),
		telemetry:    newTelemetry("", "", "server", "prod", true, nil),
		localMode:    true,
		env:          "prod",
		logLevel:     resolveLogLevel(opts.LogLevel),
	}
	c.initialized.Store(true)
	c.attach(opts.Modules)
	return c
}

func (c *Engine) Init(ctx context.Context) error {
	if c.localMode {
		return nil
	}
	if _, err := c.fetchAll(ctx); err != nil {
		return err
	}
	c.initialized.Store(true)
	// Nothing to refresh (errors / events / i18n only) ⇒ no poll goroutine.
	if c.hasFeeds() {
		go c.pollLoop()
	}
	return nil
}

func (c *Engine) InitOnce(ctx context.Context) error {
	if c.localMode || c.initialized.Load() {
		return nil
	}
	if _, err := c.fetchAll(ctx); err != nil {
		return err
	}
	c.initialized.Store(true)
	return nil
}

func (c *Engine) Destroy() {
	c.once.Do(func() { close(c.stop) })
}

// stripPrivate drops every key named in privateAttributes from an outbound
// properties bag. Returns the input unchanged when there's nothing to strip.
func (c *Engine) stripPrivate(props map[string]any) map[string]any {
	if len(props) == 0 || len(c.privateAttributes) == 0 {
		return props
	}
	out := make(map[string]any, len(props))
	for k, v := range props {
		private := false
		for _, p := range c.privateAttributes {
			if k == p {
				private = true
				break
			}
		}
		if !private {
			out[k] = v
		}
	}
	return out
}

// OnChange registers a listener fired after a background poll loads NEW data (a
// 200 response, not a 304). It returns a cancel function that deregisters the
// listener. Listeners never fire in localMode (no polling happens there).
func (c *Engine) OnChange(fn func()) (cancel func()) {
	c.mu.Lock()
	if c.changeListeners == nil {
		c.changeListeners = map[int]func(){}
	}
	id := c.nextListenerID
	c.nextListenerID++
	c.changeListeners[id] = fn
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		delete(c.changeListeners, id)
		c.mu.Unlock()
	}
}

// fireListeners invokes every registered change listener, recovering from any
// panic so one bad listener can't take down the poll goroutine.
func (c *Engine) fireListeners() {
	c.mu.RLock()
	fns := make([]func(), 0, len(c.changeListeners))
	for _, fn := range c.changeListeners {
		fns = append(fns, fn)
	}
	c.mu.RUnlock()
	for _, fn := range fns {
		func() {
			defer func() {
				if r := recover(); r != nil {
					c.logf(LogLevelError, "change listener panicked: %v", r)
				}
			}()
			fn()
		}()
	}
}

func (c *Engine) pollLoop() {
	for {
		select {
		case <-c.stop:
			return
		case <-time.After(c.pollInterval):
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			changed, err := c.fetchAll(ctx)
			cancel()
			if err != nil {
				c.logf(LogLevelWarn, "poll failed: %v", err)
				continue
			}
			if changed && !c.localMode {
				c.fireListeners()
			}
		}
	}
}

// addFeed registers an endpoint to fetch on Init and every poll. A path already
// registered (flags and experiments both need /sdk/flags) is kept once.
func (c *Engine) addFeed(path string, load func(body []byte) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, f := range c.feeds {
		if f.path == path {
			return
		}
	}
	c.feeds = append(c.feeds, &feed{path: path, load: load})
}

func (c *Engine) hasFeeds() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.feeds) > 0
}

// loadFeed hands a body to the loader registered for path (offline snapshots).
// A path no configured module asked for is ignored.
func (c *Engine) loadFeed(path string, body []byte) error {
	c.mu.RLock()
	var load func([]byte) error
	for _, f := range c.feeds {
		if f.path == path {
			load = f.load
		}
	}
	c.mu.RUnlock()
	if load == nil {
		return nil
	}
	return load(body)
}

// fetchAll fetches every registered feed (only what the configured modules
// need) and reports whether any returned NEW data (a 200, not a 304).
func (c *Engine) fetchAll(ctx context.Context) (bool, error) {
	c.mu.RLock()
	feeds := append([]*feed(nil), c.feeds...)
	c.mu.RUnlock()
	changed := false
	interval := 0
	for _, f := range feeds {
		iv, ch, err := c.fetchFeed(ctx, f)
		if err != nil {
			return false, err
		}
		if interval == 0 {
			interval = iv
		}
		changed = changed || ch
	}
	if interval > 0 && time.Duration(interval)*time.Second != c.pollInterval {
		c.pollInterval = time.Duration(interval) * time.Second
	}
	return changed, nil
}

// fetchFeed returns (pollInterval, changed, error); changed is true only when
// the response was a 200 with a fresh body (not a 304).
func (c *Engine) fetchFeed(ctx context.Context, f *feed) (int, bool, error) {
	c.mu.RLock()
	etag := f.etag
	c.mu.RUnlock()
	status, headers, body, err := c.get(ctx, f.path, etag)
	if err != nil {
		return 0, false, err
	}
	interval := 0
	if s := headers.Get("X-Poll-Interval"); s != "" {
		interval, _ = strconv.Atoi(s)
	}
	if status == http.StatusNotModified {
		return interval, false, nil
	}
	if status != http.StatusOK {
		return 0, false, fmt.Errorf("%s: %d", f.path, status)
	}
	if err := f.load(body); err != nil {
		return 0, false, err
	}
	if et := headers.Get("ETag"); et != "" {
		c.mu.Lock()
		f.etag = et
		c.mu.Unlock()
	}
	return interval, true, nil
}

func (c *Engine) get(ctx context.Context, path, etag string) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("X-SDK-Key", c.apiKey)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, body, err
}

func (c *Engine) post(path string, body []byte) error {
	req, err := http.NewRequest(http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("X-SDK-Key", c.apiKey)
	req.Header.Set("Content-Type", "text/plain")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode >= 400 {
		return fmt.Errorf("POST %s: %d", path, res.StatusCode)
	}
	return nil
}
