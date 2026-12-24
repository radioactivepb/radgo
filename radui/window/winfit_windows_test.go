//go:build windows

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// workOf returns w's outer rectangle and the work area of its monitor.
func workOf(t *testing.T, w *Window) (r, work win32.Rect) {
	t.Helper()
	h := win32.HWND(w.Native())
	r, err := win32.GetWindowRect(h)
	if err != nil {
		t.Fatal(err)
	}
	mi, err := win32.GetMonitorInfo(win32.MonitorFromWindow(h, win32.MONITOR_DEFAULTTONEAREST))
	if err != nil {
		t.Fatal(err)
	}
	return r, mi.Work
}

// TestWinStartSizeE2E: a new window lies inside the work area whatever
// size it asks for, one that fits gets that size, and one with a
// position or an owner is not limited to it.
func TestWinStartSizeE2E(t *testing.T) {
	e := newWinE2E(t) // 400 by 300
	r, work := workOf(t, e.w)
	if w, h := e.w.Size(); w != 400 || h != 300 || fitWork(r, work) != r {
		t.Errorf("a window that fits is %dx%d at %v", w, h, r)
	}
	s := e.w.Scale()
	big := Options{Title: "big", Width: int(float64(work.Width())/s) + 200, Height: int(float64(work.Height())/s) + 100}
	mins := big
	mins.MinWidth, mins.MinHeight = big.Width-50, big.Height-50
	custom := big
	custom.CustomTitleBar = true
	for _, o := range []Options{big, mins, custom} {
		w, err := e.a.NewWindow(o)
		if err != nil {
			t.Fatal(err)
		}
		r, work := workOf(t, w)
		if fitWork(r, work) != r {
			t.Errorf("window %v (minimum %dx%d, custom title bar %v) is not inside the work area %v", r, o.MinWidth, o.MinHeight, o.CustomTitleBar, work)
		}
		cw, ch := w.Size()
		if rc, _ := win32.GetClientRect(win32.HWND(w.Native())); cw != logicalSize(int(rc.Width()), s) || ch != logicalSize(int(rc.Height()), s) {
			t.Errorf("Size is %dx%d, the client area %v", cw, ch, rc)
		}
		w.Close()
	}
	tall := Options{Width: 300, Height: big.Height, Positioned: true}
	owned := Options{Width: 300, Height: big.Height, Owner: e.w}
	for _, o := range []Options{tall, owned} {
		w, err := e.a.NewWindow(o)
		if err != nil {
			t.Fatal(err)
		}
		// Windows itself limits it, to the screen and its frame.
		if r, work := workOf(t, w); r.Height() <= work.Height() {
			t.Errorf("Positioned %v, owned %v: height %d was limited to the work area", o.Positioned, o.Owner != nil, r.Height())
		}
		w.Close()
	}
}

// TestWinMinSizeE2E: a smallest size larger than the work area does not
// keep a window, maximized or not, larger than the monitor.
func TestWinMinSizeE2E(t *testing.T) {
	e := newWinE2E(t)
	_, work := workOf(t, e.w)
	s := e.w.Scale()
	mw, mh := int(float64(work.Width())/s)+200, int(float64(work.Height())/s)+100
	if err := e.w.SetMinSize(mw, mh); err != nil {
		t.Fatal(err)
	}
	h := win32.HWND(e.w.Native())
	e.ui(func() {
		_ = win32.SetWindowPos(h, 0, work.Left, work.Top, 300, 200, win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
	})
	e.pump(100 * time.Millisecond)
	if r, work := workOf(t, e.w); r != work {
		t.Errorf("the smallest window is %v, want the work area %v", r, work)
	}
	e.w.SetMaximized(true)
	e.pump(300 * time.Millisecond)
	r, work := workOf(t, e.w)
	const frame = 40 // a maximized window hides its frame outside the work area
	if r.Width() > work.Width()+frame || r.Height() > work.Height()+frame {
		t.Errorf("maximized %v is larger than the work area %v", r, work)
	}
	e.w.SetMaximized(false)
	if err := e.w.SetMinSize(500, 350); err != nil {
		t.Fatal(err)
	}
	if err := e.w.SetSize(500, 350); err != nil {
		t.Fatal(err)
	}
	r, _ = workOf(t, e.w)
	e.ui(func() {
		_ = win32.SetWindowPos(h, 0, r.Left, r.Top, 200, 200, win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
	})
	if got, _ := workOf(t, e.w); got != r {
		t.Errorf("a smallest size that fits: %v, want %v", got, r)
	}
}
