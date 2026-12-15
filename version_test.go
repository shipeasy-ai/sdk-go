package shipeasy_test

import (
	_ "embed"
	"strings"
	"testing"

	"github.com/shipeasy-ai/sdk-go/internal/version"
)

//go:embed VERSION
var versionFile string

// internal/version.SDK is what every event reports as sdk_version; it must
// match the VERSION file the publish workflow tags from.
func TestVersionConstMatchesVersionFile(t *testing.T) {
	if want := strings.TrimSpace(versionFile); version.SDK != want {
		t.Fatalf("internal/version.SDK = %q, VERSION = %q — bump both", version.SDK, want)
	}
}
