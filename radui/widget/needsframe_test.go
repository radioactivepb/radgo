package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// needyHost is a window that can need a frame for itself, as one with a
// title bar that it draws.
type needyHost struct {
	*agedHost
	needs bool
	empty int // frames in which nothing of the Root changed
}

func (h *needyHost) NeedsFrame() bool { return h.needs }

func (h *needyHost) Present() error {
	h.needs = false
	return h.agedHost.Present()
}

func (h *needyHost) PresentDamage(rs ...gfx.Rect) error {
	h.needs = false
	if len(rs) == 0 {
		h.empty++
	}
	return h.agedHost.PresentDamage(rs...)
}

// The highlight of a title bar's button and a new title showed only when
// something else in the window changed (#340).
func TestRootWindowNeedsFrame(t *testing.T) {
	h := &needyHost{agedHost: newAgedHost(200, 100, 2)}
	r := NewRoot(h, testTheme(t, Light))
	r.SetContent(NewButton("Go", nil))
	frame := func() {
		t.Helper()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 { // both buffers hold a frame
		r.damageAll()
		frame()
	}
	want := gfx.NewSurface(h.shown.W, h.shown.H)
	copy(want.Pix, h.shown.Pix)
	n := h.presents
	if frame(); h.presents != n {
		t.Fatal("a frame that nobody needs")
	}
	for i := range 3 {
		h.needs = true
		if frame(); h.presents != n+i+1 || h.needs {
			t.Fatalf("%d presents, want %d", h.presents-n, i+1)
		}
		if d, at := diffPixels(h.shown, want); d > 0 {
			t.Errorf("frame %d: %d pixels differ, first %s", i, d, at)
		}
	}
	if h.empty != 3 {
		t.Errorf("%d of 3 frames said that nothing changed", h.empty)
	}
	if frame(); h.presents != n+3 {
		t.Error("goes on drawing")
	}
}
