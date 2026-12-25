package a11y

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// A right-to-left list item after a bullet at the left: the carets go
// from the bullet and its space to the right end of the text and back
// (#300). The space's box reaches over the text, which must not hide it
// from a hit test, and a box of the text must cover all of it.
func TestTextMixedDirections300(t *testing.T) {
	nan := math.NaN()
	// The bullet is 3 bytes, each letter 2.
	tx := &Text{Value: "• אבג", Lines: []TextLine{{Start: 0, End: 10, Bounds: gfx.Rect{X: 12, W: 188, H: 10},
		X: []float64{12, nan, nan, 20, 200, nan, 190, nan, 180, nan, 170}}}}
	for _, c := range []struct {
		x    float64
		want int
	}{{15, 0}, {195, 4}, {185, 6}, {175, 8}, {100, 3}, {5, -1}} {
		if got := offsetAt(tx, c.x, 5); got != c.want {
			t.Errorf("at %v is offset %d, want %d", c.x, got, c.want)
		}
	}
	for _, c := range []struct {
		lo, hi int // bytes
		l, r   float64
	}{{0, 10, 12, 200}, {4, 10, 170, 200}, {4, 6, 190, 200}, {0, 3, 12, 20}, {6, 6, 190, 190}} {
		want := gfx.Rect{X: c.l, W: c.r - c.l, H: 10}
		if got := lineRects(tx, c.lo, c.hi); len(got) != 1 || got[0] != want {
			t.Errorf("UIA box of %d to %d: %v, want %v", c.lo, c.hi, got, want)
		}
		lo, hi := utf16Len(tx.Value, c.lo), utf16Len(tx.Value, c.hi)
		if got, ok := axBounds(tx, axRange{lo, hi - lo}); !ok || got != want {
			t.Errorf("macOS box of %d to %d: %v, want %v", c.lo, c.hi, got, want)
		}
	}
}
