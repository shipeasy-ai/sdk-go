// Command bugreports is a bugreports-only app, built by TestModuleIsolation.
package main

import (
	"context"

	"github.com/shipeasy-ai/sdk-go/bugreports"
	"github.com/shipeasy-ai/sdk-go/core"
)

func main() {
	core.Configure(core.Options{Modules: []core.Module{bugreports.Module}})
	_, _ = bugreports.SubmitPublicBug(context.Background(), bugreports.Bug{Title: "it broke"})
}
