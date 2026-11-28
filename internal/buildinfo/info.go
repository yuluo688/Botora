// Package buildinfo holds build-time version and release metadata injected via -ldflags.
package buildinfo

import "strings"

var (
	// Version is the semantic version string (without leading "v" for releases),
	// defaulting to "1.0.0-dev" for local source builds.
	Version = "1.0.0-dev"

	// Commit is the short Git commit SHA injected during release builds.
	Commit = "dev"

	// BuildTime is the UTC RFC3339 build timestamp injected during release builds.
	BuildTime = ""
)

// IsDev reports whether the current binary is a local/development build.
func IsDev() bool {
	v := strings.TrimSpace(Version)
	return v == "" || strings.HasSuffix(v, "-dev") || strings.Contains(v, "-dev.")
}

// Channel returns the default release channel implied by Version ("beta" for
// prereleases such as alpha/beta/rc, otherwise "stable").
func Channel() string {
	v := strings.TrimPrefix(strings.TrimSpace(Version), "v")
	if idx := strings.IndexByte(v, '-'); idx >= 0 && !IsDev() {
		return "beta"
	}
	return "stable"
}
