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
	if el > 2*time.Second {
		t.Errorf("findFinders on 160000x24 took %v; want linear work", el)
	}
}
