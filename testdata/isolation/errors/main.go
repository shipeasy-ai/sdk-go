// Command errors is an errors-only app, built by TestModuleIsolation.
package main

import (
	"errors"

	"github.com/shipeasy-ai/sdk-go/core"
	seerrors "github.com/shipeasy-ai/sdk-go/errors"
)

func main() {
	core.Configure(core.Options{Modules: []core.Module{seerrors.Module}})
	seerrors.See(errors.New("boom")).CausesThe("checkout").To("fail")
}
