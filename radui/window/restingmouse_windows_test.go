package window

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Windows sends a mouse move for a mouse at rest when a window over it
// changes. The app gets no event for it.
func TestRestingMouse(t *testing.T) {
	a := NewApp()
	if a.Err() != nil {
		t.Skip(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for range a.PollTimeout(200 * time.Millisecond) {
	}
	h := w.be.(winWin)
	const at, on = 50 | 60<<16, 51 | 60<<16
	h.call(func() {
		// In one go: the leave that Windows posts for a pointer that is
		// not really over the window comes after these.
		for _, m := range []struct {
			msg uint32
			lp  uintptr
		}{
			{win32.WM_MOUSEMOVE, at},
			{win32.WM_MOUSEMOVE, at},
			{win32.WM_MOUSEMOVE, on},
			{win32.WM_MOUSEMOVE, on},
			{win32.WM_MOUSELEAVE, 0},
			{win32.WM_MOUSEMOVE, on}, // back in, where it left
		} {
			h.ww.handle(h.ww.hwnd, m.msg, 0, m.lp)
		}
	})
	var got []PointerKind
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
		for e := range a.PollTimeout(10 * time.Millisecond) {
			if p, ok := e.(PointerEvent); ok {
				got = append(got, p.Kind)
			}
		}
	}
	want := []PointerKind{PointerEnter, PointerMove, PointerLeave, PointerEnter}
	if len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Errorf("pointer events %v, want %v", got, want)
	}
}
