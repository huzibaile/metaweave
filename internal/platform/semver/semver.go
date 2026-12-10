// Package semver implements the minimal semantic version and version range
// rules required by package manifests (ADR-024): MAJOR.MINOR.PATCH with an
// optional prerelease, and conjunctive comparator ranges such as
// ">=1.2.0 <2.0.0". Ranges must have an upper bound, and stable ranges never
// match prerelease versions.
package semver

import (
	"fmt"
	"strconv"
	"strings"
)

// Version is a parsed semantic version.
type Version struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease string
}

// Parse parses a MAJOR.MINOR.PATCH[-prerelease] version string.
func Parse(s string) (Version, error) {
	var v Version
	rest := s
	if i := strings.IndexByte(rest, '-'); i >= 0 {
		v.Prerelease = rest[i+1:]
		rest = rest[:i]
		if v.Prerelease == "" {
			return v, fmt.Errorf("version %q: empty prerelease", s)
		}
	}
	if strings.Contains(rest, "+") {
		return v, fmt.Errorf("version %q: build metadata is not supported", s)
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return v, fmt.Errorf("version %q: expected MAJOR.MINOR.PATCH", s)
	}
	nums := make([]int, 3)
	for i, p := range parts {
		n, err := parseNumeric(p)
		if err != nil {
			return v, fmt.Errorf("version %q: %v", s, err)
		}
		nums[i] = n
	}
	v.Major, v.Minor, v.Patch = nums[0], nums[1], nums[2]
	return v, nil
}

// MustParse parses s and panics on error; intended for tests and constants.
func MustParse(s string) Version {
	v, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return v
}

// parseNumeric parses a numeric identifier without leading zeros.
func parseNumeric(s string) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("empty numeric component")
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, fmt.Errorf("component %q has a leading zero", s)
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("component %q is not numeric", s)
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("component %q out of range", s)
	}
	return n, nil
}

// String returns the canonical string form of v.
func (v Version) String() string {
	if v.Prerelease != "" {
		return fmt.Sprintf("%d.%d.%d-%s", v.Major, v.Minor, v.Patch, v.Prerelease)
	}
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// IsPrerelease reports whether v carries a prerelease suffix.
func (v Version) IsPrerelease() bool { return v.Prerelease != "" }

// Compare orders two versions per semver 2.0.0 precedence rules.
func Compare(a, b Version) int {
	if a.Major != b.Major {
		return cmpInt(a.Major, b.Major)
	}
	if a.Minor != b.Minor {
		return cmpInt(a.Minor, b.Minor)
	}
	if a.Patch != b.Patch {
		return cmpInt(a.Patch, b.Patch)
	}
	return comparePrerelease(a.Prerelease, b.Prerelease)
}

// comparePrerelease orders prerelease identifiers; a release sorts after any
// of its prereleases.
func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		ai, bi := as[i], bs[i]
		an, aErr := strconv.Atoi(ai)
		bn, bErr := strconv.Atoi(bi)
		switch {
		case aErr == nil && bErr == nil:
			if an != bn {
				return cmpInt(an, bn)
			}
		case aErr == nil:
			return -1 // numeric identifiers sort before alphanumeric
		case bErr == nil:
			return 1
		default:
			if ai != bi {
				return strings.Compare(ai, bi)
			}
		}
	}
	return cmpInt(len(as), len(bs))
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// comparator is one range atom such as ">=1.2.0".
type comparator struct {
	op string
	v  Version
}

// Range is a conjunction of comparators with a mandatory upper bound.
type Range struct {
	comparators []comparator
}

// ParseRange parses a space-separated conjunction of comparators.
// A bare version means exact equality. The range must contain at least one
// upper bound ("<" or "<="); use an exact version to pin a release.
func ParseRange(s string) (Range, error) {
	var r Range
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return r, fmt.Errorf("range is empty")
	}
	hasUpper := false
	for _, f := range fields {
		op := "="
		vs := f
		for _, prefix := range []string{">=", "<=", ">", "<", "="} {
			if strings.HasPrefix(f, prefix) {
				op = prefix
				vs = strings.TrimPrefix(f, prefix)
				break
			}
		}
		v, err := Parse(vs)
		if err != nil {
			return r, fmt.Errorf("range %q: %v", s, err)
		}
		if op == "<" || op == "<=" {
			hasUpper = true
		}
		r.comparators = append(r.comparators, comparator{op: op, v: v})
	}
	if !hasUpper {
		return r, fmt.Errorf("range %q must declare an upper bound", s)
	}
	return r, nil
}

// String returns the canonical range expression.
func (r Range) String() string {
	parts := make([]string, len(r.comparators))
	for i, c := range r.comparators {
		parts[i] = c.op + c.v.String()
	}
	return strings.Join(parts, " ")
}

// Match reports whether v satisfies every comparator. A prerelease version
// only matches when the range carries an exact comparator on the same
// release triple.
func (r Range) Match(v Version) bool {
	if v.IsPrerelease() && !r.matchesPrerelease(v) {
		return false
	}
	for _, c := range r.comparators {
		cmp := Compare(v, c.v)
		var ok bool
		switch c.op {
		case "=":
			ok = cmp == 0
		case ">":
			ok = cmp > 0
		case ">=":
			ok = cmp >= 0
		case "<":
			ok = cmp < 0
		case "<=":
			ok = cmp <= 0
		}
		if !ok {
			return false
		}
	}
	return true
}

// matchesPrerelease implements the prerelease carve-out: a prerelease only
// enters a range that names its exact release triple with "=".
func (r Range) matchesPrerelease(v Version) bool {
	for _, c := range r.comparators {
		if c.op == "=" && c.v.Major == v.Major && c.v.Minor == v.Minor &&
			c.v.Patch == v.Patch && c.v.Prerelease == v.Prerelease {
			return true
		}
	}
	return false
}
