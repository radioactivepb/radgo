package widget

import "testing"

type needsHost struct {
	*testHost
	needs bool
}

func (h *needsHost) NeedsFrame() bool { return h.needs }

func (h *needsHost) Present() error {
	h.needs = false
	return h.testHost.Present()
}

// A window that wants a frame of its own, such as for the title bar that
// package window draws, gets one although no widget changed (#288).
func TestFrameForWindow288(t *testing.T) {
	h := &needsHost{testHost: newTestHost(200, 100)}
	r := NewRoot(h, testTheme(t, Light))
	r.SetContent(NewLabel("still"))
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
	h.needs = true // the close button under the pointer, or a new title
	frame()
	if h.presents != n+1 {
		t.Fatalf("%d frames for a window that needs one, want 1", h.presents-n)
	}
	frame()
	if h.presents != n+1 {
		t.Fatal("painted again without need")
	}
}
