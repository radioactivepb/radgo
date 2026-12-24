package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// A ResizeEvent at the size the window has already draws the whole window
// again: on Wayland it is what follows Show, which brings back a window
// with nothing on it (#319).
func TestResizeEventAtSameSizePaints319(t *testing.T) {
	h := newTestHost(200, 100)
	r := NewRoot(h, testTheme(t, Light))
	r.SetContent(NewLabel("back"))
	frame := func() {
		t.Helper()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	frame()
	frame()
	n := h.presents
	frame()
	if h.presents != n {
		t.Fatal("an idle window was painted")
	}
	h.fb.Clear(gfx.Color{}) // as the new window's buffer
	r.Handle(window.ResizeEvent{Width: 200, Height: 100, FramebufferWidth: 200, FramebufferHeight: 100})
	if d := r.Deadline(); d != 0 {
		t.Errorf("Deadline %v after the event, want a frame now", d)
	}
	frame()
	if h.presents != n+1 {
		t.Fatalf("%d frames after a ResizeEvent at the same size, want 1", h.presents-n)
	}
	for _, p := range [][2]int{{0, 0}, {199, 99}, {100, 50}} {
		if h.fb.Pixel(p[0], p[1]) == (gfx.Color{}) {
			t.Errorf("nothing painted at %v", p)
		}
	}
}
