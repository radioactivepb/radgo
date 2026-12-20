package yaml

import (
	"strings"
	"testing"
)

// Issue #428 (found in encoding/toml; the same doc promise and the same
// gap here): an integer decodes into a float type only if the type holds
// it exactly. float32 was checked for overflow only, and integers above
// the int64 range were not checked at all.
func TestIssue428IntToFloatExact(t *testing.T) {
	for _, tc := range []struct {
		in string
		ok bool
	}{
		{"16777216", true},
		{"-16777216", true},
		{"16777218", true},
		{"16777217", false},
		{"-16777217", false},
		{"9223372036854775808", true},  // 2^63, above int64
		{"9223372036854775809", false}, // not exact in any float
		{"18446744073709551615", false},
	} {
		var v struct{ F float32 }
		err := Unmarshal([]byte("F: "+tc.in+"\n"), &v)
		if tc.ok && err != nil || !tc.ok && (err == nil || !strings.Contains(err.Error(), "is not exact in float32")) {
			t.Errorf("float32 %s: got %v, err %v; want ok=%v", tc.in, v.F, err, tc.ok)
		}
	}
	for _, tc := range []struct {
		in string
		ok bool
	}{
		{"16777217", true},
		{"9007199254740992", true},
		{"9007199254740993", false},
		{"9223372036854775807", false},
		{"18446744073709551615", false},
		{"18446744073709549568", true}, // 2^64 - 2048
	} {
		var v struct{ F float64 }
		err := Unmarshal([]byte("F: "+tc.in+"\n"), &v)
		if tc.ok && err != nil || !tc.ok && (err == nil || !strings.Contains(err.Error(), "is not exact in float64")) {
			t.Errorf("float64 %s: got %v, err %v; want ok=%v", tc.in, v.F, err, tc.ok)
		}
	}
}
