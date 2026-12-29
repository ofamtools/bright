package upgradehooks

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
)

// Semver represents a parsed semantic version (vMAJOR.MINOR.PATCH[-PRERELEASE]).
type Semver struct {
	Major, Minor, Patch int
	Pre                 string
}

// String formats v in canonical vMAJOR.MINOR.PATCH[-PRERELEASE] form.
func (v Semver) String() string {
	base := fmt.Sprintf("v%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre != "" {
		return base + "-" + v.Pre
	}
	return base
}

// ParseSemver parses a semantic version such as "v0.3.228", "0.3.228", or "v0.3.228-rc.1".
func ParseSemver(raw string) (Semver, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "dev") {
		return Semver{}, false
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var pre string
	if i := strings.IndexByte(s, '-'); i >= 0 {
		pre, s = s[i+1:], s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Semver{}, false
	}
	maj, ok1 := parseNonNegInt(parts[0])
	min, ok2 := parseNonNegInt(parts[1])
	pat, ok3 := parseNonNegInt(parts[2])
	if !ok1 || !ok2 || !ok3 {
		return Semver{}, false
	}
	return Semver{Major: maj, Minor: min, Patch: pat, Pre: pre}, true
}

// ParseHookFilename extracts a leading vMAJOR.MINOR.PATCH tag from filenames such as
// "v0.3.228.sh" or "v0.3.228-sync-pipelines.sh". Trailing slugs are descriptive, not prereleases.
func ParseHookFilename(name string) (Semver, bool) {
	if len(name) < 6 || (name[0] != 'v' && name[0] != 'V') {
		return Semver{}, false
	}
	majStr, rest, ok1 := cutDigits(name[1:])
	if !ok1 || !strings.HasPrefix(rest, ".") {
		return Semver{}, false
	}
	minStr, rest, ok2 := cutDigits(rest[1:])
	if !ok2 || !strings.HasPrefix(rest, ".") {
		return Semver{}, false
	}
	patStr, rest, ok3 := cutDigits(rest[1:])
	if !ok3 || (rest != "" && rest[0] != '.' && rest[0] != '-' && rest[0] != '_') {
		return Semver{}, false
	}
	maj, ok1 := parseNonNegInt(majStr)
	min, ok2 := parseNonNegInt(minStr)
	pat, ok3 := parseNonNegInt(patStr)
	if !ok1 || !ok2 || !ok3 {
		return Semver{}, false
	}
	return Semver{Major: maj, Minor: min, Patch: pat}, true
}

// Compare orders a and b under SemVer 2.0 rules (-1, 0, +1).
func Compare(a, b Semver) int {
	if c := cmp.Or(cmp.Compare(a.Major, b.Major), cmp.Compare(a.Minor, b.Minor), cmp.Compare(a.Patch, b.Patch)); c != 0 {
		return c
	}
	if a.Pre == b.Pre {
		return 0
	}
	if a.Pre == "" {
		return 1
	}
	if b.Pre == "" {
		return -1
	}
	ap, bp := strings.Split(a.Pre, "."), strings.Split(b.Pre, ".")
	for i := 0; i < len(ap) && i < len(bp); i++ {
		if ap[i] == bp[i] {
			continue
		}
		ai, aErr := strconv.Atoi(ap[i])
		bi, bErr := strconv.Atoi(bp[i])
		switch {
		case aErr == nil && bErr == nil:
			return cmp.Compare(ai, bi)
		case aErr == nil:
			return -1
		case bErr == nil:
			return 1
		default:
			return cmp.Compare(ap[i], bp[i])
		}
	}
	return cmp.Compare(len(ap), len(bp))
}

func cutDigits(s string) (string, string, bool) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i], s[i:], i > 0
}

func parseNonNegInt(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, s != "" && err == nil && n >= 0
}
