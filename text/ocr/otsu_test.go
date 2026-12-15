package ocr

import (
	"math/rand"
	"testing"
)

// otsu64 is otsu with int64 sums.
func otsu64(hist []int, lo, hi int) int {
	var total, sum int64
	for i := lo; i <= hi; i++ {
		total += int64(hist[i])
		sum += int64(i) * int64(hist[i])
	}
	if total == 0 {
		return (lo + hi) / 2
	}
	var wB int64
	var sumB float64
	best, bestT := -1.0, (lo+hi)/2
	for t := lo; t < hi; t++ {
		wB += int64(hist[t])
		if wB == 0 {
			continue
		}
		wF := total - wB
		if wF == 0 {
			break
		}
		sumB += float64(int64(t) * int64(hist[t]))
		mB, mF := sumB/float64(wB), (float64(sum)-sumB)/float64(wF)
		if v := float64(wB) * float64(wF) * (mB - mF) * (mB - mF); v > best {
			best, bestT = v, t
		}
	}
	return bestT + 1
}

// otsu must not overflow int on 32-bit platforms (#264). A 3000x3000 near-white scan (9M pixels is under DefaultMaxPixels).
func TestOtsuNoIntOverflow(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for it := 0; it < 200; it++ {
		var hist [256]int
		hist[255-rng.Intn(10)] = 5_000_000 + rng.Intn(4_000_000)
		for k := 0; k < 3; k++ {
			hist[rng.Intn(200)] = rng.Intn(1_000_000)
		}
		if got, want := otsu(hist[:], 0, 255), otsu64(hist[:], 0, 255); got != want {
			t.Errorf("hist %d: otsu = %d, want %d", it, got, want)
			return
		}
	}
}
