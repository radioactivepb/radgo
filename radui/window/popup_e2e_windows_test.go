//go:build windows

package window

import (
	"os"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx"
)

// End-to-end tests of Windows popups on a real desktop: placement at
// the edges of the work area, a submenu that must open to the left,
// a passive popup that lets clicks through, and dismissal. They run
// with RADUI_E2E=1 (the GitHub Windows jobs set it, radgo #36), and
// skip with a reason when the session has no interactive desktop.
//
//	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o window.exe ./radui/window
//	set RADUI_E2E=1
//	window.exe -test.v -test.run "TestWin.*E2E"

var (
	user32e2e             = win32.NewDLL("user32.dll")
	procWindowFromPoint   = user32e2e.Proc("WindowFromPoint")
	procOpenInputDesktop  = user32e2e.Proc("OpenInputDesktop")
	procCloseDesktop      = user32e2e.Proc("CloseDesktop")
	procGetAncestorE2E    = user32e2e.Proc("GetAncestor")
	procBringWindowToTopE = user32e2e.Proc("BringWindowToTop")
)

const (
	desktopReadObjects = 0x0001
	gaRoot             = 2
)

// winE2E is one test's app and top-level window.
type winE2E struct {
	t      *testing.T
	a      *App
	w      *Window
	closed map[*Window]bool // CloseEvents seen
}

// needWinE2E skips unless RADUI_E2E=1 and the session has an input
// desktop (a service session or a locked screen has none).
func needWinE2E(t *testing.T) {
	t.Helper()
	if os.Getenv("RADUI_E2E") != "1" {
		t.Skip("set RADUI_E2E=1 to open real windows on the Windows desktop")
	}
	h, _, err := procOpenInputDesktop.Call(0, 0, desktopReadObjects)
	if h == 0 {
		t.Skipf("no interactive desktop in this session (OpenInputDesktop: %v)", err)
	}
	procCloseDesktop.Call(h)
}

// newWinE2E opens an app and a 400x300 top-level window, shown and
// painted.
func newWinE2E(t *testing.T) *winE2E {
	t.Helper()
	needWinE2E(t)
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skipf("no Windows app: %v", err)
	}
	t.Cleanup(a.Close)
	w, err := a.NewWindow(Options{Title: "radui popup E2E", Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	e := &winE2E{t: t, a: a, w: w, closed: map[*Window]bool{}}
	e.paint(w, gfx.RGB(250, 250, 250))
	e.pump(200 * time.Millisecond)
	return e
}

// pump runs the event loop for d, recording CloseEvents.
func (e *winE2E) pump(d time.Duration) {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		for ev := range e.a.PollTimeout(20 * time.Millisecond) {
			if c, ok := ev.(CloseEvent); ok {
				e.closed[c.Window] = true
			}
		}
	}
}

// ui runs f on the backend's UI thread.
func (e *winE2E) ui(f func()) { e.w.be.(winWin).call(f) }

func (e *winE2E) paint(w *Window, c gfx.Color) {
	w.Framebuffer().Clear(c)
	if err := w.Present(); err != nil {
		e.t.Fatal(err)
	}
}

// popup opens a popup of parent, paints it and waits for it to show.
func (e *winE2E) popup(parent *Window, o PopupOptions) *Window {
	e.t.Helper()
	p, err := parent.NewPopup(o)
	if err != nil {
		e.t.Fatal(err)
	}
	e.pump(50 * time.Millisecond)
	e.paint(p, gfx.RGBA(0, 0, 200, 255))
	e.pump(150 * time.Millisecond)
	if !win32.IsWindowVisible(win32.HWND(p.Native())) {
		e.t.Fatal("popup not visible after Present")
	}
	return p
}

// work returns the work area of the monitor the window is on.
func (e *winE2E) work() win32.Rect {
	e.t.Helper()
	var mi win32.MonitorInfo
	var err error
	e.ui(func() {
		mi, err = win32.GetMonitorInfo(win32.MonitorFromWindow(win32.HWND(e.w.Native()), win32.MONITOR_DEFAULTTONEAREST))
	})
	if err != nil {
		e.t.Fatalf("GetMonitorInfo: %v", err)
	}
	return mi.Work
}

// moveTo moves the top-level window's outer rectangle to x, y.
func (e *winE2E) moveTo(x, y int32) {
	e.t.Helper()
	var err error
	e.ui(func() {
		err = win32.SetWindowPos(win32.HWND(e.w.Native()), 0, x, y, 0, 0,
			win32.SWP_NOSIZE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
	})
	if err != nil {
		e.t.Fatalf("SetWindowPos: %v", err)
	}
	e.pump(150 * time.Millisecond)
}

func (e *winE2E) windowRect(w *Window) win32.Rect {
	e.t.Helper()
	r, err := win32.GetWindowRect(win32.HWND(w.Native()))
	if err != nil {
		e.t.Fatalf("GetWindowRect: %v", err)
	}
	return r
}

// inner is a popup's window rectangle without its shadow margin.
func (e *winE2E) inner(p *Window) win32.Rect {
	r := e.windowRect(p)
	m := int32(float64(p.Margin())*p.Scale() + 0.5)
	return win32.Rect{Left: r.Left + m, Top: r.Top + m, Right: r.Right - m, Bottom: r.Bottom - m}
}

// clientOrigin is the top-level window's client origin on screen.
func (e *winE2E) clientOrigin() win32.Point {
	var o win32.Point
	e.ui(func() { o = win32.ClientToScreen(win32.HWND(e.w.Native()), win32.Point{}) })
	return o
}

// within reports whether r lies inside work, with tol pixels of
// rounding.
func within(r, work win32.Rect, tol int32) bool {
	return r.Left >= work.Left-tol && r.Top >= work.Top-tol && r.Right <= work.Right+tol && r.Bottom <= work.Bottom+tol
}

// windowFromPoint returns the root window under a screen point.
func windowFromPoint(x, y int32) win32.HWND {
	var r uintptr
	if unsafe.Sizeof(uintptr(0)) == 4 {
		r, _, _ = procWindowFromPoint.Call(uintptr(x), uintptr(y)) // POINT by value: two stack words
	} else {
		r, _, _ = procWindowFromPoint.Call(uintptr(uint64(uint32(x)) | uint64(uint32(y))<<32))
	}
	if r == 0 {
		return 0
	}
	root, _, _ := procGetAncestorE2E.Call(r, gaRoot)
	return win32.HWND(root)
}

// TestWinPopupEdgeE2E puts the window in the bottom-right corner of the
// work area and opens a popup below an anchor at its bottom-right
// corner: it must flip above the anchor and slide left, and stay in the
// work area (so never under the task bar). Position must match where
// Windows put it.
func TestWinPopupEdgeE2E(t *testing.T) {
	e := newWinE2E(t)
	work := e.work()
	wr := e.windowRect(e.w)
	e.moveTo(work.Right-wr.Width(), work.Bottom-wr.Height())
	ww, wh := e.w.Size()
	anchor := gfx.Rect{X: float64(ww - 70), Y: float64(wh - 30), W: 60, H: 20}
	p := e.popup(e.w, PopupOptions{Anchor: anchor, Width: 150, Height: 120, Margin: 8})
	defer p.Close()

	in := e.inner(p)
	org := e.clientOrigin()
	s := e.w.Scale()
	t.Logf("work %+v, scale %v, client origin %+v, popup inner %+v", work, s, org, in)
	if !within(in, work, 1) {
		t.Errorf("popup %+v is not inside the work area %+v", in, work)
	}
	anchorTop := org.Y + int32(anchor.Y*s)
	if in.Bottom > anchorTop+1 {
		t.Errorf("popup bottom %d is below the anchor's top %d: it did not flip", in.Bottom, anchorTop)
	}
	// Position is in the top-level's logical units, margin included.
	px, py := p.Position()
	r := e.windowRect(p)
	gx, gy := org.X+int32(float64(px)*s), org.Y+int32(float64(py)*s)
	if d := gx - r.Left; d < -2 || d > 2 {
		t.Errorf("Position x %d maps to screen %d, window at %d", px, gx, r.Left)
	}
	if d := gy - r.Top; d < -2 || d > 2 {
		t.Errorf("Position y %d maps to screen %d, window at %d", py, gy, r.Top)
	}
}

// TestWinSubmenuE2E opens a menu near the right edge of the work area
// and a submenu to its right: the submenu must open to the left of the
// menu and stay in the work area. The popups do not grab, so a change
// of foreground window on the runner does not close them.
func TestWinSubmenuE2E(t *testing.T) {
	e := newWinE2E(t)
	work := e.work()
	wr := e.windowRect(e.w)
	e.moveTo(work.Right-wr.Width(), work.Top+50)
	ww, _ := e.w.Size()
	menu := e.popup(e.w, PopupOptions{Anchor: gfx.Rect{X: float64(ww - 90), Y: 10, W: 80, H: 20},
		Width: 120, Height: 100, Margin: 6})
	defer menu.Close()
	mx, my := menu.Position()
	m := float64(menu.Margin())
	sub := e.popup(menu, PopupOptions{Anchor: gfx.Rect{X: float64(mx) + m, Y: float64(my) + m + 20, W: 120, H: 20},
		Side: PopupRight, Width: 100, Height: 80, Margin: 6})
	defer sub.Close()

	mi, si := e.inner(menu), e.inner(sub)
	t.Logf("work %+v, menu %+v, submenu %+v", work, mi, si)
	if !within(si, work, 1) || !within(mi, work, 1) {
		t.Errorf("menu %+v or submenu %+v is not inside the work area %+v", mi, si, work)
	}
	if si.Right > mi.Left+2 {
		t.Errorf("submenu right edge %d is past the menu's left edge %d: it did not open to the left", si.Right, mi.Left)
	}
}

// TestWinPassivePopupE2E checks that a passive popup (a tooltip) is not
// hit by the pointer, so a click reaches the window below, while a
// normal popup is.
func TestWinPassivePopupE2E(t *testing.T) {
	e := newWinE2E(t)
	work := e.work()
	e.moveTo(work.Left+100, work.Top+100)
	top := win32.HWND(e.w.Native())
	e.ui(func() { procBringWindowToTopE.Call(uintptr(top)) })
	e.pump(100 * time.Millisecond)

	solid := e.popup(e.w, PopupOptions{Anchor: gfx.Rect{X: 20, Y: 20, W: 40, H: 20}, Width: 100, Height: 40})
	defer solid.Close()
	tip := e.popup(e.w, PopupOptions{Anchor: gfx.Rect{X: 20, Y: 150, W: 40, H: 20}, Width: 100, Height: 40, Passive: true})
	defer tip.Close()

	center := func(r win32.Rect) (int32, int32) { return (r.Left + r.Right) / 2, (r.Top + r.Bottom) / 2 }
	sx, sy := center(e.inner(solid))
	if got := windowFromPoint(sx, sy); got != win32.HWND(solid.Native()) {
		if got != top {
			t.Skipf("another window (%#x) covers the test window on this desktop", got)
		}
		t.Errorf("WindowFromPoint over a normal popup = the owner %#x, want the popup %#x", got, solid.Native())
	}
	tx, ty := center(e.inner(tip))
	switch got := windowFromPoint(tx, ty); got {
	case top:
	case win32.HWND(tip.Native()):
		t.Errorf("WindowFromPoint over a passive popup = the popup %#x, want the owner %#x", got, top)
	default:
		t.Skipf("another window (%#x) covers the test window on this desktop", got)
	}
}

// TestWinPopupDismissE2E activates another window while a grabbing
// popup is open: the popup gets a CloseEvent and hides.
func TestWinPopupDismissE2E(t *testing.T) {
	e := newWinE2E(t)
	top := win32.HWND(e.w.Native())
	var fg win32.HWND
	e.ui(func() { win32.SetForegroundWindow(top); fg = win32.GetForegroundWindow() })
	e.pump(100 * time.Millisecond)
	if fg != top {
		t.Skipf("the test window cannot become the foreground window here (foreground is %#x)", fg)
	}
	menu := e.popup(e.w, PopupOptions{Anchor: gfx.Rect{X: 20, Y: 20, W: 60, H: 20}, Width: 120, Height: 80, Grab: true})
	defer menu.Close()

	other, err := e.a.NewWindow(Options{Title: "radui popup E2E: other", Width: 200, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	e.paint(other, gfx.RGB(200, 250, 200))
	e.ui(func() { win32.SetForegroundWindow(win32.HWND(other.Native())); fg = win32.GetForegroundWindow() })
	e.pump(200 * time.Millisecond)
	if fg != win32.HWND(other.Native()) {
		t.Skipf("could not activate a second window (foreground is %#x)", fg)
	}
	if !e.closed[menu] {
		t.Error("no CloseEvent for the grabbing popup after another window was activated")
	}
	if win32.IsWindowVisible(win32.HWND(menu.Native())) {
		t.Error("the grabbing popup is still visible after another window was activated")
	}
}

// TestWinPopupMinimizeE2E minimizes the owner of an open popup and
// restores it: the popup is dismissed, and Windows must not show it
// again on the restore.
func TestWinPopupMinimizeE2E(t *testing.T) {
	e := newWinE2E(t)
	p := e.popup(e.w, PopupOptions{Anchor: gfx.Rect{X: 20, Y: 20, W: 60, H: 20}, Width: 120, Height: 80})
	defer p.Close()
	ph, top := win32.HWND(p.Native()), win32.HWND(e.w.Native())

	e.w.Minimize()
	e.pump(300 * time.Millisecond)
	var iconic bool
	e.ui(func() { iconic = win32.IsIconic(top) })
	if !iconic {
		t.Skip("the window did not minimize on this desktop")
	}
	if !e.closed[p] {
		t.Error("no CloseEvent for the popup after the owner was minimized")
	}
	e.ui(func() { win32.ShowWindow(top, win32.SW_RESTORE) })
	e.pump(300 * time.Millisecond)
	if !win32.IsWindowVisible(top) {
		t.Fatal("the owner did not restore")
	}
	if win32.IsWindowVisible(ph) {
		t.Error("the dismissed popup is visible again after the owner was restored")
	}
}
