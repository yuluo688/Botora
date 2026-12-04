package updater

import (
	"fmt"
	"strconv"
	"strings"
)

// SemVer represents a parsed Semantic Version 2.0.0 string.
type SemVer struct {
	Major      int
	Minor      int
	Patch      int
	PreRelease []string
	Raw        string
}

// ParseVersion parses a semantic version such as "1.2.3", "v1.2.3-beta.1", or "1.0.0-dev".
func ParseVersion(raw string) (SemVer, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return SemVer{}, fmt.Errorf("版本号为空")
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	core := s
	var pre []string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		core = s[:idx]
		preRaw := s[idx+1:]
		if preRaw == "" {
			return SemVer{}, fmt.Errorf("无效预发布版本: %q", raw)
		}
		pre = strings.Split(preRaw, ".")
		for _, part := range pre {
			if part == "" {
				return SemVer{}, fmt.Errorf("无效预发布版本段: %q", raw)
			}
		}
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return SemVer{}, fmt.Errorf("无效语义化版本: %q", raw)
	}
	major, err := parseNonNegInt(parts[0])
	if err != nil {
		return SemVer{}, fmt.Errorf("无效主版本号 %q: %w", raw, err)
	}
	minor, err := parseNonNegInt(parts[1])
	if err != nil {
		return SemVer{}, fmt.Errorf("无效次版本号 %q: %w", raw, err)
	}
	patch, err := parseNonNegInt(parts[2])
	if err != nil {
		return SemVer{}, fmt.Errorf("无效修订版本号 %q: %w", raw, err)
	}
	return SemVer{
		Major:      major,
		Minor:      minor,
		Patch:      patch,
		PreRelease: pre,
		Raw:        strings.TrimSpace(raw),
	}, nil
}

func parseNonNegInt(s string) (int, error) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, fmt.Errorf("数字格式无效")
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("数字格式无效")
	}
	return n, nil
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
	if v.Major != other.Major {
		return cmpInt(v.Major, other.Major)
	}
	if v.Minor != other.Minor {
		return cmpInt(v.Minor, other.Minor)
	}
	if v.Patch != other.Patch {
		return cmpInt(v.Patch, other.Patch)
	}
	if len(v.PreRelease) == 0 && len(other.PreRelease) == 0 {
		return 0
	}
	if len(v.PreRelease) == 0 {
		return 1
	}
	if len(other.PreRelease) == 0 {
		return -1
	}
	n := min(len(v.PreRelease), len(other.PreRelease))
	for i := 0; i < n; i++ {
		if c := comparePrePart(v.PreRelease[i], other.PreRelease[i]); c != 0 {
			return c
		}
	}
	return cmpInt(len(v.PreRelease), len(other.PreRelease))
}

func comparePrePart(a, b string) int {
	na, errA := strconv.Atoi(a)
	nb, errB := strconv.Atoi(b)
	switch {
	case errA == nil && errB == nil:
		return cmpInt(na, nb)
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
