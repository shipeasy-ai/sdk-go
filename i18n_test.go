package shipeasy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Server-side i18n parity with sdk-ruby 4.9.1 / sdk-ts 9.7.0 (shipeasy #743 /
// #744 / #740). Plural vectors are ported from sdk-ruby's i18n_plurals_spec.rb.

type i18nServer struct {
	srv      *httptest.Server
	hits     atomic.Int32
	mu       sync.Mutex
	profiles []string
	blobs    map[string]any // profile → JSON body
	status   int
}

func newI18nServer(t *testing.T, blobs map[string]any) *i18nServer {
	t.Helper()
	s := &i18nServer{blobs: blobs, status: http.StatusOK}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		if r.URL.Path != "/sdk/i18n/strings" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-SDK-Key") != "sdk_client_abc" || r.Header.Get("Accept") != "application/json" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		p := r.URL.Query().Get("profile")
		s.mu.Lock()
		s.profiles = append(s.profiles, p)
		status := s.status
		s.mu.Unlock()
		blob, ok := s.blobs[p]
		if !ok || status != http.StatusOK {
			if status == http.StatusOK {
				status = http.StatusNotFound
			}
			w.WriteHeader(status)
			return
		}
		_ = json.NewEncoder(w).Encode(blob)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func i18nEngine(t *testing.T, s *i18nServer, opts ...func(*Options)) *Engine {
	t.Helper()
	on := true
	o := Options{
		APIKey: "sdk_server_x", ClientKey: "sdk_client_abc", Profile: "en:prod",
		CDNBaseURL: s.srv.URL, IsNetworkEnabled: &on, DisableInternalErrorReporting: true,
		LogLevel: LogLevelSilent,
	}
	for _, f := range opts {
		f(&o)
	}
	eng := NewEngine(o)
	t.Cleanup(eng.Destroy)
	return eng
}

var ruQuestions = map[string]any{
	"q.count.one":   "{{count}} вопрос",
	"q.count.few":   "{{count}} вопроса",
	"q.count.many":  "{{count}} вопросов",
	"q.count.other": "{{count}} вопроса",
}

func TestI18nTPicksRussianPluralForms(t *testing.T) {
	s := newI18nServer(t, map[string]any{"ru:prod": map[string]any{"locale": "ru", "strings": ruQuestions}})
	eng := i18nEngine(t, s, func(o *Options) { o.Profile = "ru:prod" })
	for _, tc := range []struct {
		count any
		want  string
	}{
		{1, "1 вопрос"}, {3, "3 вопроса"}, {int64(5), "5 вопросов"}, {11, "11 вопросов"},
		{21, "21 вопрос"}, {1.5, "1.5 вопроса"}, {float64(2), "2 вопроса"},
	} {
		if got := eng.T("q.count", map[string]any{"count": tc.count}); got != tc.want {
			t.Errorf("count=%v: got %q want %q", tc.count, got, tc.want)
		}
	}
}

func TestI18nTFallsBackToOtherThenKey(t *testing.T) {
	s := newI18nServer(t, map[string]any{"en:prod": map[string]any{"locale": "en", "strings": map[string]any{
		"a.other": "{{count}} things", "b": "{{count}} b", "hi": "Hi {{name}}, {{missing}}",
	}}})
	eng := i18nEngine(t, s)
	cases := map[string]string{
		eng.T("a", map[string]any{"count": 1}):             "1 things",
		eng.T("b", map[string]any{"count": 2}):             "2 b",
		eng.T("b", map[string]any{"count": "2"}):           "2 b", // a string count picks no form
		eng.T("hi", map[string]any{"name": "Sam"}):         "Hi Sam, {{missing}}",
		eng.T("missing.key", nil):                          "missing.key",
		eng.T("hi", map[string]any{"name": "{{missing}}"}): "Hi {{missing}}, {{missing}}", // one pass
		eng.T("x {{n}}", map[string]any{"n": 3}):           "x 3",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
}

func TestI18nTExpandsICUPluralBlocks(t *testing.T) {
	s := newI18nServer(t, map[string]any{"ru:prod": map[string]any{"locale": "ru", "strings": map[string]any{
		"q": "У вас {count, plural, =0 {нет вопросов} one {# вопрос} few {# вопроса} many {# вопросов} other {# вопроса}}",
	}}})
	eng := i18nEngine(t, s)
	o := TagOptions{I18nProfile: "ru:prod"}
	for n, want := range map[int]string{0: "У вас нет вопросов", 2: "У вас 2 вопроса", 25: "У вас 25 вопросов"} {
		if got := eng.T("q", map[string]any{"count": n}, o); got != want {
			t.Errorf("count=%d: got %q want %q", n, got, want)
		}
	}
}

func TestI18nNetworkOffReturnsKeys(t *testing.T) {
	// Test engines (and any engine with the network off) never fetch: T is the
	// render-keys-only mode, returning the key with no interpolation surprises.
	eng := NewTestClient()
	if got := eng.T("checkout.cta", map[string]any{"name": "Sam"}); got != "checkout.cta" {
		t.Fatalf("got %q", got)
	}
	if got := eng.I18nInlineData(); got != "" {
		t.Fatalf("inline data with network off = %q", got)
	}
	if got := eng.I18nLocale(TagOptions{I18nProfile: "ru:prod"}); got != "ru" {
		t.Fatalf("locale = %q", got)
	}
}

func TestI18nCachesPerProfile(t *testing.T) {
	s := newI18nServer(t, map[string]any{
		"en:prod": map[string]any{"strings": map[string]any{"k": "en"}},
		"ru:prod": map[string]any{"strings": map[string]any{"k": "ru"}},
	})
	eng := i18nEngine(t, s)
	for i := 0; i < 3; i++ {
		if eng.T("k", nil) != "en" || eng.T("k", nil, TagOptions{I18nProfile: "ru:prod"}) != "ru" {
			t.Fatal("wrong profile served")
		}
	}
	if h := s.hits.Load(); h != 2 {
		t.Fatalf("expected one fetch per profile, got %d", h)
	}

	// Negative TTL disables caching.
	s2 := newI18nServer(t, map[string]any{"en:prod": map[string]any{"strings": map[string]any{"k": "v"}}})
	eng2 := i18nEngine(t, s2, func(o *Options) { o.I18nCacheTTL = -1 })
	eng2.T("k", nil)
	eng2.T("k", nil)
	if h := s2.hits.Load(); h != 2 {
		t.Fatalf("no-cache engine fetched %d times", h)
	}

	// An elapsed TTL refetches.
	s3 := newI18nServer(t, map[string]any{"en:prod": map[string]any{"strings": map[string]any{"k": "v"}}})
	eng3 := i18nEngine(t, s3, func(o *Options) { o.I18nCacheTTL = 20 * time.Millisecond })
	eng3.T("k", nil)
	time.Sleep(40 * time.Millisecond)
	eng3.T("k", nil)
	if h := s3.hits.Load(); h != 2 {
		t.Fatalf("expired entry was not refetched (%d hits)", h)
	}
}

func TestI18nConcurrentColdReadsShareOneFetch(t *testing.T) {
	s := newI18nServer(t, map[string]any{"en:prod": map[string]any{"strings": map[string]any{"k": "v"}}})
	eng := i18nEngine(t, s)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if eng.T("k", nil) != "v" {
				t.Error("wrong value")
			}
		}()
	}
	wg.Wait()
	if h := s.hits.Load(); h != 1 {
		t.Fatalf("cold cache fetched %d times, want 1", h)
	}
}

func TestI18nFetchFailureFallsBackToKey(t *testing.T) {
	s := newI18nServer(t, map[string]any{})
	s.status = http.StatusInternalServerError
	eng := i18nEngine(t, s)
	if got := eng.T("k", map[string]any{"count": 2}); got != "k" {
		t.Fatalf("got %q", got)
	}
	if _, ok := eng.I18nStringsFor(); ok {
		t.Fatal("failed fetch reported ok")
	}
	if got := eng.I18nLocale(); got != "en" {
		t.Fatalf("locale = %q", got)
	}
	// A dead CDN is not hammered on every render.
	eng.T("k", nil)
	if h := s.hits.Load(); h != 1 {
		t.Fatalf("failure not remembered: %d hits", h)
	}

	// Unreachable host, bad JSON, and no client key never panic either.
	bad := NewEngine(Options{CDNBaseURL: "http://127.0.0.1:1", ClientKey: "k", IsNetworkEnabled: boolPtr(true), LogLevel: LogLevelSilent, DisableInternalErrorReporting: true})
	if got := bad.T("k", nil); got != "k" {
		t.Fatalf("unreachable: %q", got)
	}
	nokey := i18nEngine(t, s, func(o *Options) { o.ClientKey = "" })
	if got := nokey.T("k", nil); got != "k" {
		t.Fatalf("no key: %q", got)
	}
}

func TestI18nLocale(t *testing.T) {
	s := newI18nServer(t, map[string]any{
		"ru:prod":   map[string]any{"locale": "ru-RU", "strings": map[string]any{}},
		"de:prod":   map[string]any{"strings": map[string]any{}},
		"marketing": map[string]any{"strings": map[string]any{}},
	})
	eng := i18nEngine(t, s)
	for profile, want := range map[string]string{
		"ru:prod": "ru-RU", "de:prod": "de", "marketing": "en", "pt-BR:staging": "pt-BR",
	} {
		if got := eng.I18nLocale(TagOptions{I18nProfile: profile}); got != want {
			t.Errorf("I18nLocale(%q) = %q want %q", profile, got, want)
		}
	}
	if got := eng.I18nFormat(TagOptions{I18nProfile: "ru:prod"}).Locale; got != "ru-RU" {
		t.Errorf("I18nFormat locale = %q", got)
	}
}

func TestI18nInlineDataEscapes(t *testing.T) {
	s := newI18nServer(t, map[string]any{"en:prod": map[string]any{"locale": "en", "strings": map[string]any{
		"evil": "</script><script>alert(1)</script><!-- &  ",
		"n":    7,
	}}})
	eng := i18nEngine(t, s)
	got := eng.I18nInlineData()
	if !strings.HasPrefix(got, `<script id="i18n-data" type="application/json">`) || !strings.HasSuffix(got, "</script>") {
		t.Fatalf("bad wrapper: %s", got)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(got, `<script id="i18n-data" type="application/json">`), "</script>")
	for _, bad := range []string{"<", ">", "&", " "} {
		if strings.Contains(body, bad) {
			t.Fatalf("inline JSON carries raw %q: %s", bad, body)
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("inline JSON invalid: %v", err)
	}
	strs := decoded["strings"].(map[string]any)
	if strs["evil"] != "</script><script>alert(1)</script><!-- &  " || strs["n"].(float64) != 7 {
		t.Fatalf("round-trip lost data: %v", strs)
	}
}

func TestI18nHeadTagsCarryOneProfile(t *testing.T) {
	s := newI18nServer(t, map[string]any{
		"en:prod": map[string]any{"strings": map[string]any{"greeting": "Hello"}},
		"ru:prod": map[string]any{"strings": map[string]any{"greeting": "Привет"}},
	})
	eng := i18nEngine(t, s)

	// shipeasy #740: the inline data and the loader must name the same profile.
	head := eng.I18nHeadTags(TagOptions{I18nProfile: "ru:prod"})
	if !strings.Contains(head, `data-profile="ru:prod"`) || strings.Contains(head, `data-profile="en:prod"`) {
		t.Fatalf("loader profile mismatch: %s", head)
	}
	if !strings.Contains(head, "Привет") || strings.Contains(head, "Hello") {
		t.Fatalf("inline data profile mismatch: %s", head)
	}
	s.mu.Lock()
	if len(s.profiles) != 1 || s.profiles[0] != "ru:prod" {
		t.Fatalf("fetched profiles = %v", s.profiles)
	}
	s.mu.Unlock()

	def := eng.I18nHeadTags() + "\n<script src=\"/bootstrap.js\"></script>"
	if !strings.Contains(def, `data-profile="en:prod"`) || !strings.Contains(def, "i18n-data") {
		t.Fatalf("default head: %s", def)
	}
	if strings.Count(def, "<script") != strings.Count(def, "</script>") || strings.Contains(def, "/>") {
		t.Fatalf("unclosed or self-closing script: %s", def)
	}

	// No blob → just the loader tag.
	if got := eng.I18nHeadTags(TagOptions{I18nProfile: "fr:prod"}); strings.Contains(got, "i18n-data") || !strings.Contains(got, "loader.js") {
		t.Fatalf("head without blob: %s", got)
	}
}

func TestI18nScriptTagPerCallProfileAndHideUntilReady(t *testing.T) {
	c := seedEngine(localEngine(Options{ClientKey: "sdk_client_abc", Profile: "en:prod"}))
	if tag := c.I18nScriptTag(TagOptions{I18nProfile: "ru:prod"}); !strings.Contains(tag, `data-profile="ru:prod"`) {
		t.Fatalf("per-call profile ignored: %s", tag)
	}
	if tag := c.I18nScriptTag(); strings.Contains(tag, "data-hide-until-ready") || !strings.HasSuffix(tag, "></script>") {
		t.Fatalf("default tag: %s", tag)
	}
	if tag := c.I18nScriptTag(TagOptions{HideUntilReady: true}); !strings.Contains(tag, `data-hide-until-ready="true"`) {
		t.Fatalf("hide-until-ready missing: %s", tag)
	}
}

func TestI18nPackageFacade(t *testing.T) {
	defer resetGlobalForTest()
	ConfigureForTesting(TestOptions{})
	if got := T("checkout.cta", map[string]any{"name": "Sam"}); got != "checkout.cta" {
		t.Fatalf("T under ConfigureForTesting = %q", got)
	}
	if got := I18nLocale(TagOptions{I18nProfile: "ru:prod"}); got != "ru" {
		t.Fatalf("I18nLocale = %q", got)
	}
	if got := I18nFormat(TagOptions{I18nProfile: "ru:prod"}).List([]string{"a", "b"}); got != "a и b" {
		t.Fatalf("I18nFormat list = %q", got)
	}
	if got := I18nInlineData(); got != "" {
		t.Fatalf("I18nInlineData = %q", got)
	}
	if got := I18nHeadTags(TagOptions{I18nProfile: "ru:prod", ClientKey: "k"}); !strings.Contains(got, `data-profile="ru:prod"`) {
		t.Fatalf("I18nHeadTags = %q", got)
	}
	if _, ok := I18nStringsFor(); ok {
		t.Fatal("I18nStringsFor ok with network off")
	}
}

func TestI18nTFallback(t *testing.T) {
	s := newI18nServer(t, map[string]any{"ru:prod": map[string]any{"locale": "ru", "strings": ruQuestions}})
	eng := i18nEngine(t, s)
	ru := TagOptions{I18nProfile: "ru:prod"}

	// A published key wins over the fallback.
	eq(t, "found", eng.TFallback("q.count", "{{count}} questions", map[string]any{"count": 5}, ru), "5 вопросов")
	// A missing key renders the fallback with the vars and the locale's plural rules.
	eq(t, "missing key", eng.TFallback("nope", "Hi {{name}}", map[string]any{"name": "Sam"}, ru), "Hi Sam")
	eq(t, "missing key ICU", eng.TFallback("nope",
		"{count, plural, one {# вопрос} few {# вопроса} many {# вопросов} other {# вопроса}}",
		map[string]any{"count": 3}, ru), "3 вопроса")
	eq(t, "empty fallback", eng.TFallback("nope", "", nil, ru), "")
	// An unfetchable profile renders the fallback too (locale from the profile).
	eq(t, "unfetchable profile", eng.TFallback("q.count",
		"{count, plural, one {# вопрос} few {# вопроса} many {# вопросов} other {# вопроса}}",
		map[string]any{"count": 5}, TagOptions{I18nProfile: "ru:staging"}), "5 вопросов")
	// T without a fallback still returns the key, interpolated.
	eq(t, "no fallback", eng.T("nope {{n}}", map[string]any{"n": 1}, TagOptions{I18nProfile: "de:prod"}), "nope 1")

	// Network off: the key verbatim, never the fallback.
	off := NewTestClient()
	eq(t, "network off", off.TFallback("checkout.cta", "Buy {{x}}", map[string]any{"x": 1}), "checkout.cta")
	eq(t, "network off T", off.T("k {{x}}", map[string]any{"x": 1}), "k {{x}}")

	defer resetGlobalForTest()
	ConfigureForTesting(TestOptions{})
	eq(t, "facade", TFallback("checkout.cta", "Buy now", nil), "checkout.cta")
}

// The public T / TFallback path renders values and fallbacks with the same
// formatter.
func TestI18nTRendersSelectAndDate(t *testing.T) {
	s := newI18nServer(t, map[string]any{"ru:prod": map[string]any{"locale": "ru", "strings": map[string]any{
		"reply": "{g, select, female {Она ответила} male {Он ответил} other {Они ответили}}",
		"due":   "Срок {d, date}",
		"place": "{n, selectordinal, other {#-е место}}",
	}}})
	eng := i18nEngine(t, s)
	ru := TagOptions{I18nProfile: "ru:prod"}
	eq(t, "select", eng.T("reply", map[string]any{"g": "female"}, ru), "Она ответила")
	eq(t, "select other", eng.T("reply", map[string]any{"g": "x"}, ru), "Они ответили")
	eq(t, "select missing", eng.T("reply", nil, ru), "{g, select, female {Она ответила} male {Он ответил} other {Они ответили}}")
	eq(t, "date ISO", eng.T("due", map[string]any{"d": "2026-03-05T12:00:00Z"}, ru), "Срок 05.03.2026")
	eq(t, "date time.Time", eng.T("due", map[string]any{"d": time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}, ru), "Срок 13.12.2026")
	eq(t, "selectordinal", eng.T("place", map[string]any{"n": 1200}, ru), "1 200-е место")
	eq(t, "fallback select", eng.TFallback("nope", "{g, select, male {He} other {They}} replied", map[string]any{"g": "male"}, ru), "He replied")
	eq(t, "fallback date", eng.TFallback("nope", "Due {d, date}", map[string]any{"d": time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)}, TagOptions{I18nProfile: "en:prod"}), "Due 3/5/2026")
}

func eq(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %q want %q", what, got, want)
	}
}
