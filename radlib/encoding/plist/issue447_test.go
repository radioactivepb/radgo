package plist

import (
	"math"
	"testing"
)

// TestIssue447FloatRange checks that a real that would be +Inf in a
// float32, or an integer a float type cannot hold exactly, is an error
// instead of a silent change, and that values that fit still decode.
func TestIssue447FloatRange(t *testing.T) {
	doc := func(v string) []byte {
		return []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0">` + v + `</plist>`)
	}
	var f32 float32
	var f64 float64
	for _, tc := range []struct {
		src string
		v   any
	}{
		{"<real>1e300</real>", &f32},
		{"<real>-1e39</real>", &f32},
		{"<integer>9007199254740993</integer>", &f64},
		{"<integer>9223372036854775807</integer>", &f64},
		{"<integer>16777217</integer>", &f32},
	} {
		if _, err := Unmarshal(doc(tc.src), tc.v); err == nil {
			t.Errorf("%s into %T: no error (f32 %v, f64 %v)", tc.src, tc.v, f32, f64)
		}
	}
	for _, tc := range []struct {
		src  string
		v    any
		want float64
	}{
		{"<real>3.4028235e+38</real>", &f32, math.MaxFloat32},
		{"<real>inf</real>", &f32, math.Inf(1)},
		{"<real>0.1</real>", &f32, float64(float32(0.1))},
		{"<real>1e300</real>", &f64, 1e300},
		{"<integer>16777216</integer>", &f32, 16777216},
		{"<integer>9007199254740992</integer>", &f64, 9007199254740992},
		{"<integer>-9223372036854775808</integer>", &f64, -9223372036854775808},
	} {
		if _, err := Unmarshal(doc(tc.src), tc.v); err != nil {
			t.Errorf("%s into %T: %v", tc.src, tc.v, err)
			continue
		}
		got := f64
		if _, ok := tc.v.(*float32); ok {
			got = float64(f32)
		}
		if got != tc.want {
			t.Errorf("%s into %T = %v, want %v", tc.src, tc.v, got, tc.want)
		}
	}
	// Marshal's output for MaxFloat32 reads back in both formats.
	for _, f := range []Format{XML, Binary} {
		b, err := Marshal(float32(math.MaxFloat32), f)
		if err != nil {
			t.Fatal(err)
		}
		var g float32
		if _, err := Unmarshal(b, &g); err != nil || g != math.MaxFloat32 {
			t.Errorf("%v: %v, %v", f, g, err)
		}
	}
}
