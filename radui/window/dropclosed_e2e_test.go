//go:build linux

package window

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/wltest"
)

// The popup under a drag goes away, with or without its window, and the button
// is released there: the drag ends all the same. "hide, drop" has the drag over
// the window itself, which must not get the drop once it is hidden.
func TestWaylandDropClosedE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 on a hidden Wayland desktop")
	}
	for _, how := range []string{"close", "refuse, close", "hide", "hide, drop"} {
		a := NewApp()
		if a.Err() != nil {
			t.Fatal(a.Err())
		}
		w, err := a.NewWindow(Options{Title: "drop closed", Width: 900, Height: 600})
		if err != nil {
			t.Fatal(err)
		}
		u, err := wltest.NewPointer(1280, 800)
		if err != nil {
			t.Skip(err)
		}
		var pop *Window
		began, over, ends := false, false, 0
		dropped := false
		pump := func(ms int) {
			for end := time.Now().Add(time.Duration(ms) * time.Millisecond); time.Now().Before(end); {
				for e := range a.PollTimeout(5 * time.Millisecond) {
					switch e := e.(type) {
					case PointerEvent:
						if e.Kind == PointerMove && pop != nil && !began {
							began = w.StartDrag(map[string][]byte{MimeText: []byte("x")})
						}
					case DropEvent:
						dropped = dropped || e.Kind == DropDrop
						if how == "hide, drop" && e.Window == w && w.Visible() {
							over = true
							w.AcceptDrop(MimeText)
						}
						if e.Window == pop {
							over = true
							if how != "refuse, close" {
								pop.AcceptDrop(MimeText)
							}
						}
					case DragEndEvent:
						ends++
					}
				}
				for _, x := range a.windows {
					if x.NeedsFrame() && !x.FramePending() {
						x.Framebuffer().Clear(gfx.RGB(9, 99, 200))
						x.Present()
					}
				}
			}
		}
		w.SetMaximized(true) // so that its place is known
		pump(500)
		pop, err = w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 400, Y: 200, W: 40, H: 20}, Width: 400, Height: 300})
		if err != nil {
			t.Fatal(err)
		}
		pump(200)
		u.MoveTo(200, 400)
		pump(50)
		u.Button(0x110, true)
		pump(50)
		to := uint32(600)
		if how == "hide, drop" {
			to = 300 // short of the popup
		}
		for x := uint32(200); x <= to; x += 10 {
			u.MoveTo(x, 400)
			pump(10)
		}
		pump(100)
		if how == "hide" || how == "hide, drop" {
			w.Hide()
		} else {
			pop.Close()
		}
		pump(100)
		u.Button(0x110, false)
		pump(700)
		if !began || !over || ends != 1 || dropped {
			t.Errorf("%s: began %v, over the target %v, dropped %v, %d ends, want no drop and one end", how, began, over, dropped, ends)
		}
		u.Close()
		a.Close()
	}
}
