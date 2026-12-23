//go:build windows

package window

import (
	"slices"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// TestWindowsLateDrag: the UI thread takes the drag's move and its release
// in one pass, so the button is up when the app calls StartDrag. The drag
// is dropped where the button went up (radgo #172), also when a click
// waits behind it (radgo #187). The mouse messages are
// posted, so the real pointer does not matter.
func TestWindowsLateDrag(t *testing.T) {
	for _, c := range []struct {
		name    string
		accept  string
		nowhere bool             // let go beside every window
		after   []uint32         // mouse messages at another place that wait behind the release
		raise   bool             // the source comes over the target after the release
		enter   func(e *lateEnv) // what the app does at the DropEnter
		drop    bool             // want a DropDrop on the target
		end     bool             // want a DragEndEvent
		action  DragAction
	}{
		{name: "taken", accept: MimeText, drop: true, end: true, action: DragCopy},
		{name: "then a click", accept: MimeText, after: []uint32{win32.WM_LBUTTONDOWN, win32.WM_LBUTTONUP}, drop: true, end: true, action: DragCopy},
		{name: "then a right click", accept: MimeText, after: []uint32{win32.WM_RBUTTONDOWN, win32.WM_RBUTTONUP}, drop: true, end: true, action: DragCopy},
		{name: "then a side button", accept: MimeText, after: []uint32{win32.WM_XBUTTONDOWN, win32.WM_XBUTTONUP}, drop: true, end: true, action: DragCopy},
		{name: "then a press", accept: MimeText, after: []uint32{win32.WM_LBUTTONDOWN}, drop: true, end: true, action: DragCopy},
		{name: "then the source in front", accept: MimeText, raise: true, drop: true, end: true, action: DragCopy},
		{name: "refused", end: true},
		{name: "nowhere", accept: MimeText, nowhere: true, end: true},
		{name: "target closes", accept: MimeText, enter: func(e *lateEnv) { e.to.Close() }, end: true},
		{name: "source closes", accept: MimeText, enter: func(e *lateEnv) { e.w.Close() }, drop: true},
		{name: "app closes", accept: MimeText, enter: func(e *lateEnv) { e.a.Close() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newLateEnv(t)
			ox, oy := int32(60), int32(40)
			if c.nowhere {
				ox, oy = -5000, -5000
			}
			var at, from win32.Point
			e.ui(func() {
				at = win32.ClientToScreen(e.toWW.hwnd, win32.Point{X: ox, Y: oy})
				from = win32.ScreenToClient(e.ww.hwnd, at)
				if !c.nowhere && e.ww.b.windowAt(at) != e.toWW {
					at = win32.Point{}
				}
			})
			if at == (win32.Point{}) {
				t.Skip("another window covers the target")
			}
			lp := func(x, y int32) uintptr { return uintptr(uint32(uint16(x)) | uint32(uint16(y))<<16) }
			post := func(msg uint32, wp, lp uintptr) {
				if err := win32.PostMessage(e.ww.hwnd, msg, wp, lp); err != nil {
					t.Fatal(err)
				}
			}
			post(win32.WM_LBUTTONDOWN, mkLButton, lp(10, 10))
			e.poll(100*time.Millisecond, func(Event) {})
			// Both wait in the queue before the app polls again.
			post(win32.WM_MOUSEMOVE, mkLButton, lp(from.X, from.Y))
			post(win32.WM_LBUTTONUP, 0, lp(from.X, from.Y))
			for _, m := range c.after {
				post(m, 0, lp(20, 30))
			}

			started, asked := false, false
			var drop *DropEvent
			var end *DragEndEvent
			handle := func(ev Event) {
				switch ev := ev.(type) {
				case PointerEvent:
					if !asked && (ev.Kind == PointerMove || ev.Kind == PointerEnter) && ev.X == float64(from.X)/e.w.Scale() {
						asked = true
						if c.raise { // as a click on it does
							e.ui(func() {
								win32.SetWindowPos(e.ww.hwnd, win32.HWND_TOP, at.X-100, at.Y-60, 0, 0, win32.SWP_NOSIZE|win32.SWP_NOACTIVATE)
								if over := e.ww.b.windowAt(at); over != e.ww {
									t.Error("the source did not come over the target")
								}
							})
						}
						started = e.w.StartDrag(map[string][]byte{MimeText: []byte("late"), MimePNG: testPNG(t)})
					}
				case DropEvent:
					if ev.Window != e.to {
						t.Errorf("%+v, want only the target's", ev)
					}
					if ev.Kind == DropEnter {
						// The image's file is for other apps (#119).
						if slices.Contains(ev.Mimes, MimeURIList) || !slices.Contains(ev.Mimes, MimePNG) {
							t.Errorf("offered %q, want the image and no file", ev.Mimes)
						}
						ev.Window.AcceptDrop(c.accept)
						if c.enter != nil {
							c.enter(e)
						}
					}
					if ev.Kind == DropDrop {
						drop = &ev
						if s := e.to.Scale(); ev.X != float64(ox)/s || ev.Y != float64(oy)/s {
							t.Errorf("dropped at %v,%v, want where the button went up", ev.X, ev.Y)
						}
					}
				case DragEndEvent:
					end = &ev
				}
			}
			// Closing a window can take seconds under Wine.
			for limit := time.Now().Add(10 * time.Second); end == nil && (drop == nil || c.end) && !e.a.closed && time.Now().Before(limit); {
				e.poll(10*time.Millisecond, handle)
			}
			e.poll(100*time.Millisecond, handle) // nothing more comes
			if !asked || !started {
				t.Fatalf("move seen %v, StartDrag %v", asked, started)
			}
			if (drop != nil) != c.drop || drop != nil && string(drop.Data) != "late" {
				t.Errorf("drop %+v, want one: %v", drop, c.drop)
			}
			if (end != nil) != c.end || end != nil && (end.Action != c.action || end.Kind != DragEndDropped || !end.ScreenKnown) {
				t.Errorf("end %+v, want one: %v, action %v", end, c.end, c.action)
			}
			if !c.end {
				return // the window is closed
			}
			// A drag of its own, of which the app is given the release.
			post(win32.WM_LBUTTONUP, 0, lp(20, 30)) // of "then a press"
			post(win32.WM_LBUTTONDOWN, mkLButton, lp(10, 10))
			post(win32.WM_LBUTTONUP, 0, lp(10, 10))
			ups := 0
			e.poll(200*time.Millisecond, func(ev Event) {
				if b, ok := ev.(ButtonEvent); ok && !b.Pressed {
					ups++
				}
			})
			if ups == 0 || len(e.ww.ups) == 0 {
				t.Errorf("the app was given %d releases, want its last press's", ups)
			}
			if e.w.StartDrag(map[string][]byte{MimeText: []byte("x")}) {
				t.Error("StartDrag took a drag whose release the app was given")
			}
		})
	}
}

// TestWindowsDropCloses: the app closes the window, or itself, when Drop
// asks it about the release point (radgo #172).
func TestWindowsDropCloses(t *testing.T) {
	for _, whole := range []bool{false, true} {
		e := newLateEnv(t)
		w, ww, b := e.to, e.toWW, e.ww.b
		eff := &struct{ v uint32 }{}
		done := make(chan struct{}) // Drop returned; eff is the UI thread's until then
		// The calls come from a window procedure under pump, as OLE's do.
		var caller win32.HWND
		e.ui(func() {
			data := newDataObject(t)
			setHGlobal(data, cfUnicodeText, utf16Bytes("hello"))
			run := uiCall(func() {
				defer close(done)
				defer comCall(data, dataObjRelease)
				b.oleEnter()
				defer b.oleExit()
				obj := ww.drop.obj
				comAddRef(obj)
				defer comRelease(obj)
				p := win32.ClientToScreen(ww.hwnd, win32.Point{X: 10, Y: 10})
				eff.v = dropEffectCopy
				targetEnter(obj, data, 0, p.X, p.Y, uintptr(unsafe.Pointer(eff)))
				if eff.v != dropEffectCopy {
					t.Error("DragEnter was refused")
				}
				targetDrop(obj, data, 0, p.X+50, p.Y+30, uintptr(unsafe.Pointer(eff)))
			})
			h, err := createWindow(run, func(tok uintptr) (win32.HWND, error) {
				return win32.CreateWindowEx(0, className, "caller", 0, 0, 0, 0, 0, 0, 0, b.inst, tok)
			})
			if err != nil {
				t.Error(err)
				return
			}
			caller = h
		})
		if err := win32.PostMessage(caller, uiCallMsg, 0, 0); err != nil {
			t.Fatal(err)
		}
		closed, dropped := false, false
		handle := func(ev Event) {
			d, ok := ev.(DropEvent)
			if !ok {
				return
			}
			switch d.Kind {
			case DropEnter:
				w.AcceptDrop(MimeText)
			case DropMove:
				closed = true
				if whole {
					e.a.Close()
				} else {
					w.Close()
				}
			case DropDrop:
				dropped = true
			}
		}
		for limit := time.Now().Add(10 * time.Second); !closed && time.Now().Before(limit); {
			e.poll(10*time.Millisecond, handle)
		}
		e.poll(100*time.Millisecond, handle)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("whole app %v: closed %v, Drop did not return", whole, closed)
		}
		if !closed || dropped || eff.v != dropEffectNone {
			t.Errorf("whole app %v: closed %v, dropped %v, effect %d; want no drop", whole, closed, dropped, eff.v)
		}
	}
}

// uiCall is a hidden window's handler that runs itself at uiCallMsg.
type uiCall func()

const uiCallMsg = win32.WM_APP + 77

func (f uiCall) handle(h win32.HWND, msg uint32, _, _ uintptr) (uintptr, bool) {
	if msg != uiCallMsg {
		return 0, false
	}
	f()
	win32.DestroyWindow(h)
	return 0, true
}

// lateEnv is an App with a window that drags and one beside it.
type lateEnv struct {
	a        *App
	w, to    *Window
	ww, toWW *winWindow
}

func newLateEnv(t *testing.T) *lateEnv {
	t.Helper()
	d := newDnDEnv(t)
	to, err := d.a.NewWindow(Options{Title: "late target", Width: 200, Height: 100, Positioned: true, ScreenX: 500, ScreenY: 300})
	if err != nil {
		t.Fatal(err)
	}
	if !d.w.SetScreenPosition(60, 60) {
		t.Fatal("the window did not move")
	}
	e := &lateEnv{a: d.a, w: d.w, to: to, ww: d.ww, toWW: to.be.(winWin).ww}
	for _, w := range []*Window{e.w, e.to} { // show them
		if fb := w.Framebuffer(); fb != nil {
			w.Present()
		}
	}
	// Other programs' windows, such as a terminal, must not cover them.
	e.ui(func() {
		for _, ww := range []*winWindow{e.ww, e.toWW} {
			win32.SetWindowPos(ww.hwnd, win32.HWND_TOPMOST, 0, 0, 0, 0, win32.SWP_NOMOVE|win32.SWP_NOSIZE|win32.SWP_NOACTIVATE)
		}
	})
	e.poll(200*time.Millisecond, func(Event) {})
	return e
}

func (e *lateEnv) ui(f func()) { e.w.be.(winWin).call(f) }

// poll runs the app for d, or until it closed.
func (e *lateEnv) poll(d time.Duration, f func(Event)) {
	for end := time.Now().Add(d); time.Now().Before(end) && !e.a.closed; {
		for ev := range e.a.PollTimeout(10 * time.Millisecond) {
			f(ev)
		}
	}
}
