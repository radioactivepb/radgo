package stale

import (
	"image"
	"math/rand/v2"
	"testing"
)

// However damage overlaps, the rectangles to copy cover all of it and don't
// overlap each other.
func TestAdd(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	for range 300 {
		var a Area
		var want [60 * 40]bool
		for range r.IntN(40) {
			x, y := r.IntN(80)-10, r.IntN(60)-10
			s := image.Rect(x, y, x+r.IntN(12), y+r.IntN(12))
			a.Add(s, image.Pt(60, 40))
			s = s.Intersect(image.Rect(0, 0, 60, 40))
			for y := s.Min.Y; y < s.Max.Y; y++ {
				for x := s.Min.X; x < s.Max.X; x++ {
					want[y*60+x] = true
				}
			}
		}
		if len(a) > 16 {
			t.Fatalf("%d rectangles", len(a))
		}
		var got [60 * 40]int
		for _, s := range a {
			for y := s.Min.Y; y < s.Max.Y; y++ {
				for x := s.Min.X; x < s.Max.X; x++ {
					got[y*60+x]++
				}
			}
		}
		for i := range want {
			if got[i] > 1 || want[i] && got[i] == 0 {
				t.Fatalf("(%d,%d) is copied %d times: %v", i%60, i/60, got[i], a)
			}
		}
	}
}
