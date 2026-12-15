// Command experiments is an experiments-only app, built by TestModuleIsolation.
package main

import (
	"github.com/shipeasy-ai/sdk-go/core"
	"github.com/shipeasy-ai/sdk-go/experiments"
)

func main() {
	core.Configure(core.Options{Modules: []core.Module{experiments.Module}})
	_ = core.NewClient(map[string]any{"user_id": "u1"}).Universe("checkout").Assign()
}
