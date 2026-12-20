package widget

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// wholeDevice reports whether v logical pixels is a whole number of
// device pixels at scale s.
func wholeDevice(v, s float64) bool {
	d := v * s
	return math.Abs(d-math.Round(d)) < 1e-6
}

// Scrolled to the end at a fractional scale, ScrollView.Offset and
// TextArea.Offset are still whole device pixels, as their docs say, and
// the end is within one device pixel of the content's bottom.
func TestScrollEndWholeDevicePixels(t *testing.T) {
	for _, scale := range []float64{1.25, 1.5, 1.75} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			host := newTestHost(300, 200)
			host.scale = scale
			r := NewRoot(host, testTheme(t, Light))
			var rows []Widget
			for i := 0; i < 401; i++ {
				// Heights that add up to a size no scale divides.
				rows = append(rows, WithSize(&swatch{c: gfx.RGB(90, 90, 200)}, 0, 11.7))
			}
			sv := NewScrollView(Column(rows...))
			sv.Grow = 1
			area := NewTextArea()
			area.SetText(strings.Repeat("line of text\n", 300))
			area.Grow = 1
			r.SetContent(Row(sv, area))
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			for _, c := range []struct {
				name string
				s    *scrollState
				to   func(gfx.Point)
				off  func() gfx.Point
			}{
				{"ScrollView.ScrollTo", &sv.s, sv.ScrollTo, sv.Offset},
				{"TextArea.ScrollTo", &area.s, area.ScrollTo, area.Offset},
				{"ScrollView wheel", &sv.s, func(p gfx.Point) { sv.s.scrollBy(p, false) }, sv.Offset},
				{"TextArea wheel", &area.s, func(p gfx.Point) { area.s.scrollBy(p, false) }, area.Offset},
			} {
				c.to(gfx.Point{})
				c.to(gfx.Point{Y: 1e7})
				end := c.s.content.H - c.s.view.H
				if c.s == &sv.s && wholeDevice(end, scale) {
					t.Fatalf("%s: the test needs content whose end is not a whole device pixel (%v)", c.name, end)
				}
				off := c.off().Y
				if !wholeDevice(off, scale) {
					t.Errorf("%s: offset at the end is %v (%v device pixels), want whole device pixels", c.name, off, off*scale)
				}
				if off > end || end-off >= 1/scale {
					t.Errorf("%s: offset at the end is %v, want within one device pixel below %v", c.name, off, end)
				}
				if err := r.Frame(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// A smooth scroll toward a target that is not a whole device pixel (a
// track click pages by 90% of the view) settles and stops animating.
func TestScrollSmoothSettles(t *testing.T) {
	for _, scale := range []float64{1, 1.25, 1.5, 1.75} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			host := newTestHost(300, 200)
			host.scale = scale
			r := NewRoot(host, testTheme(t, Light))
			now := time.Unix(1e9, 0)
			r.clock = func() time.Time { return now }
			var rows []Widget
			for i := 0; i < 400; i++ {
				rows = append(rows, WithSize(&swatch{c: gfx.RGB(90, 90, 200)}, 0, 11.7))
			}
			sv := NewScrollView(Column(rows...))
			sv.Grow = 1
			r.SetContent(sv)
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			for _, d := range []float64{sv.s.view.H * 0.9, 3, 1e7, -sv.s.view.H * 0.9} {
				sv.s.scrollBy(gfx.Point{Y: d}, true)
				for i := 0; sv.s.stopAnim != nil; i++ {
					if i > 600 {
						t.Fatalf("scrolling by %v: still animating after 10 s at offset %v (target %v)", d, sv.s.off, sv.s.target)
					}
					now = now.Add(time.Second / 60)
					if err := r.Frame(); err != nil {
						t.Fatal(err)
					}
				}
				if !wholeDevice(sv.s.off.Y, scale) {
					t.Errorf("scrolling by %v: settled at %v, want whole device pixels", d, sv.s.off.Y)
				}
			}
		})
	}
}
