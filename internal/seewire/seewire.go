// Package seewire is the see() wire format shared by the errors module and the
// SDK's internal self-reporting in core: the type:"error" /collect event, its
// builder, the extras sanitizer and the per-process spam limiter. It holds no
// fluent API — that is the errors module (github.com/shipeasy-ai/sdk-go/errors).
package seewire

import (
	"fmt"
	"math"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/shipeasy-ai/sdk-go/internal/version"
)

// Limits (mirror core.ts; kept in sync with the worker's /collect).
const (
	seeMaxMessage    = 500
	seeMaxStack      = 8000
	seeMaxSubject    = 200 // subject, outcome, error_type
	seeMaxExtraValue = 200
	seeMaxExtraKeys  = 20
	seeDedupWindowMs = 30_000
	seeMaxPerProcess = 25
	DefaultSubject   = "app"
	DefaultOutcome   = "hit an error"
)

func seeTruncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit]
}

// Violation is a non-exception problem. The Name is a stable fingerprint key —
// put variable data in Extras(), never in the name.
type Violation struct {
	Name string
}

// SeeViolation constructs a Violation value. Pass it to See(), or use the
// SeeViolation chain entrypoints, which build it for you.
func NewViolation(name string) Violation { return Violation{Name: name} }

// SanitizeExtras drops nil values, keeps only string/finite-number/bool,
// truncates string values to 200 chars, caps at 20 keys, and returns nil if
// nothing is kept. Map iteration order in Go is random, so the 20-key cap is
// non-deterministic about WHICH keys survive — acceptable, matching the spec's
// "cap at 20" intent.
func SanitizeExtras(extras map[string]any) map[string]any {
	if len(extras) == 0 {
		return nil
	}
	out := make(map[string]any)
	n := 0
	for k, v := range extras {
		if v == nil {
			continue
		}
		if n >= seeMaxExtraKeys {
			break
		}
		switch val := v.(type) {
		case bool:
			out[k] = val
		case string:
			out[k] = seeTruncate(val, seeMaxExtraValue)
		case int:
			out[k] = val
		case int8:
			out[k] = val
		case int16:
			out[k] = val
		case int32:
			out[k] = val
		case int64:
			out[k] = val
		case uint:
			out[k] = val
		case uint8:
			out[k] = val
		case uint16:
			out[k] = val
		case uint32:
			out[k] = val
		case uint64:
			out[k] = val
		case float32:
			f := float64(val)
			if math.IsInf(f, 0) || math.IsNaN(f) {
				continue
			}
			out[k] = val
		case float64:
			if math.IsInf(val, 0) || math.IsNaN(val) {
				continue
			}
			out[k] = val
		default:
			continue // drop anything else (slices, maps, structs, ...)
		}
		n++
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Event is the type:"error" event accepted by POST /collect. JSON keys match
// the TS/Python wire shape exactly.
type Event struct {
	Type       string         `json:"type"`
	Kind       string         `json:"kind"`
	ErrorType  string         `json:"error_type"`
	Message    string         `json:"message"`
	Stack      string         `json:"stack,omitempty"`
	Subject    string         `json:"subject"`
	Outcome    string         `json:"outcome"`
	Extras     map[string]any `json:"extras,omitempty"`
	Side       string         `json:"side"`
	Env        string         `json:"env,omitempty"`
	SDKVersion string         `json:"sdk_version"`
	TS         int64          `json:"ts"`
	// CorrelationID is the browser SDK's per-request X-SE-Correlation token;
	// ingest joins the browser's report and this one on it. Omitted when absent.
	CorrelationID string `json:"correlation_id,omitempty"`
}

// Build constructs the wire event from a finalized chain. For a Go error
// the error_type is the concrete type name (via %T) and a stack is captured via
// runtime/debug.Stack(). For a Violation, kind="violation" and no stack.
func Build(problem any, subject, outcome string, extras map[string]any, env string) Event {
	var errorType, message, stack, kind string

	switch p := problem.(type) {
	case Violation:
		errorType = p.Name
		message = p.Name
		kind = "violation"
	case *Violation:
		errorType = p.Name
		message = p.Name
		kind = "violation"
	case error:
		errorType = strings.TrimPrefix(fmt.Sprintf("%T", p), "*")
		if errorType == "" {
			errorType = "error"
		}
		message = p.Error()
		if message == "" {
			message = errorType
		}
		stack = strings.TrimSpace(string(debug.Stack()))
		kind = "caught"
	case string:
		errorType = "error"
		message = p
		kind = "caught"
	default:
		errorType = "error"
		message = fmt.Sprintf("%v", p)
		kind = "caught"
	}

	ev := Event{
		Type:       "error",
		Kind:       kind,
		ErrorType:  seeTruncate(errorType, seeMaxSubject),
		Message:    seeTruncate(message, seeMaxMessage),
		Subject:    seeTruncate(subject, seeMaxSubject),
		Outcome:    seeTruncate(outcome, seeMaxSubject),
		Side:       "server",
		Env:        env,
		SDKVersion: version.SDK,
		TS:         time.Now().UnixMilli(),
	}
	if stack != "" {
		ev.Stack = seeTruncate(stack, seeMaxStack)
	}
	if clean := SanitizeExtras(extras); clean != nil {
		ev.Extras = clean
	}
	return ev
}

// ---- Spam limiter (mirror SeeLimiter) ----

func seeTopStackLine(stack string) string {
	if stack == "" {
		return ""
	}
	for _, line := range strings.Split(stack, "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "at ") || strings.Contains(s, ".go:") || strings.Contains(s, "line ") {
			if len(s) > 200 {
				return s[:200]
			}
			return s
		}
	}
	return ""
}

// Limiter is a per-process spam guard: identical events within a 30s window
// collapse to one send, and a hard cap bounds total sends. Thread-safe.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window int64
	last   map[string]int64
	sent   int
}

func NewLimiter() *Limiter {
	return &Limiter{
		max:    seeMaxPerProcess,
		window: seeDedupWindowMs,
		last:   map[string]int64{},
	}
}

func (l *Limiter) ShouldSend(ev Event) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent >= l.max {
		return false
	}
	msg := ev.Message
	if len(msg) > 200 {
		msg = msg[:200]
	}
	key := strings.Join([]string{ev.Kind, ev.ErrorType, msg, seeTopStackLine(ev.Stack)}, "|")
	now := time.Now().UnixMilli()
	if prev, ok := l.last[key]; ok && now-prev < l.window {
		return false
	}
	l.last[key] = now
	l.sent++
	return true
}

// Same shape the collector accepts; anything else is dropped, never sent.
var correlationRx = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// CleanCorrelationID returns the trimmed X-SE-Correlation token when it is
// well-formed, else "".
func CleanCorrelationID(v string) string {
	v = strings.TrimSpace(v)
	if correlationRx.MatchString(v) {
		return v
	}
	return ""
}
