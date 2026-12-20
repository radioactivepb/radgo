package vectorize

import (
	"bytes"
	"image"
	"math/rand"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// issue423ThinPasses is thin's sub-iterations as they were before #423:
// every remaining ink pixel is tested on every pass. It returns the ink
// left before the staircase corners are removed.
func issue423ThinPasses(bm []uint8, w int) {
	var pts []int
	for i, v := range bm {
		if v != 0 {
			pts = append(pts, i)
		}
	}
	var del []int
	for changed := true; changed; {
		changed = false
		for step := 0; step < 2; step++ {
			del = del[:0]
			for _, i := range pts {
				if bm[i] == 0 {
					continue
				}
				p2, p3, p4 := bm[i-w], bm[i-w+1], bm[i+1]
				p5, p6, p7 := bm[i+w+1], bm[i+w], bm[i+w-1]
				p8, p9 := bm[i-1], bm[i-w-1]
				b := p2 + p3 + p4 + p5 + p6 + p7 + p8 + p9
				if b < 3 || b > 6 {
					continue
				}
				a := 0
				seq := [9]uint8{p2, p3, p4, p5, p6, p7, p8, p9, p2}
				for k := 0; k < 8; k++ {
					if seq[k] == 0 && seq[k+1] == 1 {
						a++
					}
				}
				if a != 1 {
					continue
				}
				if step == 0 {
					if p2*p4*p6 != 0 || p4*p6*p8 != 0 {
						continue
					}
				} else {
					if p2*p4*p8 != 0 || p2*p6*p8 != 0 {
						continue
					}
				}
				del = append(del, i)
			}
			for _, i := range del {
				bm[i] = 0
			}
			if len(del) > 0 {
				changed = true
			}
		}
	}
	unstair(bm, w, pts)
}

// issue423Bitmap returns a bordered w x h bitmap; ink(x, y) says which
// pixels are set.
func issue423Bitmap(w, h int, ink func(x, y int) bool) ([]uint8, int, int) {
	W, H := w+2, h+2
	bm := make([]uint8, W*H)
	for y := range h {
		for x := range w {
			if ink(x, y) {
				bm[(y+1)*W+x+1] = 1
			}
		}
	}
	return bm, W, H
}

// Issue #423: the worklist removes the same pixels as whole passes did.
func TestIssue423ThinSameResult(t *testing.T) {
	r := rand.New(rand.NewSource(423))
	check := func(name string, w, h int, ink func(x, y int) bool) {
		t.Helper()
		bm, W, H := issue423Bitmap(w, h, ink)
		want := append([]uint8(nil), bm...)
		issue423ThinPasses(want, W)
		thin(bm, W, H)
		if !bytes.Equal(bm, want) {
			n := 0
			for i := range bm {
				if bm[i] != want[i] {
					n++
				}
			}
			t.Errorf("%s (%dx%d): %d pixels differ from thinning by whole passes", name, w, h, n)
		}
	}
	check("filled", 97, 61, func(x, y int) bool { return true })
	check("empty", 9, 9, func(x, y int) bool { return false })
	check("disc", 120, 120, func(x, y int) bool { return (x-60)*(x-60)+(y-60)*(y-60) < 55*55 })
	check("ring", 120, 120, func(x, y int) bool {
		d := (x-60)*(x-60) + (y-60)*(y-60)
		return d < 55*55 && d > 30*30
	})
	check("diagonals", 150, 150, func(x, y int) bool { return (x+y)%40 < 7 || (x-y+300)%55 < 3 })
	check("grid", 150, 110, func(x, y int) bool { return x%30 < 5 || y%22 < 9 })
	for i := range 300 {
		w, h := 1+r.Intn(70), 1+r.Intn(70)
		density := r.Intn(100)
		blobs := r.Intn(8)
		type blob struct{ x, y, rx, ry int }
		var bs []blob
		for range blobs {
			bs = append(bs, blob{r.Intn(w), r.Intn(h), 1 + r.Intn(20), 1 + r.Intn(20)})
		}
		cells := make([]bool, w*h)
		for y := range h {
			for x := range w {
				v := r.Intn(100) < density
				for _, b := range bs {
					if dx, dy := x-b.x, y-b.y; dx*dx*b.ry*b.ry+dy*dy*b.rx*b.rx < b.rx*b.rx*b.ry*b.ry {
						v = i%2 == 0 || !v
					}
				}
				cells[y*w+x] = v
			}
		}
		check("random", w, h, func(x, y int) bool { return cells[y*w+x] })
	}
}

// The cost of thinning does not grow with the thickness of the ink: a
// filled square takes about as long as the same area of ink in stripes
// eight pixels wide. Whole passes took 1024/8 times as many.
func TestIssue423ThinFilledAreaLinear(t *testing.T) {
	const side = 1024
	run := func(ink func(x, y int) bool) func() {
		src, W, H := issue423Bitmap(side, side, ink)
		bm := make([]uint8, len(src))
		return func() {
			copy(bm, src)
			thin(bm, W, H)
		}
	}
	stripes := run(func(x, y int) bool { return x < side/2*2 && x%16 < 8 })
	// The stripes hold half the ink of the filled square.
	testutil.CheckRatio(t, 8, stripes, run(func(x, y int) bool { return true }))
	// Sibling shape: a thick ring, whose inside and outside are both
	// peeled.
	testutil.CheckRatio(t, 8, stripes, run(func(x, y int) bool {
		d := (x-side/2)*(x-side/2) + (y-side/2)*(y-side/2)
		return d < 500*500 && d > 100*100
	}))
}

// Trace of a filled image, end to end: 16 times the pixels must not take
// 56 times as long.
func TestIssue423TraceFilledImage(t *testing.T) {
	testutil.CheckGrowth(t, 300*300, 8*300*300, 1.3, func(n int) func() {
		side := 300
		if n > 300*300 {
			side = 849 // 8 x the pixels
		}
		ink := image.NewGray(image.Rect(0, 0, side, side)) // all 0: all ink
		return func() {
			if _, err := Trace(ink, nil); err != nil {
				t.Fatal(err)
			}
		}
	})
}
