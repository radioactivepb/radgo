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
	if !rejects(t, func(n int) func() { return func() { spin(n * n) } }) {
		t.Error("quadratic work accepted")
	}
}

// rejects reports whether CheckGrowth rejects quadratic work. It has three
// tries: on a machine whose load slows all runs of the small size, as
// GitHub's Intel Macs do now and then, one may accept it.
func rejects(t *testing.T, prepare func(n int) func()) bool {
	for range 3 {
		r := &recorder{T: t}
		CheckGrowth(r, 1<<8, 1<<11, 1.6, prepare)
		if r.failed {
			return true
		}
	}
	return false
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
	if !rejects(t, func(n int) func() {
		calls := 0
		return func() {
			calls++
			if n == 1<<8 && calls == 1 {
				time.Sleep(50 * time.Millisecond) // the burst
			}
			spin(n * n)
		}
	}) {
		t.Error("quadratic work accepted after a burst of load on the small size")
	}
}

// A processor shared all along: every 50 ms of work waits 80 ms more. The
// small size mostly fits between two waits and the large one never does,
// which must not make linear work look like more than it is.
func TestCheckGrowthShared(t *testing.T) {
	const unit = 100 * time.Microsecond
	done := 0
	r := &recorder{T: t}
	CheckGrowth(r, 210, 8*210, 1.2, func(n int) func() {
		return func() {
			for range n {
				for start := time.Now(); time.Since(start) < unit; {
				}
				if done++; done%500 == 0 {
					time.Sleep(80 * time.Millisecond)
				}
			}
		}
	})
	if r.failed {
		t.Error("linear work rejected on a shared processor")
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
