//go:build linux

package window

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// popupReqs returns the xdg_popup requests with opcode op.
func popupReqs(s *wlFake, op uint16) (rs []wlReq) {
	for _, r := range s.requests("xdg_popup") {
		if r.op == op {
			rs = append(rs, r)
		}
	}
	return rs
}

// draw draws a frame of w with either renderer and handles the answers.
func (f *renderFixture) draw(w *Window, cpu bool) {
	f.t.Helper()
	if cpu || w.BeginFrame() == nil {
		w.Framebuffer().Clear(gfx.RGB(1, 2, 3))
	}
	if err := w.Present(); err != nil {
		f.t.Fatal(err)
	}
}

// A popup over a window with no buffer waits for the window's first frame
// instead of ending the connection (#353); so does one over such a popup.
func TestPopupBeforeParent(t *testing.T) {
	for _, cpu := range []bool{false, true} {
		for _, again := range []bool{false, true} {
			f := newRenderFixture(t, renderWlOptions{}, Options{})
			if again { // Hide and Show in one turn, then a menu
				f.draw(f.w, cpu)
				f.events()
				f.w.Hide()
				f.w.Show()
			}
			p, err := f.w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 30, W: 60, H: 20}, Width: 80, Height: 40, Margin: 6})
			if err != nil {
				t.Fatal(err)
			}
			sub, err := p.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 20, Y: 60, W: 80, H: 10}, Side: PopupRight, Width: 50, Height: 30})
			if err != nil {
				t.Fatal(err)
			}
			if x, y := p.Position(); x != 14 || y != 44 {
				t.Errorf("popup guessed at %d,%d, want 14,44", x, y)
			}
			if x, y := sub.Position(); x != 100 || y != 60 {
				t.Errorf("submenu guessed at %d,%d, want 100,60", x, y)
			}
			if p.LockPointer() {
				t.Error("a waiting popup took the pointer lock")
			}
			// Frames drawn meanwhile by an app that doesn't ask are dropped.
			f.draw(p, cpu)
			f.events()
			if !p.FramePending() || !sub.FramePending() || f.a.Err() != nil {
				t.Fatalf("FramePending %v, %v while waiting; error %v", p.FramePending(), sub.FramePending(), f.a.Err())
			}
			f.draw(f.w, cpu)
			evs := f.events()
			if f.a.Err() != nil {
				t.Fatal(f.a.Err())
			}
			if !resized(evs, p) || !p.NeedsFrame() || p.FramePending() {
				t.Errorf("popup after its parent's frame: events %v, NeedsFrame %v, FramePending %v", evs, p.NeedsFrame(), p.FramePending())
			}
			if x, y := p.Position(); x != 4 || y != 14-f.ww.titleH() {
				t.Errorf("popup at %d,%d, not where the compositor put it", x, y)
			}
			if !sub.FramePending() {
				t.Error("the submenu didn't wait for the popup")
			}
			f.draw(p, cpu)
			if evs := f.events(); !resized(evs, sub) || sub.FramePending() || f.a.Err() != nil {
				t.Errorf("submenu: events %v, FramePending %v, error %v", evs, sub.FramePending(), f.a.Err())
			}
			f.draw(sub, cpu)
			f.events()
			if cpu != !sub.RendererInfo().GPU {
				t.Errorf("cpu %v: %+v", cpu, sub.RendererInfo())
			}
			sub.Close()
			p.Close()
			f.events()
			if f.a.Err() != nil {
				t.Fatal(f.a.Err())
			}
		}
	}
}

// While a popup waits it can be moved, resized and closed.
func TestPopupBeforeParentChanges(t *testing.T) {
	f := newRenderFixture(t, renderWlOptions{}, Options{})
	o := PopupOptions{Anchor: gfx.Rect{X: 20, Y: 30}, Width: 80, Height: 40, Margin: 6}
	gone, err := f.w.NewPopup(o)
	if err != nil {
		t.Fatal(err)
	}
	gone.Close()
	p, err := f.w.NewPopup(o)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Reposition(gfx.Rect{X: 50, Y: 40}, PopupBelow, 70, 30) {
		t.Fatal("Reposition refused")
	}
	x, y := p.Position()
	if w, h := p.Size(); x != 44 || y != 34 || w != 82 || h != 42 {
		t.Errorf("moved to %d,%d with %dx%d, want 44,34 with 82x42", x, y, w, h)
	}
	f.draw(f.w, true)
	// Its role is there now, its first configure not read yet.
	if p.be.(*wlWindow).popup == nil {
		t.Fatal("the popup was not opened with its parent's frame")
	}
	if !p.Reposition(gfx.Rect{X: 60, Y: 40}, PopupBelow, 90, 50) || len(popupReqs(f.s, 2)) != 0 {
		t.Fatal("Reposition refused, or sent before the first configure")
	}
	f.events()
	f.events()
	if n := len(popupReqs(f.s, 2)); n != 1 {
		t.Errorf("%d reposition requests, want 1", n)
	}
	var sizes [][2]uint32
	for _, r := range f.s.requests("xdg_positioner") {
		if r.op == 1 {
			sizes = append(sizes, [2]uint32{wle.Uint32(r.args), wle.Uint32(r.args[4:])})
		}
	}
	if !slices.Equal(sizes, [][2]uint32{{70, 30}, {90, 50}}) {
		t.Errorf("positioner sizes %v; the closed popup must send none", sizes)
	}
	if f.a.Err() != nil {
		t.Fatal(f.a.Err())
	}
}
