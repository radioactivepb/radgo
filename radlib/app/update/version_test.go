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
