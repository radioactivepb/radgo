//go:build windows

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// What an app asks of a hidden window waits for Show: ShowWindow would put it
// on the screen, and leaving fullscreen brought back the style of a window
// that shows.
func TestHiddenWindowStaysHidden(t *testing.T) {
	a := NewApp()
	if a.Err() != nil {
		t.Skip(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	pump := func() (evs []Event) {
		for end := time.Now().Add(200 * time.Millisecond); time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				evs = append(evs, e)
			}
		}
		return evs
	}
	h := w.be.(winWin).ww.hwnd
	for _, tc := range []struct {
		name       string
		before, do func()
		want       WindowState // after Show
	}{
		{"minimize", nil, w.Minimize, WindowState{}},
		{"maximize", nil, func() { w.SetMaximized(true) }, WindowState{Maximized: true}},
		{"restore", nil, func() { w.SetMaximized(false) }, WindowState{}},
		{"fullscreen", nil, func() { w.SetFullscreen(true) }, WindowState{Fullscreen: true}},
		{"leave fullscreen", nil, func() { w.SetFullscreen(false) }, WindowState{}},
		{"fullscreen and back", nil, func() { w.SetFullscreen(true); w.SetFullscreen(false) }, WindowState{}},
		{"leave fullscreen shown", func() { w.SetFullscreen(true) }, nil, WindowState{Fullscreen: true}},
		{"after it", func() { w.SetFullscreen(false) }, nil, WindowState{}},
	} {
		if tc.before != nil {
			tc.before()
			pump()
		}
		w.Hide()
		pump()
		if tc.do != nil {
			tc.do()
			pump()
		}
		if win32.IsWindowVisible(h) || w.focused {
			t.Errorf("%s: hidden, but on the screen %v, focused %v", tc.name, win32.IsWindowVisible(h), w.focused)
		}
		w.Show()
		pump()
		if !win32.IsWindowVisible(h) || w.State() != tc.want {
			t.Errorf("%s: after Show visible %v, state %+v, want %+v", tc.name, win32.IsWindowVisible(h), w.State(), tc.want)
		}
	}
	if cw, ch := w.Size(); cw != 300 || ch != 200 {
		t.Errorf("%dx%d in the end, want 300x200", cw, ch)
	}
}

// A button that is down in a window which is hidden or minimized is let go
// for the app: Windows leaves the capture with the window.
func TestHideReleasesButtons(t *testing.T) {
	a := NewApp()
	if a.Err() != nil {
		t.Skip(a.Err())
	}
	defer a.Close()
	for name, away := range map[string]func(*Window){"hide": (*Window).Hide, "minimize": (*Window).Minimize} {
		w, err := a.NewWindow(Options{Width: 300, Height: 200})
		if err != nil {
			t.Fatal(err)
		}
		h := w.be.(winWin)
		const at = 50 | 60<<16
		h.call(func() {
			h.ww.handle(h.ww.hwnd, win32.WM_MOUSEMOVE, 0, at)
			h.ww.handle(h.ww.hwnd, win32.WM_LBUTTONDOWN, 0, at)
		})
		away(w)
		var got []bool
		left := 0
		for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				switch e := e.(type) {
				case ButtonEvent:
					got = append(got, e.Pressed)
				case PointerEvent:
					if e.Kind == PointerLeave {
						left++
					}
				}
			}
		}
		if len(got) != 2 || !got[0] || got[1] || left != 1 {
			t.Errorf("%s: button events %v and %d leaves, want a press, a release and one leave", name, got, left)
		}
		w.Close()
	}
}
