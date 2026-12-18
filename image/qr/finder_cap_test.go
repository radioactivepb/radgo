package qr

import (
	"image"
	"testing"
	"time"
)

// #413: findFinders compares each finder pattern found with every
// candidate kept, so the candidates are capped; without the cap an image
// tiled with patterns costs their number squared.
func TestFinderCandidatesCapped(t *testing.T) {
	run := func(w int) (time.Duration, int) {
		const h = 24
		img := image.NewGray(image.Rect(0, 0, w, h))
		for i := range img.Pix {
			img.Pix[i] = 255
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				u, v := x%8, y%8
				if u == 7 || v == 7 {
					continue
				}
				ring := max(max(3-u, u-3), max(3-v, v-3)) // 0..3 from the centre
				if ring != 2 {
					img.Pix[y*img.Stride+x] = 0
				}
			}
		}
		bm := globalBinarize(img.Pix, w, h)
		t0 := time.Now()
		n := len(findFinders(bm))
		return time.Since(t0), n
	}
	el, n := run(160_000)
	if n > maxFinderCands {
		t.Errorf("%d candidates; want at most %d", n, maxFinderCands)
	}
	// Compare with a quarter of the width instead of a fixed time limit,
	// so a slow or busy CI runner does not fail it: linear work takes
	// about 4x as long, the uncapped quadratic work about 16x. The best
	// of two runs each keeps scheduler noise out.
	small, _ := run(40_000)
	if s2, _ := run(40_000); s2 < small {
		small = s2
	}
	if e2, _ := run(160_000); e2 < el {
		el = e2
	}
	if el > 10*small && el > 200*time.Millisecond {
		t.Errorf("findFinders: 4x the width took %v vs %v (%.1fx); want linear work", el, small, float64(el)/float64(small))
	}
}
