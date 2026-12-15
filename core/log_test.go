package core

import "testing"

// TestLogLevelResolution covers the normalization rules directly.
func TestLogLevelResolution(t *testing.T) {
	cases := map[string]string{
		"":         LogLevelWarn,
		"nonsense": LogLevelWarn,
		"silent":   LogLevelSilent,
		"error":    LogLevelError,
		"warn":     LogLevelWarn,
		"info":     LogLevelInfo,
		"debug":    LogLevelDebug,
	}
	for in, want := range cases {
		if got := resolveLogLevel(in); got != want {
			t.Fatalf("resolveLogLevel(%q) = %q, want %q", in, got, want)
		}
	}
}
