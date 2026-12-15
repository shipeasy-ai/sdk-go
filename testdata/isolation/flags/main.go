// Command flags is a flags-only app, built by TestModuleIsolation.
package main

import (
	"github.com/shipeasy-ai/sdk-go/core"
	"github.com/shipeasy-ai/sdk-go/flags"
)

func main() {
	core.Configure(core.Options{Modules: []core.Module{flags.Module}})
	_ = core.NewClient(map[string]any{"user_id": "u1"}).GetFlag("new_checkout")
}
