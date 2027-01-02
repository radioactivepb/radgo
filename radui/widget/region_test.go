package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

func TestRegion(t *testing.T) {
	var g region
	g = g.add(gfx.Rect{X: 0, Y: 0, W: 10, H: 10})
	g = g.add(gfx.Rect{X: 100, Y: 100, W: 10, H: 10})
	if len(g) != 2 {
		t.Fatalf("far apart: %v", g)
	}
	g = g.add(gfx.Rect{X: 2, Y: 2, W: 5, H: 5}) // inside the first
	if len(g) != 2 || g.area() != 200 {
		t.Fatalf("contained rect not merged: %v", g)
	}
	g = g.add(gfx.Rect{X: 10, Y: 0, W: 10, H: 10}) // next to the first: the box wastes nothing
	if len(g) != 2 {
		t.Fatalf("adjacent rect not merged: %v", g)
	}
	// A rect joining two merges them all when the box is cheap.
	g = region{{X: 0, Y: 0, W: 10, H: 10}, {X: 20, Y: 0, W: 10, H: 10}}.add(gfx.Rect{X: 8, Y: 0, W: 14, H: 10})
	if len(g) != 1 || g[0] != (gfx.Rect{W: 30, H: 10}) {
		t.Fatalf("bridge: %v", g)
	}
	// Never more than maxRects.
	g = nil
	for i := 0; i < 50; i++ {
		g = g.add(gfx.Rect{X: float64(i * 37 % 500), Y: float64(i * 91 % 400), W: 5, H: 5})
	}
	if len(g) > maxRects {
		t.Fatalf("%d rects", len(g))
	}
	for i := 0; i < 50; i++ { // everything added is still covered
		p := gfx.Point{X: float64(i*37%500) + 2, Y: float64(i*91%400) + 2}
		in := false
		for _, r := range g {
			in = in || contains(r, p)
		}
		if !in {
			t.Errorf("point %v lost", p)
		}
	}
	if c := (region{{X: -5, Y: -5, W: 10, H: 10}, {X: 50, Y: 50, W: 5, H: 5}}).clip(gfx.Rect{W: 20, H: 20}); len(c) != 1 || c[0] != (gfx.Rect{W: 5, H: 5}) {
		t.Errorf("clip: %v", c)
	}
}

// without leaves each pixel outside h once and none inside.
func TestRegionWithout(t *testing.T) {
	g := region{{W: 10, H: 10}, {X: 12, Y: 3, W: 5, H: 4}}
	for _, h := range []region{
		nil,
		{{W: 20, H: 20}},
		{{X: 3, Y: 4, W: 2, H: 3}},
		{{X: -5, Y: 2, W: 9, H: 30}, {X: 8, Y: -1, W: 6, H: 6}},
		{{X: 10, W: 2, H: 10}}, // only touches both
	} {
		left := g.without(h)
		for y := range 20 {
			for x := range 20 {
				p := gfx.Point{X: float64(x) + 0.5, Y: float64(y) + 0.5}
				in := func(g region) (n int) {
					for _, r := range g {
						if contains(r, p) {
							n++
						}
					}
					return n
				}
				want := in(g)
				if in(h) > 0 {
					want = 0
				}
				if got := in(left); got != want {
					t.Fatalf("%v without %v: %v has (%d, %d) %d times, not %d", g, h, left, x, y, got, want)
				}
			}
		}
	}
}

// Two small changes in opposite corners repaint two small rectangles,
// not the box around both, and the result matches a full repaint.
func TestDamageFarApart(t *testing.T) {
	host := newAgedHost(400, 300, 1) // each frame draws over the last
	r := NewRoot(host, testTheme(t, Light))
	a, b := NewLabel("top left"), NewLabel("bottom right")
	spacer := NewLabel("")
	spacer.Grow = 1
	r.SetContent(Column(Row(a), spacer, Row(NewLabel(""), b).WithPadding(Pad(4))).WithPadding(Pad(4)))
	r.Frame()
	a.SetText("top left!")
	b.SetText("bottom right!")
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if len(r.lastRects) != 2 {
		t.Fatalf("repainted %v, want two rectangles", r.lastRects)
	}
	if box := r.lastRegion; r.lastRects.area() > area(box)/4 {
		t.Errorf("repainted %v (area %v) against a box of %v", r.lastRects, r.lastRects.area(), area(box))
	}
	want := gfx.NewSurface(host.shown.W, host.shown.H)
	r.Paint(want)
	if n, at := diffPixels(host.shown, want); n > 0 {
		t.Fatalf("%d pixels differ from a full repaint, first at %s", n, at)
	}
}
