package testutil

import (
	"os"
	"testing"
	"time"
)

// recorder catches CheckGrowth's verdict instead of failing the test.
type recorder struct {
	*testing.T
	failed bool
}

func (r *recorder) Errorf(format string, args ...any) { r.failed = true; r.Logf(format, args...) }

// spin does n units of work that the compiler cannot remove.
var sink int

func spin(n int) {
	x := 0
	for i := 0; i < n; i++ {
		x += i ^ (x >> 3)
	}
	sink = x
}

func TestCheckGrowth(t *testing.T) {
	r := &recorder{T: t}
	CheckGrowth(r, 1<<15, 1<<18, 1.6, func(n int) func() { return func() { spin(n * 64) } })
	if r.failed {
		t.Error("linear work rejected")
	}
	r = &recorder{T: t}
	CheckGrowth(r, 1<<8, 1<<11, 1.6, func(n int) func() { return func() { spin(n * n) } })
	if !r.failed {
		t.Error("quadratic work accepted")
	}
}

func TestCheckRatio(t *testing.T) {
	ref := func() { spin(1 << 20) }
	r := &recorder{T: t}
	CheckRatio(r, 4, ref, func() { spin(2 << 20) })
	if r.failed {
		t.Error("2x work rejected at ratio 4")
	}
	r = &recorder{T: t}
	CheckRatio(r, 4, ref, func() { spin(16 << 20) })
	if !r.failed {
		t.Error("16x work accepted at ratio 4")
	}
}

func TestScale(t *testing.T) {
	t.Setenv(EnvTimeScale, "")
	base := Scale(time.Second)
	if base < time.Second {
		t.Fatalf("Scale(1s) = %v", base)
	}
	t.Setenv(EnvTimeScale, "3")
	if got := Scale(time.Second); got != 3*base {
		t.Errorf("with %s=3: Scale(1s) = %v, want %v", EnvTimeScale, got, 3*base)
	}
	for _, bad := range []string{"", "x", "0", "-2", "Inf", "NaN"} {
		os.Setenv(EnvTimeScale, bad)
		if got := Scale(time.Second); got != base {
			t.Errorf("with %s=%q: Scale(1s) = %v, want %v", EnvTimeScale, bad, got, base)
		}
	}
}

// A burst of load that slows only the first runs of the small size must
// not let quadratic work pass: measure judges the fastest of all runs,
// not the first pair that happens to pass.
func TestCheckGrowthLoadBurst(t *testing.T) {
	r := &recorder{T: t}
	CheckGrowth(r, 1<<8, 1<<11, 1.6, func(n int) func() {
		calls := 0
		return func() {
			calls++
			if n == 1<<8 && calls == 1 {
				time.Sleep(50 * time.Millisecond) // the burst
			}
			spin(n * n)
		}
	})
	if !r.failed {
		t.Error("quadratic work accepted after a burst of load on the small size")
	}
}

func TestScaleMax(t *testing.T) {
	if got := ScaleMax(time.Nanosecond, time.Hour); got != Scale(time.Nanosecond) {
		t.Errorf("ScaleMax below limit = %v, want %v", got, Scale(time.Nanosecond))
	}
	if got := ScaleMax(time.Hour, time.Second); got != time.Second {
		t.Errorf("ScaleMax above limit = %v, want 1s", got)
	}
}
