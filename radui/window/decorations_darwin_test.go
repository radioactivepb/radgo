package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestCocoaDecorationsZoomE2E takes the title bar away while the window is
// maximized and restores it by its zoom button, which goes past SetMaximized:
// the content has its floating size again all the same.
func TestCocoaDecorationsZoomE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "zoom", Width: 420, Height: 310})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		check := func(what string, max bool, ww, wh int) {
			t.Helper()
			pump(a, 700*time.Millisecond)
			gw, gh := w.Size()
			t.Logf("%s: content %dx%d, frame %v, maximized %v", what, gw, gh, cw.win.SendRect("frame"), w.State().Maximized)
			if w.State().Maximized != max || ww > 0 && (gw != ww || gh != wh) {
				t.Errorf("%s: content %dx%d, maximized %v, want %dx%d, %v", what, gw, gh, w.State().Maximized, ww, wh, max)
			}
		}
		check("opened", false, 420, 310)
		top := func() float64 {
			f := cw.win.SendRect("frame")
			return f.Origin.Y + f.Size.H
		}
		at := top()
		var titled darwin.Size // of the maximized content, under the title bar
		for _, on := range []bool{false, true} {
			cw.win.Send("performZoom:", darwin.ID(0))
			check("zoomed", true, 0, 0)
			if !on {
				titled = cw.view.SendRect("frame").Size
			}
			w.SetDecorations(on)
			check("title bar changed", true, 0, 0)
			if got := cw.view.SendRect("frame").Size; (got == titled) != on {
				t.Errorf("title bar %v: the maximized content is %v, with one it was %v", on, got, titled)
			}
			if on {
				cw.win.Send("performZoom:", darwin.ID(0))
			} else {
				cw.win.Send("zoom:", darwin.ID(0)) // without a title bar the button is hidden
			}
			check("restored", false, 420, 310)
			if y := top(); y != at {
				t.Errorf("the top edge moved from %v to %v", at, y)
			}
		}
	})
}
