package semver

import (
	"fmt"
	"testing"
)

func TestParseValid(t *testing.T) {
	cases := map[string]Version{
		"0.1.0":      {0, 1, 0, ""},
		"1.2.3":      {1, 2, 3, ""},
		"10.20.30":   {10, 20, 30, ""},
		"1.0.0-rc.1": {1, 0, 0, "rc.1"},
	}
	for in, want := range cases {
		got, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		if got != want {
			t.Fatalf("Parse(%q) = %+v, want %+v", in, got, want)
		}
		if got.String() != in {
			t.Fatalf("String round trip: %q -> %q", in, got.String())
		}
	}
}

func TestParseInvalid(t *testing.T) {
	for _, in := range []string{"", "1", "1.2", "1.2.3.4", "01.2.3", "1.2.x", "1.2.3-", "1.2.3+build", "v1.2.3", "-1.2.3", "1..3"} {
		if _, err := Parse(in); err == nil {
			t.Fatalf("Parse(%q) succeeded, want error", in)
		}
	}
}

func TestCompare(t *testing.T) {
	ordered := []string{"0.9.9", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.2.0", "1.10.0", "2.0.0"}
	for i := 0; i < len(ordered); i++ {
		for j := 0; j < len(ordered); j++ {
			a, b := MustParse(ordered[i]), MustParse(ordered[j])
			want := cmpIntForTest(i, j)
			if got := Compare(a, b); got != want {
				t.Fatalf("Compare(%s, %s) = %d, want %d", a, b, got, want)
			}
		}
	}
}

func cmpIntForTest(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func TestParseRangeValid(t *testing.T) {
	cases := []string{">=0.1.0 <0.2.0", "=1.2.3 <2.0.0", "1.2.3 <2.0.0", ">1.0.0 <=2.0.0"}
	for _, in := range cases {
		if _, err := ParseRange(in); err != nil {
			t.Fatalf("ParseRange(%q): %v", in, err)
		}
	}
}

func TestParseRangeRequiresUpperBound(t *testing.T) {
	for _, in := range []string{"", ">=1.0.0", ">1.0.0", "1.2.3", "=1.2.3"} {
		if _, err := ParseRange(in); err == nil {
			t.Fatalf("ParseRange(%q) succeeded, want upper bound error", in)
		}
	}
}

func TestRangeMatch(t *testing.T) {
	r := mustRange(t, ">=0.1.0 <0.2.0")
	for _, tc := range []struct {
		version string
		want    bool
	}{
		{"0.1.0", true},
		{"0.1.5", true},
		{"0.2.0", false},
		{"0.0.9", false},
		{"0.1.0-rc.1", false}, // prerelease excluded from stable range
	} {
		if got := r.Match(MustParse(tc.version)); got != tc.want {
			t.Fatalf("range %s match %s = %v, want %v", r, tc.version, got, tc.want)
		}
	}
}

func TestRangeMatchExactPrerelease(t *testing.T) {
	r := mustRange(t, "=1.0.0-rc.1 <2.0.0")
	if !r.Match(MustParse("1.0.0-rc.1")) {
		t.Fatal("exact prerelease should match")
	}
	if r.Match(MustParse("1.0.0-rc.2")) {
		t.Fatal("different prerelease must not match")
	}
}

func TestRangeMatchConjunction(t *testing.T) {
	r := mustRange(t, ">1.0.0 <=2.0.0")
	for v, want := range map[string]bool{"1.0.0": false, "1.5.0": true, "2.0.0": true, "2.0.1": false} {
		if got := r.Match(MustParse(v)); got != want {
			t.Fatalf("range %s match %s = %v, want %v", r, v, got, want)
		}
	}
}

// TestCompareIsTotalOrder spot-checks transitivity over a version grid.
func TestCompareIsTotalOrder(t *testing.T) {
	versions := []Version{}
	for _, s := range []string{"0.1.0", "0.1.1", "0.2.0", "1.0.0", "1.0.0-a", "1.0.0-a.1", "1.0.0-b"} {
		versions = append(versions, MustParse(s))
	}
	for _, a := range versions {
		for _, b := range versions {
			for _, c := range versions {
				if Compare(a, b) < 0 && Compare(b, c) < 0 && Compare(a, c) >= 0 {
					t.Fatal(fmt.Sprintf("transitivity violated: %s < %s < %s but !(%s < %s)", a, b, c, a, c))
				}
				if Compare(a, b) != -Compare(b, a) {
					t.Fatal(fmt.Sprintf("antisymmetry violated: %s vs %s", a, b))
				}
			}
		}
	}
}

func mustRange(t *testing.T, s string) Range {
	t.Helper()
	r, err := ParseRange(s)
	if err != nil {
		t.Fatalf("ParseRange(%q): %v", s, err)
	}
	return r
}
