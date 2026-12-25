//go:build windows

package window

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// The moves that get DoDragDrop's loop going stop at the first tick, never
// reach the app, and none is left when the drag is over (#592).
func TestWindowsDragNudge(t *testing.T) {
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skip(err)
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "radui nudge", Width: 200, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	poll := func(d time.Duration, f func(Event)) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(5 * time.Millisecond) {
				f(e)
			}
		}
	}
	poll(200*time.Millisecond, func(Event) {})
	b := a.be.(winApp).b
	h := win32.HWND(w.Native())
	d := &winDrag{ww: w.be.(winWin).ww, buttons: mkLButton}
	b.ui.call(func() { // as in runDrag, with the loop of DoDragDrop
		b.running = d
		d.nudge.start(h, d.buttons)
		defer func() { d.nudge.stop(); b.running = nil }()
		next := func(within time.Duration) bool {
			for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(time.Millisecond) {
				var m win32.Msg
				for win32.PeekMessage(&m, h, win32.WM_MOUSEMOVE, win32.WM_MOUSEMOVE, win32.PM_REMOVE) {
					if d.nudge.is(m.Message, m.WParam, m.LParam) {
						win32.DispatchMessage(&m)
						return true
					}
				}
			}
			return false
		}
		if !next(5*time.Second) || !next(5*time.Second) {
			t.Error("no move comes")
		}
		win32.SendMessage(h, win32.WM_TIMER, dragTimer, 0)
		next(100 * time.Millisecond) // one that was on its way
		if next(200 * time.Millisecond) {
			t.Error("moves come after the first tick")
		}
		d.nudge.ticked.Store(false)
		d.nudge.stop()
		d.nudge.start(h, d.buttons)
		time.Sleep(100 * time.Millisecond) // several wait in the queue at the end
	})
	poll(200*time.Millisecond, func(e Event) {
		if e, ok := e.(PointerEvent); ok {
			t.Errorf("%+v for a move of ours", e)
		}
	})
}

// A drag begins with one move of the mouse, which then stands still: the app
// goes on, as it does when the mouse stands still later (#592). It uses the
// real mouse.
func TestWindowsDragStillE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1; it uses the mouse")
	}
	testutil.NeedMouse(t)
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "radui drag still", Width: 400, Height: 300, Positioned: true, ScreenX: 200, ScreenY: 150})
	if err != nil {
		t.Fatal(err)
	}
	h := win32.HWND(w.Native())
	const asyncWindowPos = 0x4000 // SWP_ASYNCWINDOWPOS: our UI thread runs only while the app polls
	win32.SetWindowPos(h, win32.HWND_TOPMOST, 0, 0, 0, 0, win32.SWP_NOMOVE|win32.SWP_NOSIZE|asyncWindowPos)
	at := func(k testutil.MouseType, x int32) {
		o := win32.ClientToScreen(h, win32.Point{X: x, Y: 60})
		testutil.PostMouse(k, float64(o.X), float64(o.Y))
	}
	pressed, began, dropped, ends := false, false, false, 0
	var longest time.Duration
	run := func(d time.Duration) {
		longest = 0
		last := time.Now()
		for end := last.Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				switch e := e.(type) {
				case ButtonEvent:
					pressed = e.Pressed
				case PointerEvent:
					switch {
					case pressed && !began && e.Kind == PointerMove:
						began = w.StartDrag(map[string][]byte{MimeText: []byte("x")})
					case began && ends == 0 && e.Kind != PointerLeave:
						t.Errorf("%+v during the drag", e)
					}
				case DropEvent:
					dropped = dropped || e.Kind == DropDrop
					if e.Kind == DropEnter || e.Kind == DropMove {
						w.AcceptDrop(MimeText)
					}
				case DragEndEvent:
					ends++
				}
			}
			now := time.Now()
			longest = max(longest, now.Sub(last))
			last = now
		}
	}
	run(300 * time.Millisecond)
	at(testutil.MouseMove, 60)
	run(100 * time.Millisecond)
	at(testutil.MouseDown, 60)
	defer at(testutil.MouseUp, 100)
	run(150 * time.Millisecond)
	at(testutil.MouseMove, 80)
	// The hand on the mouse doesn't wait for the app, so that a drag that
	// stands still ends.
	quiet := time.Second
	rescue := time.AfterFunc(3*quiet, func() { at(testutil.MouseMove, 81) })
	run(quiet)
	rescue.Stop()
	if !began {
		t.Fatal("no drag")
	}
	// Starting OLE's drag took a slow virtual machine 770 ms once. Without the
	// fix it is three times quiet.
	const starts, most = 2 * time.Second, 300 * time.Millisecond
	if longest > starts {
		t.Errorf("the app stood still for %v when the drag began", longest)
	}
	for x := int32(82); x <= 100; x += 2 {
		at(testutil.MouseMove, x)
		run(20 * time.Millisecond)
	}
	if run(quiet); longest > most {
		t.Errorf("the app stood still for %v later in the drag", longest)
	}
	at(testutil.MouseUp, 100)
	if run(500 * time.Millisecond); !dropped || ends != 1 {
		t.Errorf("dropped %v, %d ends, want a drop and one end", dropped, ends)
	}
}

// The button goes up right after the move that begins the drag, while the first
// move of ours may still say that it is held: the drag ends at once (#592). It
// uses the real mouse.
func TestWindowsDragQuickReleaseE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1; it uses the mouse")
	}
	testutil.NeedMouse(t)
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "radui drag release", Width: 400, Height: 300, Positioned: true, ScreenX: 200, ScreenY: 150})
	if err != nil {
		t.Fatal(err)
	}
	h := win32.HWND(w.Native())
	const asyncWindowPos = 0x4000 // SWP_ASYNCWINDOWPOS: our UI thread runs only while the app polls
	win32.SetWindowPos(h, win32.HWND_TOPMOST, 0, 0, 0, 0, win32.SWP_NOMOVE|win32.SWP_NOSIZE|asyncWindowPos)
	at := func(k testutil.MouseType, x int32) {
		o := win32.ClientToScreen(h, win32.Point{X: x, Y: 60})
		testutil.PostMouse(k, float64(o.X), float64(o.Y))
	}
	defer at(testutil.MouseUp, 80)
	// How long after StartDrag the button goes up.
	for _, wait := range []time.Duration{0, 5 * time.Millisecond, 10 * time.Millisecond, 15 * time.Millisecond, 30 * time.Millisecond} {
		var ended time.Time
		up := make(chan time.Time, 1)
		pressed, began, ends := false, false, 0
		run := func(d time.Duration) {
			for end := time.Now().Add(d); time.Now().Before(end); {
				for e := range a.PollTimeout(10 * time.Millisecond) {
					switch e := e.(type) {
					case ButtonEvent:
						pressed = e.Pressed
					case PointerEvent:
						if pressed && !began && e.Kind == PointerMove {
							began = w.StartDrag(map[string][]byte{MimeText: []byte("x")})
							go func() {
								time.Sleep(wait)
								at(testutil.MouseUp, 80)
								up <- time.Now()
							}()
						}
					case DragEndEvent:
						ends++
						ended = time.Now()
					}
				}
			}
		}
		run(200 * time.Millisecond)
		at(testutil.MouseMove, 60)
		run(100 * time.Millisecond)
		at(testutil.MouseDown, 60)
		run(150 * time.Millisecond)
		at(testutil.MouseMove, 80)
		rescue := time.AfterFunc(3*time.Second, func() { at(testutil.MouseMove, 81) })
		run(time.Second)
		rescue.Stop()
		if !began {
			t.Fatalf("released after %v: no drag", wait)
		}
		released := <-up
		if ends != 1 || ended.Sub(released) > 300*time.Millisecond {
			t.Errorf("released after %v: %d ends, %v later, want one at once", wait, ends, ended.Sub(released))
		}
	}
}
