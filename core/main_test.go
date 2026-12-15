package core

import (
	"os"
	"testing"
)

// TestMain forces the internal self-monitoring ingest key to the inert
// placeholder before any test runs (the baked-in key is a REAL production
// key; a recoverRead in a test must never POST to Shipeasy's own project) and
// declares the suite production-equivalent for egress (SHIPEASY_ENV), as the
// root package's TestMain does.
func TestMain(m *testing.M) {
	internalIngestKey = internalPlaceholderKey
	_ = os.Setenv("SHIPEASY_ENV", "production")
	os.Exit(m.Run())
}
