// Command i18n is an i18n-only app, built by TestModuleIsolation.
package main

import (
	"github.com/shipeasy-ai/sdk-go/core"
	"github.com/shipeasy-ai/sdk-go/i18n"
)

func main() {
	core.Configure(core.Options{Modules: []core.Module{i18n.Module}})
	_ = i18n.T("app.title", nil)
}
