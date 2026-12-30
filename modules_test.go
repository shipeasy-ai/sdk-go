package shipeasy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"testing"

	shipeasy "github.com/shipeasy-ai/sdk-go"
	"github.com/shipeasy-ai/sdk-go/bugreports"
	"github.com/shipeasy-ai/sdk-go/core"
	seerrors "github.com/shipeasy-ai/sdk-go/errors"
	"github.com/shipeasy-ai/sdk-go/events"
	"github.com/shipeasy-ai/sdk-go/experiments"
	"github.com/shipeasy-ai/sdk-go/flags"
	"github.com/shipeasy-ai/sdk-go/i18n"
	"github.com/shipeasy-ai/sdk-go/internal/testhooks"
)

// captureLog redirects the standard logger (what the SDK logs through) for the
// duration of the test and returns the buffer.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return &buf
}

// restoreDefaultEngine puts back the engine backing the package-level see()
// family after a test builds its own with core.NewEngine.
func restoreDefaultEngine(t *testing.T) {
	t.Helper()
	prev := core.DefaultEngine()
	t.Cleanup(func() {
		core.SetDefaultEngine(prev)
		testhooks.MakeInternalReportInert()
	})
}

func boolPtr(b bool) *bool { return &b }

var (
	allModuleNames = []string{"flags", "experiments", "events", "errors", "i18n", "bugreports"}
	user           = core.User{"user_id": "u1"}
)

// ---- missing module: not-ready default + exactly one warning per API ----

func TestMissingFlagsModuleReturnsDefaultsAndWarnsOncePerAPI(t *testing.T) {
	buf := captureLog(t)
	e := core.NewTestClient(events.Module)

	for i := 0; i < 3; i++ {
		if e.GetFlag("f", user) {
			t.Fatal("GetFlag without the flags module must be false")
		}
		if !e.GetFlagOr("f", user, true) {
			t.Fatal("GetFlagOr without the flags module must return the default")
		}
		if d := e.GetFlagDetail("f", user); d.Value || d.Reason != core.ReasonClientNotReady {
			t.Fatalf("GetFlagDetail = %+v, want not-ready false", d)
		}
		if v, ok := e.GetConfig("c"); ok || v != nil {
			t.Fatalf("GetConfig = (%v, %v), want (nil, false)", v, ok)
		}
		if v := e.GetConfigOr("c", 7); v != 7 {
			t.Fatalf("GetConfigOr = %v, want the default", v)
		}
		if e.GetKillswitch("k", "") {
			t.Fatal("GetKillswitch without the flags module must be false")
		}
	}

	out := buf.String()
	for _, api := range []string{"GetFlag", "GetFlagOr", "GetFlagDetail", "GetConfig", "GetConfigOr", "GetKillswitch"} {
		want := core.MissingModuleMessage("flags", api)
		if n := strings.Count(out, want); n != 1 {
			t.Errorf("%s: warning logged %d times, want 1\nlog:\n%s", api, n, out)
		}
	}
	if !strings.Contains(out, `"github.com/shipeasy-ai/sdk-go/flags"`) || !strings.Contains(out, "flags.Module") {
		t.Errorf("warning must name the import path and the module value to add:\n%s", out)
	}
}

func TestMissingExperimentsModuleReturnsNotEnrolled(t *testing.T) {
	buf := captureLog(t)
	e := core.NewTestClient(flags.Module)
	for i := 0; i < 2; i++ {
		a := e.Universe("checkout").Assign(user)
		if a.Enrolled {
			t.Fatal("Assign without the experiments module must not enroll")
		}
		if got := a.Get("color", "blue"); got != "blue" {
			t.Fatalf("Get = %v, want the fallback", got)
		}
	}
	if n := strings.Count(buf.String(), core.MissingModuleMessage("experiments", "Universe.Assign")); n != 1 {
		t.Fatalf("experiments warning logged %d times, want 1:\n%s", n, buf.String())
	}
}

func TestMissingEventsModuleTrackIsNoop(t *testing.T) {
	buf := captureLog(t)
	e := core.NewTestClient(flags.Module)
	e.Track("u1", "purchase", nil)
	e.Track("u1", "purchase", nil)
	if n := strings.Count(buf.String(), core.MissingModuleMessage("events", "Track")); n != 1 {
		t.Fatalf("events warning logged %d times, want 1:\n%s", n, buf.String())
	}
}

func TestMissingErrorsModuleSeeIsNoop(t *testing.T) {
	buf := captureLog(t)
	e := core.NewTestClient(flags.Module)
	r := seerrors.For(e)
	r.See(errors.New("boom")).CausesThe("checkout").To("fail")
	r.See(errors.New("boom")).To("fail")
	r.SeeViolation("v").To("fail")
	if n := strings.Count(buf.String(), core.MissingModuleMessage("errors", "See")); n != 1 {
		t.Fatalf("errors warning logged %d times for See, want 1:\n%s", n, buf.String())
	}
	if n := strings.Count(buf.String(), core.MissingModuleMessage("errors", "SeeViolation")); n != 1 {
		t.Fatalf("errors warning logged %d times for SeeViolation, want 1:\n%s", n, buf.String())
	}
}

func TestMissingI18nModuleRendersKeyAndFallback(t *testing.T) {
	buf := captureLog(t)
	e := core.NewTestClient(flags.Module)
	tr := i18n.For(e)
	if got := tr.T("app.title", nil); got != "app.title" {
		t.Fatalf("T = %q, want the key", got)
	}
	if got := tr.T("app.title", nil); got != "app.title" {
		t.Fatalf("T = %q, want the key", got)
	}
	if got := tr.TFallback("app.title", "Hello {name}", map[string]any{"name": "Ann"}); got != "Hello Ann" {
		t.Fatalf("TFallback = %q, want the rendered fallback", got)
	}
	if got := tr.I18nHeadTags(); got != "" {
		t.Fatalf("I18nHeadTags = %q, want empty", got)
	}
	if n := strings.Count(buf.String(), core.MissingModuleMessage("i18n", "T")); n != 1 {
		t.Fatalf("i18n warning logged %d times for T, want 1:\n%s", n, buf.String())
	}
}

func TestMissingBugreportsModuleReturnsErrNotConfigured(t *testing.T) {
	buf := captureLog(t)
	e := core.NewTestClient(flags.Module)
	for i := 0; i < 2; i++ {
		if _, err := bugreports.For(e).SubmitPublicBug(context.Background(), bugreports.Bug{Title: "x"}); !errors.Is(err, bugreports.ErrNotConfigured) {
			t.Fatalf("err = %v, want ErrNotConfigured", err)
		}
	}
	if n := strings.Count(buf.String(), core.MissingModuleMessage("bugreports", "SubmitPublicBug")); n != 1 {
		t.Fatalf("bugreports warning logged %d times, want 1:\n%s", n, buf.String())
	}
}

// ---- test helpers fail loudly ----

func TestOverridesPanicWithoutTheirModule(t *testing.T) {
	e := core.NewTestClient(seerrors.Module)
	for name, fn := range map[string]func(){
		"OverrideFlag":       func() { e.OverrideFlag("f", true) },
		"OverrideConfig":     func() { e.OverrideConfig("c", 1) },
		"OverrideExperiment": func() { e.OverrideExperiment("x", "treatment", nil) },
	} {
		func() {
			defer func() {
				r := recover()
				if r == nil {
					t.Errorf("%s without its module must panic", name)
					return
				}
				if !strings.Contains(r.(string), name) || !strings.Contains(r.(string), "Options.Modules") {
					t.Errorf("%s panic %q must name the API and what to add", name, r)
				}
			}()
			fn()
		}()
	}
	e.ClearOverrides() // no module holds overrides: a quiet no-op
}

func TestOverridesWorkWithTheirModule(t *testing.T) {
	e := core.NewTestClient(flags.Module, experiments.Module)
	e.OverrideFlag("f", true)
	e.OverrideConfig("c", 3)
	if !e.GetFlag("f", user) || e.GetConfigOr("c", 0) != 3 {
		t.Fatal("overrides on a flags-configured engine must apply")
	}
	e.ClearOverrides()
	if e.GetFlag("f", user) {
		t.Fatal("ClearOverrides must reach the flags module")
	}
}

// ---- core-only / module list warnings ----

func TestNilModuleListWarnsOnceEmptyListIsQuiet(t *testing.T) {
	buf := captureLog(t)
	core.NewTestClient()
	if n := strings.Count(buf.String(), "no modules configured"); n != 1 {
		t.Fatalf("nil module list: %d warnings, want 1:\n%s", n, buf.String())
	}
	buf.Reset()
	core.NewTestClient([]core.Module{}...)
	if buf.Len() != 0 {
		t.Fatalf("explicit empty module list must be quiet, got:\n%s", buf.String())
	}
}

// ---- only configured modules fetch ----

type recorder struct {
	mu    sync.Mutex
	paths []string
}

func (r *recorder) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.paths = append(r.paths, req.URL.Path)
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/sdk/flags":
			_, _ = w.Write([]byte(`{"version":"1","gates":{},"configs":{},"killswitches":{}}`))
		case "/sdk/experiments":
			_, _ = w.Write([]byte(`{"version":"1","experiments":{},"universes":{}}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (r *recorder) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append([]string(nil), r.paths...)
	sort.Strings(out)
	return out
}

func TestOnlyConfiguredModulesFetch(t *testing.T) {
	cases := []struct {
		name    string
		modules []core.Module
		want    []string
	}{
		{"errors only", []core.Module{seerrors.Module}, nil},
		{"events + i18n + bugreports", []core.Module{events.Module, i18n.Module, bugreports.Module}, nil},
		{"flags only", []core.Module{flags.Module}, []string{"/sdk/flags"}},
		{"experiments", []core.Module{experiments.Module}, []string{"/sdk/experiments", "/sdk/flags"}},
		{"flags + experiments", []core.Module{flags.Module, experiments.Module}, []string{"/sdk/experiments", "/sdk/flags"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			restoreDefaultEngine(t)
			rec := &recorder{}
			srv := rec.server(t)
			e := core.NewEngine(core.Options{
				APIKey:                        "sdk_server_test",
				BaseURL:                       srv.URL,
				Modules:                       tc.modules,
				IsNetworkEnabled:              boolPtr(true),
				IsTrackingEnabled:             boolPtr(false),
				DisableInternalErrorReporting: true,
			})
			defer e.Destroy()
			if err := e.InitOnce(context.Background()); err != nil {
				t.Fatalf("InitOnce: %v", err)
			}
			got := rec.got()
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("requests = %v, want %v", got, tc.want)
			}
			feeds := testhooks.FeedPaths(e)
			sort.Strings(feeds)
			if strings.Join(feeds, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("registered feeds = %v, want %v", feeds, tc.want)
			}
		})
	}
}

// ---- the barrel is every module ----

func TestBarrelDefaultsToEveryModule(t *testing.T) {
	names := make([]string, 0, len(shipeasy.AllModules()))
	for _, m := range shipeasy.AllModules() {
		names = append(names, m.Name())
	}
	if strings.Join(names, ",") != strings.Join(allModuleNames, ",") {
		t.Fatalf("AllModules = %v, want %v", names, allModuleNames)
	}

	check := func(label string, e *core.Engine) {
		t.Helper()
		for _, n := range allModuleNames {
			if !e.HasModule(n) {
				t.Errorf("%s: module %q not started", label, n)
			}
		}
		feeds := testhooks.FeedPaths(e)
		sort.Strings(feeds)
		if strings.Join(feeds, ",") != "/sdk/experiments,/sdk/flags" {
			t.Errorf("%s: feeds = %v, want both", label, feeds)
		}
	}
	check("NewTestClient", shipeasy.NewTestClient().Engine)

	restoreDefaultEngine(t)
	e := shipeasy.NewEngine(shipeasy.Options{APIKey: "k", IsNetworkEnabled: boolPtr(false)})
	check("NewEngine", e.Engine)

	// An explicit list under the barrel is honored, not widened.
	only := shipeasy.NewEngine(shipeasy.Options{APIKey: "k", IsNetworkEnabled: boolPtr(false), Modules: []shipeasy.Module{flags.Module}})
	if only.HasModule("experiments") || !only.HasModule("flags") {
		t.Fatal("an explicit Modules list under the barrel must be used as given")
	}
}

// ---- bugreports: the public intake ----

func TestBugreportsPostsWithTheClientKey(t *testing.T) {
	restoreDefaultEngine(t)
	var gotPath, gotKey string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotKey = r.URL.Path, r.Header.Get("X-SDK-Key")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		if r.URL.Path == "/ops/feature-request" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"t1","number":42}`))
	}))
	defer srv.Close()

	e := core.NewEngine(core.Options{
		APIKey:                        "sdk_server_secret",
		ClientKey:                     "sdk_client_public",
		BaseURL:                       srv.URL,
		Modules:                       []core.Module{bugreports.Module},
		IsNetworkEnabled:              boolPtr(true),
		IsTrackingEnabled:             boolPtr(false),
		DisableInternalErrorReporting: true,
	})
	r := bugreports.For(e)
	tk, err := r.SubmitPublicBug(context.Background(), bugreports.Bug{Title: "Checkout button dead", Priority: "high", Scope: &bugreports.Scope{Attr: "org_id", Value: "acme"}})
	if err != nil {
		t.Fatalf("SubmitPublicBug: %v", err)
	}
	if tk.Number != 42 || tk.ID != "t1" {
		t.Fatalf("ticket = %+v", tk)
	}
	if gotPath != "/ops/bug" || gotKey != "sdk_client_public" {
		t.Fatalf("POST %s with key %q, want /ops/bug with the client key", gotPath, gotKey)
	}
	if gotBody["title"] != "Checkout button dead" || gotBody["priority"] != "high" {
		t.Fatalf("body = %v", gotBody)
	}
	if scope, _ := gotBody["scope"].(map[string]any); len(scope) != 2 || scope["attr"] != "org_id" || scope["value"] != "acme" {
		t.Fatalf("scope = %v", gotBody["scope"])
	}
	if _, err := r.SubmitPublicFeature(context.Background(), bugreports.FeatureRequest{Title: "Dark mode"}); !errors.Is(err, bugreports.ErrPublicTicketsDisabled) {
		t.Fatalf("403: err = %v, want ErrPublicTicketsDisabled", err)
	}

	noKey := core.NewEngine(core.Options{
		APIKey: "sdk_server_secret", BaseURL: srv.URL, Modules: []core.Module{bugreports.Module},
		IsNetworkEnabled: boolPtr(true), IsTrackingEnabled: boolPtr(false), DisableInternalErrorReporting: true,
	})
	if _, err := bugreports.For(noKey).SubmitPublicBug(context.Background(), bugreports.Bug{Title: "x"}); !errors.Is(err, bugreports.ErrNoClientKey) {
		t.Fatalf("no client key: err = %v, want ErrNoClientKey", err)
	}
	if _, err := bugreports.For(core.NewTestClient(bugreports.Module)).SubmitPublicBug(context.Background(), bugreports.Bug{Title: "x"}); !errors.Is(err, bugreports.ErrNetworkDisabled) {
		t.Fatalf("test engine: err = %v, want ErrNetworkDisabled", err)
	}
}

// ---- isolation: a module's app links no other module ----

// TestModuleIsolation lists the packages each tiny single-module program in
// testdata/isolation links and asserts no other module (nor the all-in-one
// barrel) is among them. Only experiments shares the rules evaluator.
func TestModuleIsolation(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not on PATH")
	}
	const root = "github.com/shipeasy-ai/sdk-go"
	for _, mod := range allModuleNames {
		t.Run(mod, func(t *testing.T) {
			out, err := exec.Command(goBin, "list", "-deps", "./testdata/isolation/"+mod).CombinedOutput()
			if err != nil {
				t.Fatalf("go list: %v\n%s", err, out)
			}
			deps := map[string]bool{}
			for _, p := range strings.Fields(string(out)) {
				deps[p] = true
			}
			if !deps[root+"/"+mod] || !deps[root+"/core"] {
				t.Fatalf("program must link its module and core; deps:\n%s", out)
			}
			if deps[root] {
				t.Errorf("links the all-in-one package %s", root)
			}
			for _, other := range allModuleNames {
				if other != mod && deps[root+"/"+other] {
					t.Errorf("links the %s module", other)
				}
			}
			rulesOK := mod == "flags" || mod == "experiments"
			if !rulesOK && deps[root+"/internal/rules"] {
				t.Errorf("links the rules evaluator, which only flags and experiments need")
			}
		})
	}
}
