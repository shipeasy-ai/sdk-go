// Package events is the Shipeasy events module: Track() for conversion and
// metric events, sent to /collect.
//
// List Module in the one configure call; track through the core Client:
//
//	core.Configure(core.Options{
//	    APIKey:  os.Getenv("SHIPEASY_SERVER_KEY"),
//	    Modules: []core.Module{events.Module},
//	})
//	core.NewClient(core.User{"user_id": "u_1"}).Track("purchase", map[string]any{"amount": 42})
//
// The module fetches nothing; it posts to /collect only when you track.
package events

import (
	"encoding/json"
	"time"

	"github.com/shipeasy-ai/sdk-go/core"
)

// Module is the events module descriptor for Options.Modules.
var Module core.Module = module{}

type module struct{}

func (module) Name() string { return "events" }

func (module) Start(rt *core.Runtime) any { return &instance{rt: rt} }

type instance struct{ rt *core.Runtime }

// Track fire-and-forgets one metric event for userID. Properties named in
// Options.PrivateAttributes are stripped first. A no-op in local mode.
func (ev *instance) Track(userID, eventName string, properties map[string]any) {
	if ev.rt.LocalMode() {
		return
	}
	event := map[string]any{
		"type":       "metric",
		"event_name": eventName,
		"user_id":    userID,
		"ts":         time.Now().UnixMilli(),
	}
	if safe := ev.rt.StripPrivate(properties); len(safe) > 0 {
		event["properties"] = safe
	}
	body, err := json.Marshal(map[string]any{"events": []any{event}})
	if err != nil {
		return
	}
	ev.rt.PostCollect(body, "track")
}
