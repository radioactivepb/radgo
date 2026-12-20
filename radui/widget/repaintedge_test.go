package widget

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// Repainting a region whose left edge falls partway across a button
// gives the pixels of a full repaint. It once gave pixels one colour
// level off along the button's top and bottom edges at 1.25, 1.5 and
// 1.75 (and a few at 2): radlib image/gfx v0.5.0 summed coverage from
// where the clip cut a shape (fixed in radlib 281995d, issue #3).
// Frame repaints such regions whenever damage (grown by overflowMargin
// around a focus ring or shadow) starts inside a neighbouring button.
func TestPartialRepaintEdgeInsideButton(t *testing.T) {
	for _, scale := range []float64{1, 1.25, 1.5, 1.75, 2} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			host := newTestHost(200, 60)
			host.scale = scale
			r := NewRoot(host, testTheme(t, Light))
			b := NewButton("Button", nil)
			r.SetContent(Row(b).WithPadding(Pad(10)))
			r.Layout()
			w, h := int(200*scale+0.5), int(60*scale+0.5)
			full := gfx.NewSurface(w, h)
			r.Paint(full)
			br := b.WindowRect()
			for dx := 0.0; dx < br.W; dx += 1 / scale {
				c := gfx.NewSurface(w, h)
				r.Paint(c)
				region := alignOut(gfx.Rect{X: br.X + dx, W: 200 - br.X - dx, H: 60}, scale)
				r.paintRegion(c, region)
				if n, at := diffPixels(full, c); n > 0 {
					t.Fatalf("repainting from x=%v: %d pixels differ from a full repaint, first at %s", region.X, n, at)
				}
			}
		})
	}
}

// A region that holds a focused button's ring but not the row the
// button is in still repaints the ring: culling allows for
// overflowMargin around every widget, not just around Overflowers.
func TestPartialRepaintFocusRingBelowRow(t *testing.T) {
	host := newTestHost(200, 80)
	r := NewRoot(host, testTheme(t, Light))
	b := NewButton("Button", nil)
	r.SetContent(Column(Row(b), NewLabel("below")).WithPadding(Pad(10)))
	b.Focus()
	r.Layout()
	full := gfx.NewSurface(200, 80)
	r.Paint(full)
	c := gfx.NewSurface(200, 80)
	r.Paint(c)
	br := b.WindowRect()
	r.paintRegion(c, gfx.Rect{X: 0, Y: br.Y + br.H, W: 200, H: 4})
	if n, at := diffPixels(full, c); n > 0 {
		t.Fatalf("%d pixels differ from a full repaint, first at %s", n, at)
	}
}
