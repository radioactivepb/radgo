package toml

import (
	"strings"
	"testing"
)

// Issue #428: the doc says an integer decodes into a float type that
// holds it exactly, but a float32 target was checked for overflow only,
// so 16777217 became 16777216 with no error.
func TestIssue428IntToFloat32Exact(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want float32
		ok   bool
	}{
		{"0", 0, true},
		{"-5", -5, true},
		{"16777216", 16777216, true},
		{"-16777216", -16777216, true},
		{"16777218", 16777218, true},
		{"1099511627776", 1 << 40, true},
		{"16777217", 0, false},
		{"-16777217", 0, false},
		{"9007199254740992", 1 << 53, true},
		{"9007199254740993", 0, false},
	} {
		var v struct{ F float32 }
		err := Unmarshal([]byte("F = "+tc.in+"\n"), &v)
		switch {
		case tc.ok && (err != nil || v.F != tc.want):
			t.Errorf("%s: got %v, %v; want %v", tc.in, v.F, err, tc.want)
		case !tc.ok && (err == nil || !strings.Contains(err.Error(), "is not exact in float32")):
			t.Errorf("%s: got %v, err %v; want a not-exact error", tc.in, v.F, err)
		}
	}
	// float64 holds what float32 does not.
	var w struct{ F float64 }
	if err := Unmarshal([]byte("F = 16777217\n"), &w); err != nil || w.F != 16777217 {
		t.Errorf("float64: got %v, %v", w.F, err)
	}
}
