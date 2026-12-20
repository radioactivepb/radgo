package a11y

import "testing"

func TestParseForce(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"1", true}, {"t", true}, {"T", true}, {"true", true}, {"TRUE", true}, {"True", true},
		{"0", false}, {"f", false}, {"F", false}, {"false", false}, {"FALSE", false}, {"False", false},
		{"", false}, {"yes", false}, {"on", false}, {"2", false}, {" 1", false}, {"1 ", false}, {"tRuE", false},
	} {
		if got := parseForce(tc.in); got != tc.want {
			t.Errorf("parseForce(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestForcedActiveEnv(t *testing.T) {
	for in, want := range map[string]bool{"1": true, "true": true, "0": false, "": false, "junk": false} {
		t.Setenv(envName, in)
		if got := forcedActive(); got != want {
			t.Errorf("RADUI_A11Y=%q: forcedActive() = %v, want %v", in, got, want)
		}
	}
}
