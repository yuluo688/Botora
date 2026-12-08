// Package buildinfo holds build-time version and release metadata injected via -ldflags.
package buildinfo

var (
	// Version is the semantic version string (without leading "v" for releases),
	// defaulting to "0.9.0-dev" for local source builds.
	Version = "0.9.0-dev"

	// Commit is the short Git commit SHA injected during release builds.
	Commit = "dev"

	// BuildTime is the UTC RFC3339 build timestamp injected during release builds.
	BuildTime = ""
)
