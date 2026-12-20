package toml

import (
	"math"
	"testing"
)

// TestIssue447Float32Max checks that Marshal's own output for MaxFloat32
// ("3.4028235e+38", above MaxFloat32 as a float64) reads back into a
// float32, and that a value rounding to infinity is still refused.
func TestIssue447Float32Max(t *testing.T) {
	type T struct{ F float32 }
	for _, f := range []float32{math.MaxFloat32, -math.MaxFloat32, math.SmallestNonzeroFloat32} {
		b, err := Marshal(T{f})
		if err != nil {
			t.Fatal(err)
		}
		var out T
		if err := Unmarshal(b, &out); err != nil || out.F != f {
			t.Errorf("%v: wrote %q, read %v, %v", f, b, out.F, err)
		}
	}
	for _, src := range []string{"F = 3.5e38", "F = -1e39", "F = 1e300"} {
		var out T
		if err := Unmarshal([]byte(src), &out); err == nil {
			t.Errorf("%s: no error, read %v", src, out.F)
		}
	}
	var out T
	if err := Unmarshal([]byte("F = inf"), &out); err != nil || !math.IsInf(float64(out.F), 1) {
		t.Errorf("inf: %v, %v", out.F, err)
	}
}
