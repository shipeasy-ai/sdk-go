// Package bugreports is the Shipeasy bug-reports module: public bug and
// feature-request intake onto your project's ops queue, authenticated with the
// PUBLIC client key (Options.ClientKey, scope tickets:public_create).
//
//	core.Configure(core.Options{
//	    ClientKey: os.Getenv("SHIPEASY_CLIENT_KEY"),
//	    Modules:   []core.Module{bugreports.Module},
//	})
//	t, err := bugreports.SubmitPublicBug(ctx, bugreports.Bug{Title: "Checkout 500s on Safari"})
//
// It posts to the same public intake endpoints as the optional Admin API
// client's CreatePublicBug / CreatePublicFeatureRequest (POST /ops/bug and
// /ops/feature-request on the edge), with the standard library only — the
// admin module is a separate Go module and stays out of your build. Reach for
// it when you need the full generated request model.
//
// The module fetches nothing; it posts only when you submit.
package bugreports

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/shipeasy-ai/sdk-go/core"
)

// Module is the bug-reports module descriptor for Options.Modules.
var Module core.Module = module{}

type module struct{}

func (module) Name() string { return "bugreports" }

func (module) Start(rt *core.Runtime) any { return &instance{rt: rt} }

type instance struct{ rt *core.Runtime }

var (
	// ErrNotConfigured is returned when the bugreports module is not in
	// Options.Modules (one warning is logged too).
	ErrNotConfigured = errors.New("shipeasy: the bugreports module is not configured")
	// ErrNoClientKey is returned when no public client key is configured.
	ErrNoClientKey = errors.New("shipeasy: public intake needs Options.ClientKey (an sdk_client_… key with tickets:public_create)")
	// ErrNetworkDisabled is returned when the SDK's network switch is off
	// (test / offline engines, or the non-production default).
	ErrNetworkDisabled = errors.New("shipeasy: network is disabled — nothing was filed")
	// ErrPublicTicketsDisabled is returned on a 403: the project has not
	// enabled public ticket creation, or the key lacks tickets:public_create.
	ErrPublicTicketsDisabled = errors.New("shipeasy: public ticket creation is not enabled for this project")
)

// Scope is the one user or account of yours a report is for. Triage can then
// limit the change to them, behind a feature flag Shipeasy creates.
type Scope struct {
	// Attr is the user attribute that identifies the scope ("org_id", …), under
	// the name you evaluate flags with. Empty means "user_id": one end user.
	Attr string `json:"attr,omitempty"`
	// Value is that attribute's value. Required.
	Value string `json:"value"`
	// Label is the name to show on the ticket; empty shows Value.
	Label string `json:"label,omitempty"`
}

// Bug is a public bug report. Only Title is required.
type Bug struct {
	Title            string `json:"title"`
	StepsToReproduce string `json:"stepsToReproduce,omitempty"`
	ActualResult     string `json:"actualResult,omitempty"`
	ExpectedResult   string `json:"expectedResult,omitempty"`
	// Priority is one of "nice_to_have", "medium", "high", "critical".
	Priority string `json:"priority,omitempty"`
	// Tags are matched case-insensitively to the project's existing tags (≤50,
	// each ≤64 chars); a name with no match creates a new tag.
	Tags          []string       `json:"tags,omitempty"`
	ReporterEmail string         `json:"reporterEmail,omitempty"`
	PageURL       string         `json:"pageUrl,omitempty"`
	UserAgent     string         `json:"userAgent,omitempty"`
	Context       map[string]any `json:"context,omitempty"`
	// User is the reporter's attribute map (the same map you evaluate flags
	// with). Shipeasy snapshots the flags, kill switches and experiments they
	// had on onto the ticket.
	User map[string]any `json:"user,omitempty"`
	// Scope names the one customer the bug is for; nil means everyone.
	Scope *Scope `json:"scope,omitempty"`
	// DedupKey makes a repeat re-trigger the open ticket instead of filing again.
	DedupKey string `json:"dedupKey,omitempty"`
}

// FeatureRequest is a public feature request. Only Title is required.
type FeatureRequest struct {
	Title         string         `json:"title"`
	Description   string         `json:"description,omitempty"`
	UseCase       string         `json:"useCase,omitempty"`
	Priority      string         `json:"priority,omitempty"`
	Tags          []string       `json:"tags,omitempty"`
	ReporterEmail string         `json:"reporterEmail,omitempty"`
	PageURL       string         `json:"pageUrl,omitempty"`
	UserAgent     string         `json:"userAgent,omitempty"`
	Context       map[string]any `json:"context,omitempty"`
	User          map[string]any `json:"user,omitempty"`
	// Scope names the one customer the request is for; nil means everyone.
	Scope    *Scope `json:"scope,omitempty"`
	DedupKey string `json:"dedupKey,omitempty"`
}

// Ticket is the filed (or deduped-to) ticket.
type Ticket struct {
	ID     string `json:"id,omitempty"`
	Number int    `json:"number"`
	// Deduped is true when an open ticket already tracked this report.
	Deduped bool `json:"deduped,omitempty"`
	// Updated is true when a DedupKey repeat refreshed the open ticket.
	Updated bool `json:"updated,omitempty"`
}

// Reporter is the intake bound to one engine. For callers that manage an
// engine explicitly; application code uses the package-level functions.
type Reporter struct {
	e    *core.Engine
	inst *instance
}

// For returns the intake bound to engine e.
func For(e *core.Engine) *Reporter {
	r := &Reporter{e: e}
	if e != nil {
		r.inst, _ = core.RuntimeOf(e).Instance("bugreports").(*instance)
	}
	return r
}

// SubmitPublicBug files a bug onto the project's ops queue. Items are filed
// as pending_approval and dedupe on title (HTTP 200, Deduped: true).
func (r *Reporter) SubmitPublicBug(ctx context.Context, bug Bug) (*Ticket, error) {
	if r.inst == nil {
		r.warn("SubmitPublicBug")
		return nil, ErrNotConfigured
	}
	return r.inst.post(ctx, "/ops/bug", bug)
}

// SubmitPublicFeature files a feature request onto the project's ops queue.
func (r *Reporter) SubmitPublicFeature(ctx context.Context, fr FeatureRequest) (*Ticket, error) {
	if r.inst == nil {
		r.warn("SubmitPublicFeature")
		return nil, ErrNotConfigured
	}
	return r.inst.post(ctx, "/ops/feature-request", fr)
}

func (r *Reporter) warn(api string) {
	if r.e != nil {
		core.RuntimeOf(r.e).WarnMissing("bugreports", api)
	}
}

func (x *instance) post(ctx context.Context, path string, payload any) (*Ticket, error) {
	if x.rt.LocalMode() {
		return nil, ErrNetworkDisabled
	}
	key := x.rt.ClientKey("")
	if key == "" {
		return nil, ErrNoClientKey
	}
	if ctx == nil {
		ctx = context.Background()
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, x.rt.BaseURL()+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-SDK-Key", key)
	res, err := x.rt.HTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode == http.StatusForbidden {
		return nil, ErrPublicTicketsDisabled
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			return nil, fmt.Errorf("shipeasy: POST %s: %d %s", path, res.StatusCode, e.Error)
		}
		return nil, fmt.Errorf("shipeasy: POST %s: %d", path, res.StatusCode)
	}
	var t Ticket
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, fmt.Errorf("shipeasy: decode %s response: %w", path, err)
	}
	return &t, nil
}

// SubmitPublicBug files a bug with the configured engine — call Configure first.
func SubmitPublicBug(ctx context.Context, bug Bug) (*Ticket, error) {
	return For(core.RequireConfigured("SubmitPublicBug")).SubmitPublicBug(ctx, bug)
}

// SubmitPublicFeature files a feature request with the configured engine.
func SubmitPublicFeature(ctx context.Context, fr FeatureRequest) (*Ticket, error) {
	return For(core.RequireConfigured("SubmitPublicFeature")).SubmitPublicFeature(ctx, fr)
}
