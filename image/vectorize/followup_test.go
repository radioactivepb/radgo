package vectorize

import (
	"math"
	"math/rand"
	"testing"
)

// unstairPasses is the staircase pass as it was before issue #89: whole
// passes over pts until nothing changes. It returns the number of passes.
func unstairPasses(bm []uint8, w int, pts []int) int {
	passes := 0
	for changed := true; changed; {
		changed = false
		passes++
		for _, i := range pts {
			if bm[i] == 0 {
				continue
			}
			n, e, s, wv := bm[i-w], bm[i+1], bm[i+w], bm[i-1]
			ne, se, sw2, nw := bm[i-w+1], bm[i+w+1], bm[i+w-1], bm[i-w-1]
			if (n == 1 && e == 1 && s+wv+sw2 == 0) ||
				(e == 1 && s == 1 && n+wv+nw == 0) ||
				(s == 1 && wv == 1 && n+e+ne == 0) ||
				(wv == 1 && n == 1 && s+e+se == 0) {
				bm[i] = 0
				changed = true
			}
		}
	}
	return passes
}

// noise returns a bordered bitmap of random ink with the given density,
// and its ink pixels.
func noise(seed int64, w, h int, density float64) ([]uint8, []int) {
	rng := rand.New(rand.NewSource(seed))
	W, H := w+2, h+2
	bm := make([]uint8, W*H)
	var pts []int
	for y := 1; y <= h; y++ {
		for x := 1; x <= w; x++ {
			if rng.Float64() < density {
				bm[y*W+x] = 1
				pts = append(pts, y*W+x)
			}
		}
	}
	return bm, pts
}

// components counts the 8-connected ink components of a bordered bitmap.
func components(bm []uint8, w int) int {
	seen := make([]bool, len(bm))
	n := 0
	var stack []int
	for i, v := range bm {
		if v == 0 || seen[i] {
			continue
		}
		n++
		seen[i] = true
		stack = append(stack[:0], i)
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, j := range [8]int{p - w - 1, p - w, p - w + 1, p - 1, p + 1, p + w - 1, p + w, p + w + 1} {
				if j >= 0 && j < len(bm) && bm[j] != 0 && !seen[j] {
					seen[j] = true
					stack = append(stack, j)
				}
			}
		}
	}
	return n
}

// The worklist staircase pass leaves no corner behind and keeps the ink
// connected, on noise where repeated whole passes took dozens of passes
// (issue #89). On noise it may remove the other pixel of a pair where
// either would do; on clean drawings the two agree (the vectorize tests
// pass unchanged).
func TestUnstairWorklist(t *testing.T) {
	maxPasses, differ := 0, 0
	for seed := int64(0); seed < 40; seed++ {
		for _, d := range []float64{0.3, 0.6, 0.93} {
			a, pts := noise(seed, 96, 80, d)
			before := components(a, 98)
			b := append([]uint8(nil), a...)
			unstair(a, 98, pts)
			maxPasses = max(maxPasses, unstairPasses(b, 98, pts))
			for i := range a {
				if a[i] != b[i] {
					differ++
					break
				}
			}
			if n := unstairPasses(append([]uint8(nil), a...), 98, pts); n != 1 {
				t.Fatalf("seed %d density %v: corners left after the worklist", seed, d)
			}
			if after := components(a, 98); after != before {
				t.Fatalf("seed %d density %v: %d components became %d", seed, d, before, after)
			}
		}
	}
	t.Logf("repeated passes took up to %d passes; %d of 120 results differ from them", maxPasses, differ)
}

// touchIndex gives the same answers as checking every shape.
func TestTouchIndexMatchesScan(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	var shapes []Shape
	pt := func() Point { return Point{rng.Float64() * 2000, rng.Float64() * 2000} }
	for i := 0; i < 600; i++ {
		switch i % 4 {
		case 0:
			p := pt()
			shapes = append(shapes, Shape{Kind: Line, P0: p, P1: add(p, Point{rng.NormFloat64() * 40, rng.NormFloat64() * 40})})
		case 1:
			shapes = append(shapes, Shape{Kind: Line, P0: pt(), P1: pt()}) // long, often global
		case 2:
			shapes = append(shapes, Shape{Kind: []Kind{Arc, Circle}[rng.Intn(2)], Center: pt(), Radius: rng.ExpFloat64() * 60})
		case 3:
			shapes = append(shapes, Shape{Kind: Dot, Center: pt(), Radius: rng.Float64() * 5})
		}
	}
	shapes = append(shapes, Shape{Kind: Line, P0: Point{math.NaN(), 0}, P1: Point{10, 10}},
		Shape{Kind: Circle, Center: Point{1e300, 0}, Radius: 1e300})
	const reach = 6.0
	ix := newTouchIndex(shapes, reach)
	for k := 0; k < 20000; k++ {
		p := pt()
		if k%2 == 0 { // near an end, where the answers matter
			s := shapes[rng.Intn(len(shapes))]
			p = add(s.P0, Point{rng.NormFloat64() * reach, rng.NormFloat64() * reach})
		}
		skip := rng.Intn(len(shapes))
		if got, want := ix.touches(p, shapes, skip, reach), touches(p, shapes, skip, reach); got != want {
			t.Fatalf("touches(%v, skip %d) = %v, scan says %v", p, skip, got, want)
		}
	}
	if ix.touches(Point{math.NaN(), 1}, shapes, -1, reach) != touches(Point{math.NaN(), 1}, shapes, -1, reach) {
		t.Fatal("NaN point differs")
	}
}
