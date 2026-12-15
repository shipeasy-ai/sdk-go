// Command events is an events-only app, built by TestModuleIsolation.
package main

import (
	"github.com/shipeasy-ai/sdk-go/core"
	"github.com/shipeasy-ai/sdk-go/events"
)

func main() {
	core.Configure(core.Options{Modules: []core.Module{events.Module}})
	core.NewClient(map[string]any{"user_id": "u1"}).Track("purchase", nil)
}
