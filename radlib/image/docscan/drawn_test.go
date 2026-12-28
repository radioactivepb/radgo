package docscan

import (
	"image"
	"math"
	"testing"
)

// scanOf is a scan of a sheet that fills it, of w by h pixels, on which draw
// fills boxes between two corners given in hundredths of the width.
func scanOf(w, h int, draw func(box func(x0, y0, x1, y1 float64, v uint8))) *image.Gray {
	g := image.NewGray(image.Rect(0, 0, w, h))
	for i := range g.Pix {
		g.Pix[i] = uint8(222 + (i*7919)%5)
	}
	u := float64(w) / 100
	draw(func(x0, y0, x1, y1 float64, v uint8) {
		for y := int(y0 * u); y < min(h, max(int(y1*u), int(y0*u)+1)); y++ {
			for x := int(x0 * u); x < min(w, max(int(x1*u), int(x0*u)+1)); x++ {
				g.Pix[y*w+x] = v
			}
		}
	})
	return g
}

// A line of the drawing is not the sheet's edge, however long: past it the
// paper goes on and there is drawing.
func TestFindPageNotCutAtLine(t *testing.T) {
	const pen, thick = 0.3, 0.9 // thick is too wide for closeInk
	for _, c := range []struct {
		name string
		draw func(box func(x0, y0, x1, y1 float64, v uint8))
		// page is the sheet, in hundredths of the width, if there is desk
		// about it.
		page [4]Point
	}{
		// Desk on three sides, and boxes in a column with wires from the left.
		{"column of boxes", func(box func(x0, y0, x1, y1 float64, v uint8)) {
			for d := 1.; d > 0; d -= 0.1 { // softly, from the shadow at its edge
				v := uint8(40 + 170*d)
				box(0, 0, 100, 2.5+d, v)
				box(0, 72.5-d, 100, 75, v)
				box(97-d, 0, 100, 75, v)
			}
			for y := 5.; y < 60; y += 22 {
				box(20, y, 20+thick, y+20, 40)
				box(20, y, 32, y+pen, 40)
				box(20, y+20, 32, y+20+pen, 40)
				box(32, y, 32+pen, y+20, 40)
				for k := 2.; k < 20; k += 3 {
					box(4, y+k, 20, y+k+pen, 40)
				}
			}
			box(60, 20, 90, 20+pen, 40)
		}, [4]Point{{0, 3}, {96.5, 3}, {96.5, 72}, {0, 72}}},
		// No desk at all; a wall all around the plan and dimensions past it.
		{"walls", func(box func(x0, y0, x1, y1 float64, v uint8)) {
			box(20, 15, 80, 16, 30)
			box(20, 59, 80, 60, 30)
			box(20, 15, 21, 60, 30)
			box(79, 15, 80, 60, 30)
			box(20, 8, 80, 8+pen, 40)
			for x := 20.; x <= 80; x += 15 {
				box(x, 6, x+pen, 10, 40)
			}
		}, [4]Point{}},
		// A long line above the title block, and ink on either side of it.
		{"title block", func(box func(x0, y0, x1, y1 float64, v uint8)) {
			box(0, 2, 100, 2+thick, 40)
			box(0, 63, 100, 63+thick, 40)
			for x := 5.; x < 100; x += 12 {
				box(x, 63, x+pen, 73, 40)
				box(x+3, 68, x+7, 68+pen, 40)
				box(x+3, 20, x+3+pen, 45, 40)
			}
		}, [4]Point{}},
	} {
		for _, w := range []int{2000, 1000} {
			g := scanOf(w, w*3/4, c.draw)
			if b, ok := FindBrightPage(g); ok && c.page == ([4]Point{}) {
				t.Errorf("%s, %d wide: FindBrightPage gives %v", c.name, w, b)
			}
			q, ok := FindPage(g)
			if c.page == ([4]Point{}) {
				if ok {
					t.Errorf("%s at %d: a sheet at %.0f", c.name, w, q)
				}
				continue
			}
			want := c.page
			for i := range want {
				want[i] = Point{want[i].X * float64(w) / 100, want[i].Y * float64(w) / 100}
			}
			if e := cornerErr(q, want); !ok || e > 0.006*float64(w) {
				t.Errorf("%s at %d: found %v, %.1f px off", c.name, w, ok, e)
			}
		}
	}
}

// Lines on whatever a sheet lies on don't make its edge a line of the
// drawing, however light that is, and neither does a second sheet pushed
// against it: the edge has a shadow, or a gap from corner to corner.
func TestDrawnSidesOnLinedDesk(t *testing.T) {
	const w, h = 66., 46. // the sheet, in hundredths of the photo's width
	sin, cos := math.Sincos(0.035)
	lines := func(every, wide, dark float64) func(x, y float64) float64 {
		return func(x, y float64) float64 {
			if math.Mod(x, every) < wide || math.Mod(y, every) < wide {
				return -dark
			}
			return 0
		}
	}
	for _, c := range []struct {
		name        string
		desk, shade float64 // the desk's level and its share lost in the shadow
		under       func(x, y float64) float64
		second      bool // sheet, against the right side of the first one
	}{
		{"tiles", 234, 0.4, lines(11, 0.3, 45), false},
		{"dark joints", 234, 0.4, lines(7, 0.3, 150), false},
		{"pens", 234, 0.4, func(x, y float64) float64 {
			if x > 10 && x < 20 && math.Mod(y+x/20, 13) < 1 {
				return -160
			}
			return 0
		}, false},
		{"second sheet", 200, 0.25, func(x, y float64) float64 { return 0 }, true},
	} {
		for _, W := range []int{2000, 1000} {
			H := W * 3 / 4
			u := float64(W) / 100
			x0, y0 := (100-w)/2, (75-h)/2
			if c.second {
				x0 = 5
			}
			// on is the level at a place on a sheet whose left side is at 0,
			// or its shadow beside it, from 0 to 1.
			on := func(x, y float64) (v float64, paper bool) {
				if x >= 0 && x <= w && y >= 0 && y <= h {
					if math.Mod(y, 7) > 6.7 || math.Mod(x, 9) > 8.7 {
						return 45, true
					}
					return 236, true
				}
				return math.Exp(-math.Hypot(max(0, -x, x-w), max(0, -y, y-h)) / 0.5), false
			}
			g := image.NewGray(image.Rect(0, 0, W, H))
			for py := range H {
				for px := range W {
					x, y := (float64(px)+0.5)/u-x0, (float64(py)+0.5)/u-y0
					x, y = x*cos+y*sin, y*cos-x*sin
					v, paper := on(x, y)
					if !paper {
						dark := 1 - c.shade*v
						if v, paper = on(x-w-0.4, y-1); c.second && paper {
							v *= dark
						} else {
							v = (c.desk + c.under(float64(px)/u, float64(py)/u)) * dark
						}
					}
					g.Pix[py*W+px] = uint8(v + float64((px*7919+py*104729)%7) - 3)
				}
			}
			var q [4]Point
			for i, p := range [4]Point{{0, 0}, {w, 0}, {w, h}, {0, h}} {
				q[i] = Point{(x0 + p.X*cos - p.Y*sin) * u, (y0 + p.X*sin + p.Y*cos) * u}
			}
			if drawnSides(g, q) {
				t.Errorf("%s at %d: a side of the sheet is taken for a line", c.name, W)
			}
		}
	}
}
