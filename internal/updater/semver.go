package updater

import (
	"cmp"
	"fmt"
	"strings"
)

// SemVer represents a parsed Semantic Version 2.0.0 string.
type SemVer struct {
	Major      string
	Minor      string
	Patch      string
	PreRelease []string
}

// ParseVersion parses a semantic version such as "1.2.3", "v1.2.3-beta.1", or "1.0.0-dev".
func ParseVersion(raw string) (SemVer, error) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if s == "" {
		return SemVer{}, fmt.Errorf("版本号为空")
	}
	version, build, hasBuild := strings.Cut(s, "+")
	if hasBuild {
		for _, part := range strings.Split(build, ".") {
			if !validVersionIdentifier(part) {
				return SemVer{}, fmt.Errorf("无效语义化版本: %q", raw)
			}
		}
	}
	core, prerelease, hasPrerelease := strings.Cut(version, "-")
	var pre []string
	if hasPrerelease {
		pre = strings.Split(prerelease, ".")
		for _, part := range pre {
			if !validVersionIdentifier(part) || (numericVersionIdentifier(part) && hasLeadingZero(part)) {
				return SemVer{}, fmt.Errorf("无效预发布版本段: %q", raw)
			}
		}
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return SemVer{}, fmt.Errorf("无效语义化版本: %q", raw)
	}
	for _, part := range parts {
		if !numericVersionIdentifier(part) || hasLeadingZero(part) {
			return SemVer{}, fmt.Errorf("无效语义化版本: %q", raw)
		}
	}
	return SemVer{
		Major:      parts[0],
		Minor:      parts[1],
		Patch:      parts[2],
		PreRelease: pre,
	}, nil
}

func validVersionIdentifier(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-') {
			return false
		}
	}
	return s != ""
}

func numericVersionIdentifier(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

func hasLeadingZero(s string) bool {
	return len(s) > 1 && s[0] == '0'
}

// DefaultChannel selects the update channel for an installed version with no saved preference.
func DefaultChannel(version string) string {
	v, err := ParseVersion(version)
	if err == nil && len(v.PreRelease) != 0 {
		return ChannelBeta
	}
	return ChannelStable
}

func normalizeChannel(channel, version string) string {
	channel = strings.TrimSpace(channel)
	switch channel {
	case ChannelStable, ChannelBeta:
		return channel
	default:
		return DefaultChannel(version)
	}
}

// CompareVersions compares two semantic version strings, returning -1, 0, or +1.
func CompareVersions(a, b string) (int, error) {
	va, err := ParseVersion(a)
	if err != nil {
		return 0, err
	}
	vb, err := ParseVersion(b)
	if err != nil {
		return 0, err
	}
	return va.Compare(vb), nil
}

// Compare compares v with other according to SemVer 2.0.0 precedence rules.
func (v SemVer) Compare(other SemVer) int {
	if order := compareNumericIdentifiers(v.Major, other.Major); order != 0 {
		return order
	}
	if order := compareNumericIdentifiers(v.Minor, other.Minor); order != 0 {
		return order
	}
	if order := compareNumericIdentifiers(v.Patch, other.Patch); order != 0 {
		return order
	}
	if len(v.PreRelease) == 0 || len(other.PreRelease) == 0 {
		return cmp.Compare(len(other.PreRelease), len(v.PreRelease))
	}
	n := min(len(v.PreRelease), len(other.PreRelease))
	for i := 0; i < n; i++ {
		if c := comparePrePart(v.PreRelease[i], other.PreRelease[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(v.PreRelease), len(other.PreRelease))
}

func comparePrePart(a, b string) int {
	numericA, numericB := numericVersionIdentifier(a), numericVersionIdentifier(b)
	switch {
	case numericA && numericB:
		return compareNumericIdentifiers(a, b)
	case numericA:
		return -1
	case numericB:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func compareNumericIdentifiers(a, b string) int {
	if order := cmp.Compare(len(a), len(b)); order != 0 {
		return order
	}
	return strings.Compare(a, b)
}
