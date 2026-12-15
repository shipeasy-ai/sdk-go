// Package version holds the SDK's own version string.
//
// It is a constant rather than an embed of the repo-root VERSION file because
// Go can embed only files at or below the embedding package's directory, and
// only the root (barrel) package sits beside VERSION. The root package's
// version_test.go fails the build when the two disagree, so bump both.
package version

// SDK is the SDK's own version. Keep in sync with /VERSION.
const SDK = "0.31.0"
