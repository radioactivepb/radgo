package yaml

import (
	"math"
	"testing"
)

// TestIssue447Float32Max checks that Marshal's own output for MaxFloat32
// ("3.4028235e+38", above MaxFloat32 as a float64) reads back into a
// float32, and that a value rounding to infinity is still refused.
func TestIssue447Float32Max(t *testing.T) {
	for _, f := range []float32{math.MaxFloat32, -math.MaxFloat32, math.SmallestNonzeroFloat32} {
		b, err := Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		var g float32
		if err := Unmarshal(b, &g); err != nil || g != f {
			t.Errorf("%v: wrote %q, read %v, %v", f, b, g, err)
		}
	}
	for _, src := range []string{"3.5e38", "-1e39", "1e300"} {
		var g float32
		if err := Unmarshal([]byte(src), &g); err == nil {
			t.Errorf("%s: no error, read %v", src, g)
		}
	}
	var g float32
	if err := Unmarshal([]byte(".inf"), &g); err != nil || !math.IsInf(float64(g), 1) {
		t.Errorf(".inf: %v, %v", g, err)
	}
}
