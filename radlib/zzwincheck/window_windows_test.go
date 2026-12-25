package zzwincheck

import (
	"context"
	"image/color"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/idle"
	"git.radon.win/radon/radgo/radlib/sys/launcher"
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/window"
)

var (
	user32           = win32.NewDLL("user32.dll")
	procSetCursorPos = user32.Proc("SetCursorPos")
	procMouseEvent   = user32.Proc("mouse_event")
	procWindowFrom   = user32.Proc("WindowFromPoint")
	procGetClip      = user32.Proc("GetClipCursor")
)

const (
	mouseeventfMove     = 0x0001
	mouseeventfLeftDown = 0x0002
	mouseeventfLeftUp   = 0x0004
	wmGetIcon           = 0x007F
)

// pump runs the app for d: it draws the windows that need it and hands
// every event to each.
func pump(a *window.App, d time.Duration, each func(window.Event), wins ...*window.Window) {
	for end := time.Now().Add(d); ; {
		for _, w := range wins {
			if w.NeedsFrame() {
				fb := w.Framebuffer()
				for i := range fb.Pix {
					fb.Pix[i] = 0xc0
				}
				w.Present()
			}
		}
		left := time.Until(end)
		if left <= 0 {
			return
		}
		for ev := range a.PollTimeout(min(left, 20*time.Millisecond)) {
			if each != nil {
				each(ev)
			}
		}
	}
}

// whilePumping runs f, which sends messages to a window of a's, on
// another goroutine while this one runs the app: the window's thread
// answers only then.
func whilePumping(t *testing.T, a *window.App, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	for end := time.Now().Add(15 * time.Second); ; {
		select {
		case <-done:
			return
		default:
		}
		if time.Now().After(end) {
			t.Fatalf("HUNG: %s did not return within 15 s", what)
		}
		pump(a, 20*time.Millisecond, nil)
	}
}

func newApp(t *testing.T) *window.App {
	t.Helper()
	a := window.NewApp()
	if err := a.Err(); err != nil {
		t.Fatal("window.NewApp:", errText(err))
	}
	return a
}

func newWindow(t *testing.T, a *window.App, title string) *window.Window {
	t.Helper()
	w, err := a.NewWindow(window.Options{Title: title, Width: 640, Height: 480})
	if err != nil {
		t.Fatal("NewWindow:", errText(err))
	}
	pump(a, time.Second, nil, w)
	ww, wh := w.Size()
	t.Logf("window %q: %dx%d, scale %g, visible %v, focused %v", title, ww, wh, w.Scale(), w.Visible(), w.Focused())
	return w
}

func inFront(w *window.Window) bool { return uintptr(win32.GetForegroundWindow()) == w.Native() }

func TestWindowSetIcon(t *testing.T) {
	isolated(t, 90*time.Second, func(t *testing.T) {
		needDesktop(t)
		a := newApp(t)
		defer a.Close()
		w := newWindow(t, a, "zzwincheck icon")
		icons := func() (small, big uintptr) {
			h := win32.HWND(w.Native())
			whilePumping(t, a, "WM_GETICON", func() {
				small = win32.SendMessage(h, wmGetIcon, 0, 0)
				big = win32.SendMessage(h, wmGetIcon, 1, 0)
			})
			return
		}
		red := color.NRGBA{R: 0xd0, A: 0xff}
		err := w.SetIcon(square(16, red), square(32, red), square(48, red), square(256, red))
		pump(a, 300*time.Millisecond, nil, w)
		small, big := icons()
		t.Logf("SetIcon(16,32,48,256): %s; WM_GETICON small set %v, big set %v", errText(err), small != 0, big != 0)
		if err != nil || small == 0 || big == 0 {
			t.Error("the icon was not set")
		}
		err = w.SetIcon(square(64, red)) // replaces, freeing the old handles
		pump(a, 300*time.Millisecond, nil, w)
		s2, b2 := icons()
		t.Logf("SetIcon(64): %s; small set %v, big set %v", errText(err), s2 != 0, b2 != 0)
		if err != nil || s2 == 0 || b2 == 0 {
			t.Error("the second icon was not set")
		}
		err = w.SetIcon()
		pump(a, 300*time.Millisecond, nil, w)
		small, big = icons()
		t.Logf("SetIcon(): %s; small set %v, big set %v", errText(err), small != 0, big != 0)
		if err != nil || small != 0 || big != 0 {
			t.Error("the icon was not removed")
		}
	})
}

func TestWindowMaxSize(t *testing.T) {
	isolated(t, 90*time.Second, func(t *testing.T) {
		needDesktop(t)
		a := newApp(t)
		defer a.Close()
		w := newWindow(t, a, "zzwincheck max size")
		h := win32.HWND(w.Native())
		if m, ok := w.Monitor(); ok {
			t.Logf("monitor: %+v", m)
		}
		sizes := func(what string) (int, int) {
			pump(a, 500*time.Millisecond, nil, w)
			ww, wh := w.Size()
			rc, err := win32.GetClientRect(h)
			t.Logf("%s: Size %dx%d, client rectangle %dx%d px (err %s)", what, ww, wh, rc.Width(), rc.Height(), errText(err))
			return ww, wh
		}
		near := func(got, want int) bool { return got >= want-1 && got <= want+1 }

		err := w.SetMaxSize(400, 300)
		t.Log("SetMaxSize(400, 300):", errText(err))
		sizes("after SetMaxSize, before SetSize")
		err = w.SetSize(700, 500)
		t.Log("SetSize(700, 500):", errText(err))
		if ww, wh := sizes("after SetSize"); !near(ww, 400) || !near(wh, 300) {
			t.Errorf("SetSize went to %dx%d, want the limit 400x300", ww, wh)
		}
		// SetSize clamps before it asks Windows. Ask Windows directly
		// too, so that the limit the window itself answers is seen.
		var serr error
		whilePumping(t, a, "SetWindowPos", func() {
			serr = win32.SetWindowPos(h, 0, 0, 0, 2000, 1500, win32.SWP_NOMOVE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
		})
		t.Log("SetWindowPos(2000x1500 px):", errText(serr))
		if ww, wh := sizes("after SetWindowPos past the limit"); ww > 401 || wh > 301 {
			t.Errorf("Windows let the window grow to %dx%d past the maximum 400x300", ww, wh)
		}
		err = w.SetMaxSize(0, 0)
		t.Log("SetMaxSize(0, 0):", errText(err))
		err = w.SetSize(700, 500)
		t.Log("SetSize(700, 500):", errText(err))
		if ww, wh := sizes("limit lifted"); !near(ww, 700) || !near(wh, 500) {
			t.Errorf("without a limit SetSize gave %dx%d, want 700x500", ww, wh)
		}
	})
}

func TestWindowRequestAttention(t *testing.T) {
	isolated(t, 90*time.Second, func(t *testing.T) {
		needDesktop(t)
		a := newApp(t)
		defer a.Close()
		w1 := newWindow(t, a, "zzwincheck attention 1")
		w2 := newWindow(t, a, "zzwincheck attention 2")
		ok := w2.Activate("")
		pump(a, 500*time.Millisecond, nil, w1, w2)
		t.Logf("second window: Activate %v; in front: first %v, second %v", ok, inFront(w1), inFront(w2))
		got := w1.RequestAttention()
		t.Logf("RequestAttention on the window behind: %v (flashes: %v)", got, !inFront(w1))
		if !got {
			t.Error("RequestAttention = false")
		}
		pump(a, 2*time.Second, nil, w1, w2)
		if got := w2.RequestAttention(); !got {
			t.Error("RequestAttention on the second window = false")
		} else {
			t.Log("RequestAttention on the second window: true")
		}
		w2.Hide()
		pump(a, 500*time.Millisecond, nil, w1)
		got = w2.RequestAttention()
		t.Log("RequestAttention on a hidden window:", got)
		if got {
			t.Error("want false for a hidden window")
		}
	})
}

func clipRect() (r win32.Rect) {
	procGetClip.Call(uintptr(unsafe.Pointer(&r)))
	return r
}

// focus gets w the keyboard focus, by Activate or else by a click in the
// middle of it, made only when the pointer is over w itself.
func focus(t *testing.T, a *window.App, w *window.Window) bool {
	t.Helper()
	ok := w.Activate("")
	pump(a, time.Second, nil, w)
	t.Logf("Activate: %v; focused %v, in front %v", ok, w.Focused(), inFront(w))
	if w.Focused() && inFront(w) {
		return true
	}
	r, err := win32.GetWindowRect(win32.HWND(w.Native()))
	if err != nil {
		return false
	}
	x, y := (r.Left+r.Right)/2, (r.Top+r.Bottom)/2
	procSetCursorPos.Call(uintptr(x), uintptr(y))
	var under uintptr
	whilePumping(t, a, "WindowFromPoint", func() {
		if unsafe.Sizeof(uintptr(0)) == 8 {
			var v uint64 = uint64(uint32(x)) | uint64(uint32(y))<<32
			under, _, _ = procWindowFrom.Call(uintptr(v))
		} else {
			under, _, _ = procWindowFrom.Call(uintptr(x), uintptr(y))
		}
	})
	if under != w.Native() {
		t.Log("another window is at our window's middle; not clicking")
		return false
	}
	procMouseEvent.Call(mouseeventfLeftDown, 0, 0, 0, 0)
	procMouseEvent.Call(mouseeventfLeftUp, 0, 0, 0, 0)
	pump(a, time.Second, nil, w)
	t.Logf("after a click: focused %v, in front %v", w.Focused(), inFront(w))
	return w.Focused() && inFront(w)
}

// TestWindowPointerLock locks and unlocks the pointer, checks the cursor
// clip and the relative motion of a few injected mouse moves, and that
// losing the focus ends the lock.
func TestWindowPointerLock(t *testing.T) {
	isolated(t, 90*time.Second, func(t *testing.T) {
		needDesktop(t)
		a := newApp(t)
		defer a.Close()
		w := newWindow(t, a, "zzwincheck pointer lock")
		old, oerr := win32.GetCursorPos()
		if oerr == nil {
			defer procSetCursorPos.Call(uintptr(old.X), uintptr(old.Y))
		}
		if !focus(t, a, w) {
			locked, err := idle.Locked(context.Background())
			t.Logf("screen locked: %v (err %s); LockPointer without focus: %v", locked, errText(err), w.LockPointer())
			t.Skip("could not give the window the keyboard focus: pointer lock not testable")
		}
		defer w.UnlockPointer()

		var events []bool
		var dx, dy float64
		moves := 0
		each := func(ev window.Event) {
			switch e := ev.(type) {
			case window.PointerLockEvent:
				if e.Window == w {
					events = append(events, e.Locked)
				}
			case window.RelativeMotionEvent:
				moves++
				dx, dy = dx+e.DX, dy+e.DY
			}
		}
		before := clipRect()
		ok := w.LockPointer()
		pump(a, 500*time.Millisecond, each, w)
		held := clipRect()
		t.Logf("LockPointer: %v; PointerLocked %v; events %v; clip before %+v, now %dx%d px", ok, w.PointerLocked(), events, before, held.Width(), held.Height())
		if !ok || !w.PointerLocked() || len(events) == 0 || !events[0] {
			t.Fatal("the pointer lock did not take effect")
		}
		if held.Width() != 1 || held.Height() != 1 {
			t.Error("the cursor is not clipped to one pixel")
		}
		for range 5 {
			if !inFront(w) {
				break
			}
			procMouseEvent.Call(mouseeventfMove, 10, 5, 0, 0)
			pump(a, 100*time.Millisecond, each, w)
		}
		pump(a, 500*time.Millisecond, each, w)
		t.Logf("after 5 injected moves of (10, 5): %d RelativeMotionEvent(s), sum (%.1f, %.1f)", moves, dx, dy)
		if moves == 0 || dx <= 0 || dy <= 0 {
			t.Error("no relative motion came")
		}
		events = nil
		w.UnlockPointer()
		pump(a, 500*time.Millisecond, each, w)
		after := clipRect()
		t.Logf("UnlockPointer: PointerLocked %v; events %v; clip %+v", w.PointerLocked(), events, after)
		if w.PointerLocked() || len(events) != 1 || events[0] {
			t.Error("the lock did not end")
		}
		if after != before {
			t.Error("the cursor clip was not restored")
		}

		events = nil
		if !w.LockPointer() {
			t.Fatal("second LockPointer = false")
		}
		// Not newWindow: the events that come with it are wanted.
		w2, err := a.NewWindow(window.Options{Title: "zzwincheck takes focus", Width: 320, Height: 240})
		if err != nil {
			t.Fatal("NewWindow:", errText(err))
		}
		w2.Activate("")
		pump(a, time.Second, each, w, w2)
		t.Logf("another window of ours in front %v: PointerLocked %v; events %v; clip %+v", inFront(w2), w.PointerLocked(), events, clipRect())
		if inFront(w2) && (w.PointerLocked() || len(events) < 2 || events[len(events)-1] || clipRect() != before) {
			t.Error("losing the focus did not end the lock")
		}
	})
}

// TestLauncherTaskbar shows a count, progress and urgency on the task bar
// button of the test's own window; only errors can be read back. The
// calls are made from the app's goroutine, as package widget/tray's users
// make them, so a deadlock with the window's thread shows as a hang.
func TestLauncherTaskbar(t *testing.T) {
	isolated(t, 90*time.Second, func(t *testing.T) {
		needDesktop(t)
		a := newApp(t)
		defer a.Close()
		w := newWindow(t, a, "zzwincheck launcher")
		other := newWindow(t, a, "zzwincheck launcher front")
		other.Activate("")
		pump(a, time.Second, nil, w, other)
		t.Logf("window with the badge is behind: %v", !inFront(w))

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := launcher.New(ctx, &launcher.Options{})
		t.Log("New with no Window:", errText(err))
		if err == nil {
			t.Error("New with no Window did not fail")
		}
		e, err := launcher.New(ctx, &launcher.Options{Window: w.Native()})
		if err != nil {
			t.Fatal("New:", errText(err))
		}
		step := func(what string, f func() error) {
			t.Log("calling", what)
			err := f()
			t.Logf("%s: %s", what, errText(err))
			if err != nil {
				t.Errorf("%s: %s", what, errText(err))
			}
			pump(a, 500*time.Millisecond, nil, w, other)
		}
		step("SetCount(3)", func() error { return e.SetCount(3) })
		step("SetCount(150)", func() error { return e.SetCount(150) })
		step("SetProgress(0.4)", func() error { return e.SetProgress(0.4) })
		step("SetProgress(1)", func() error { return e.SetProgress(1) })
		step("SetUrgent(true)", func() error { return e.SetUrgent(true) })
		step("SetUrgent(false)", func() error { return e.SetUrgent(false) })
		step("SetProgress(-1)", func() error { return e.SetProgress(-1) })
		step("SetCount(0)", func() error { return e.SetCount(0) })
		step("SetCount(7)", func() error { return e.SetCount(7) })
		step("SetUrgent(true) again", func() error { return e.SetUrgent(true) })
		step("Close", e.Close)
		err = e.SetCount(1)
		t.Log("SetCount after Close:", errText(err))
		if err != launcher.ErrClosed {
			t.Error("want launcher.ErrClosed")
		}
	})
}
