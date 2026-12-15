package core

import "log"

// Log levels for Options.LogLevel, ordered silent < error < warn < info <
// debug. A message at level L is emitted iff the configured level is >= L.
// Empty or unknown values resolve to the default, "warn".
const (
	LogLevelSilent = "silent"
	LogLevelError  = "error"
	LogLevelWarn   = "warn"
	LogLevelInfo   = "info"
	LogLevelDebug  = "debug"

	defaultLogLevel = LogLevelWarn
)

// logRank maps a log level to its numeric verbosity. Higher = noisier.
var logRank = map[string]int{
	LogLevelSilent: 0,
	LogLevelError:  1,
	LogLevelWarn:   2,
	LogLevelInfo:   3,
	LogLevelDebug:  4,
}

// resolveLogLevel normalizes an Options.LogLevel value: empty or unknown → the
// default ("warn").
func resolveLogLevel(level string) string {
	if _, ok := logRank[level]; ok {
		return level
	}
	return defaultLogLevel
}

// logf emits a "[shipeasy] "-prefixed message via the standard logger only when
// the message's level is at or below the engine's configured verbosity. It is
// the single leveled gate every production log call site funnels through so the
// LogLevel option can silence network/decode chatter.
func (c *Engine) logf(level, format string, args ...any) {
	if logRank[level] <= logRank[c.logLevel] {
		log.Printf("[shipeasy] "+format, args...)
	}
}

// pkgDefaultLogLevel backs pkgLogf, the leveled logger for package-level call
// sites that run before any Engine exists. It defaults to "warn", matching the
// engine default.
var pkgDefaultLogLevel = defaultLogLevel

// pkgLogf is the engine-less analog of Engine.logf for package-level call sites
// that fire before an Engine is available.
func pkgLogf(level, format string, args ...any) {
	if logRank[level] <= logRank[pkgDefaultLogLevel] {
		log.Printf("[shipeasy] "+format, args...)
	}
}

// Logf is the engine-less leveled logger, for modules' package-level helpers
// that run before any engine exists (e.g. see() before Configure).
func Logf(level, format string, args ...any) { pkgLogf(level, format, args...) }
