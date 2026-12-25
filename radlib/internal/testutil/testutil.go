// Package testutil holds helpers for radlib's own tests. It is internal
// and not part of the public API.
//
// The tests that guard against quadratic or exponential regressions
// should not depend on how fast or how busy the machine is. Prefer, in
// this order:
//
//  1. Count the work (steps, visits, allocations) and bound the count.
//  2. Measure how the time grows with the input in the same process with
//     CheckGrowth, which compares two sizes and so cancels out the speed
//     of the machine, or compare with a reference workload with
//     CheckRatio.
//  3. Only as a loose sanity check, bound the absolute time with
//     Scale(d), which stretches d for the race detector, 32-bit targets
//     and the RADLIB_TEST_TIME_SCALE environment variable.
//
// Example:
//
//	testutil.CheckGrowth(t, 25000, 200000, 1.6, func(n int) func() {
//		src := strings.Repeat("a:b{} ", n)
//		return func() { css.ParseStylesheet(src) }
//	})
package testutil

import (
	"math"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// EnvTimeScale names the environment variable that multiplies every
// Scale bound, for slow or heavily loaded machines (for example
// RADLIB_TEST_TIME_SCALE=4). Values that are not positive numbers are
// ignored.
const EnvTimeScale = "RADLIB_TEST_TIME_SCALE"

// TimeScale returns the factor Scale applies: 10 under the race detector
// (Go documents a 2-20x slowdown), 4 on 32-bit targets (386 and arm took
// 2-3.5x as long as amd64 in text/regex), times the value of
// RADLIB_TEST_TIME_SCALE if set.
func TimeScale() float64 {
	s := 1.0
	if RaceEnabled {
		s *= 10
	}
	if strconv.IntSize == 32 {
		s *= 4
	}
	if v, err := strconv.ParseFloat(os.Getenv(EnvTimeScale), 64); err == nil && v > 0 && !math.IsInf(v, 0) {
		s *= v
	}
	return s
}

// Scale returns d times TimeScale, for absolute wall-clock bounds.
func Scale(d time.Duration) time.Duration {
	return time.Duration(float64(d) * TimeScale())
}

// ScaleMax returns Scale(d), but never more than limit. Use it for a
// bound that guards a library timeout: with a plain Scale the bound can
// grow past the timeout under -race or on 386, and the test then passes
// even when the code under test waits for the whole timeout. The limit
// also wins over RADLIB_TEST_TIME_SCALE, so a bound set this way cannot be
// relaxed on a very slow machine; that is intended.
func ScaleMax(d, limit time.Duration) time.Duration {
	return min(Scale(d), limit)
}

// maxRetryTime stops measure from adding runs to a rejected measurement
// once it has run this long, so that a real regression fails after a
// minute or so rather than after many runs of slow code.
const maxRetryTime = time.Minute

// minRounds and maxRounds bound how many times measure times each
// function: always minRounds, and up to maxRounds while ok rejects the
// fastest times so far.
const (
	minRounds = 5
	maxRounds = 15
)

// minSample is the least time one measurement runs for; short runs are
// repeated until they reach it, so that timer resolution and scheduler
// noise do not dominate.
const minSample = 20 * time.Millisecond

// CheckGrowth fails tb if the running time grows faster than size^maxExp
// from size small to size large. prepare builds the input for a size
// (outside the timing) and returns the work to time; that work must give
// the same result every time it runs, because it may run several times.
//
// The exponent is log(t(large)/t(small)) / log(large/small), measured in
// the same process, so it does not depend on how fast the machine is.
// Each time is the fastest of at least five runs; see measure.
//
// Pick large 8 times small and maxExp a little above halfway between the
// expected exponent and the one a regression would have: 1.6 for linear
// code that was quadratic. Linear code then has about 1.9x headroom for
// cache and GC effects (a larger heap and input that no longer fits in
// cache measured up to 1.4 in doc/markdown), and a quadratic regression
// exceeds the bound by 2.3x. A smaller factor leaves less room on both
// sides.
func CheckGrowth(tb testing.TB, small, large int, maxExp float64, prepare func(n int) func()) {
	tb.Helper()
	if small <= 0 || large <= small {
		tb.Fatalf("testutil.CheckGrowth: need 0 < small < large, got %d, %d", small, large)
	}
	exponent := func(ts, tl time.Duration) float64 {
		return math.Log(float64(tl)/float64(ts)) / math.Log(float64(large)/float64(small))
	}
	ts, tl, ok := measure(prepare(small), prepare(large), func(ts, tl time.Duration) bool { return exponent(ts, tl) <= maxExp })
	if ok {
		tb.Logf("growth %d -> %d: %v -> %v, exponent %.2f (max %.2f)", small, large, ts, tl, exponent(ts, tl), maxExp)
	} else {
		tb.Errorf("growth %d -> %d: %v -> %v, exponent %.2f, want at most %.2f", small, large, ts, tl, exponent(ts, tl), maxExp)
	}
}

// CheckRatio fails tb if f takes more than maxRatio times as long as ref,
// both timed in the same process. Use it to bound the cost of work that
// cannot be counted against a reference that does a known amount of
// similar work. f and ref must give the same result every time they run.
func CheckRatio(tb testing.TB, maxRatio float64, ref, f func()) {
	tb.Helper()
	tr, tf, ok := measure(ref, f, func(tr, tf time.Duration) bool { return float64(tf) <= maxRatio*float64(tr) })
	ratio := float64(tf) / float64(tr)
	if ok {
		tb.Logf("ratio %v / %v = %.2f (max %.2f)", tf, tr, ratio, maxRatio)
	} else {
		tb.Errorf("ratio %v / %v = %.2f, want at most %.2f", tf, tr, ratio, maxRatio)
	}
}

// measure times a and b, interleaved, and returns the fastest time of
// each over all runs and whether ok accepted them. Load from other
// processes only ever makes a run slower, so the fastest run is the
// closest to the true cost, and ok judges only the fastest of at least
// minRounds runs of each: a single run of a slowed down by load cannot
// make it accept (an early version returned on the first accepted pair,
// and quadratic code passed CheckGrowth 5 times in 40 under load).
//
// On a loaded machine the shorter of the two often fits between two
// preemptions while the longer never does, and the fastest runs then
// compare a whole processor with a share of one. So if ok rejects them,
// further samples of both last as long as one run of the slower, and
// the earlier ones are dropped. That goes on up to maxRounds or until
// maxRetryTime has passed. Each sample starts with a garbage
// collection, so that neither pays for the other's garbage.
func measure(a, b func(), ok func(da, db time.Duration) bool) (da, db time.Duration, passed bool) {
	begin := time.Now()
	da, db = time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
	var last [2]time.Duration // what one run took in the last sample of each
	even, judge := false, minRounds
	for round := 1; round <= maxRounds; round++ {
		least := time.Duration(minSample)
		if even {
			least = max(least, last[0], last[1])
		}
		last[0] = sample(a, least)
		last[1] = sample(b, least)
		da, db = min(da, last[0]), min(db, last[1])
		if round < judge {
			continue
		}
		if ok(da, db) {
			return da, db, true
		}
		if time.Since(begin) > maxRetryTime {
			break
		}
		if !even && round+minRounds <= maxRounds {
			even, judge = true, round+minRounds
			da, db = time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
		}
	}
	return da, db, false
}

// sample returns the time of one run of f, averaged over enough runs to
// last least.
func sample(f func(), least time.Duration) time.Duration {
	runtime.GC()
	start := time.Now()
	n := 0
	for {
		f()
		n++
		if d := time.Since(start); d >= least {
			return d / time.Duration(n)
		}
	}
}
