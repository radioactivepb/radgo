package update

import "testing"

func TestCompare(t *testing.T) {
	// Each list is in increasing order (semver.org's precedence example
	// first).
	orders := [][]string{
		{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0"},
		{"0.9", "v1.0", "1.0.1", "1.2", "1.10", "2"},
		{"2024.9", "2024.10", "2025.1.3"},
	}
	for _, o := range orders {
		for i := range o {
			for j := range o {
				want := 0
				if i < j {
					want = -1
				} else if i > j {
					want = 1
				}
				if got := Compare(o[i], o[j]); got != want {
					t.Errorf("Compare(%q, %q) = %d, want %d", o[i], o[j], got, want)
				}
			}
		}
	}
	eq := [][2]string{{"1.2", "1.2.0"}, {"v1.2.3", "1.2.3"}, {"1.2.3+build.5", "1.2.3"}}
	for _, p := range eq {
		if Compare(p[0], p[1]) != 0 {
			t.Errorf("%q != %q", p[0], p[1])
		}
	}
}

// A build between tags comes after the tag it names, as git describe
// writes it, not before it as a pre-release would.
func TestCompareDescribe(t *testing.T) {
	orders := [][]string{
		{"1.1.9", "1.2.0-rc.1", "1.2.0-rc.1-3-g1a2b3c4", "1.2.0-rc.2", "1.2.0", "1.2.0-dirty", "1.2.0-7-g1a2b3c4", "1.2.0-7-g1a2b3c4-dirty", "v1.2.0-12-g0000abc", "1.2.1-rc.1", "1.2.1"},
		{"0.0.0-1a2b3c4", "0.0.0-1a2b3c4-dirty", "0.0.1"},
		// Not a git describe suffix: still a pre-release.
		{"1.0.0-1-gamma", "1.0.0"},
		{"1.0.0-rc-dirty.1", "1.0.0"},
	}
	for _, o := range orders {
		for i := range o {
			for j := range o {
				want := 0
				if i < j {
					want = -1
				} else if i > j {
					want = 1
				}
				if got := Compare(o[i], o[j]); got != want {
					t.Errorf("Compare(%q, %q) = %d, want %d", o[i], o[j], got, want)
				}
			}
		}
	}
	// git describe --long on the tag itself.
	if Compare("1.2.0-0-g1a2b3c4", "1.2.0") != 0 {
		t.Error("0 commits after the tag is the tag")
	}
}
