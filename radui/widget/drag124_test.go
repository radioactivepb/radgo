package widget

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// A moving drag image leaves nothing behind: partial repaints give the
// same pixels as painting everything (#124).
func TestDragImageShadowRepaint(t *testing.T) {
	for _, scheme := range []Scheme{Light, Dark} {
		for _, scale := range []float64{1, 1.25, 2} {
			t.Run(fmt.Sprintf("scheme %v at %v", scheme, scale), func(t *testing.T) {
				host := newAgedHost(500, 320, 2)
				host.scale = scale
				r := NewRoot(host, testTheme(t, scheme))
				src := NewLabel("source")
				r.SetContent(Column(src).WithPadding(Pad(10)))
				frame := func(what string) {
					t.Helper()
					before := host.presents
					if err := r.Frame(); err != nil {
						t.Fatal(err)
					}
					if host.presents == before {
						return
					}
					want := gfx.NewSurface(host.shown.W, host.shown.H)
					r.Paint(want)
					if n, at := diffPixels(host.shown, want); n > 0 {
						t.Fatalf("%s: %d pixels differ from a full repaint, first at %s (repainted %v)",
							what, n, at, r.lastRects)
					}
				}
				frame("first")
				move(r, 15, 15)
				r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 15, Y: 15})
				d := &Drag{Source: src, Label: "dragged item", Count: 3}
				if !r.BeginDrag(d) {
					t.Fatal("BeginDrag failed")
				}
				frame("begin")
				// Far enough apart that one image's damage does not
				// cover what the last one left, in all four directions.
				for _, p := range []gfx.Point{{X: 40, Y: 40}, {X: 260, Y: 150}, {X: 40, Y: 240}, {X: 250.3, Y: 60.7}, {X: 251, Y: 130}, {X: 30, Y: 131}} {
					move(r, p.X, p.Y)
					frame(fmt.Sprintf("move to %v", p))
				}
				// A repaint that reaches only the shadow's edge draws it.
				b := r.dragImageRect(d)
				for _, edge := range []gfx.Rect{
					{X: b.X + 10, Y: b.Y + b.H + 8.5, W: 20, H: 2},
					{X: b.X - 9.5, Y: b.Y + 10, W: 1, H: 8},
					{X: b.X + b.W + 8.5, Y: b.Y + 10, W: 1, H: 8},
				} {
					r.damage(alignOut(edge, r.scale()))
					frame(fmt.Sprintf("repaint of %v beside %v", edge, b))
				}
				press(r, window.KeyEscape, 0)
				if r.Dragging() != nil {
					t.Fatal("Escape did not end the drag")
				}
				frame("end")
			})
		}
	}
}
