//go:build linux

package window

import (
	"fmt"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/lostkey"
)

// TestX11E2E drives the X11 backend against a real X server, such as
// Xvfb, with RADUI_E2E=1 and DISPLAY set:
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run X11E2E ./window
//
// It runs once with MIT-SHM and once with core PutImage. A second
// connection plays the window manager and the user: it reads pixels back,
// resizes and closes the window, and types and clicks through XTEST.
func TestX11E2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server (the supported target; Xwayland under a tiling compositor fails the resize step)")
	}
	for _, mode := range []string{"shm", "putimage"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "shm" && os.Getenv("RADUI_X11_NOSHM") != "" {
				t.Skip("RADUI_X11_NOSHM is set")
			}
			if mode == "putimage" {
				t.Setenv("RADUI_X11_NOSHM", "1")
			}
			x11E2E(t, mode == "shm")
		})
	}
}

func x11E2E(t *testing.T, wantShm bool) {
	t.Setenv("RADUI_BACKEND", "x11")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	xb := a.be.(*x11Backend)
	if got := xb.shm != nil; got != wantShm {
		t.Fatalf("MIT-SHM in use = %v, want %v", got, wantShm)
	}
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()

	w, err := a.NewWindow(Options{Title: "radui x11 ✓", Width: 200, Height: 150, AppID: "radui-test"})
	if err != nil {
		t.Fatal(err)
	}
	if w.Scale() != 1 {
		t.Fatalf("scale %v without Xft.dpi", w.Scale())
	}
	id := uint32(w.Native())
	var got []Event
	// waitFor polls until ok accepts an event, collecting them all.
	waitFor := func(what string, ok func(Event) bool) Event {
		t.Helper()
		end := time.Now().Add(3 * time.Second)
		for time.Now().Before(end) {
			for e := range a.PollTimeout(50 * time.Millisecond) {
				got = append(got, e)
				if ok(e) {
					return e
				}
			}
		}
		t.Fatalf("no %s; events: %#v", what, got)
		return nil
	}
	settle := func() {
		t.Helper()
		end := time.Now().Add(3 * time.Second)
		for w.FramePending() && time.Now().Before(end) {
			for range a.PollTimeout(20 * time.Millisecond) {
			}
		}
		if w.FramePending() {
			t.Fatal("frame never completed")
		}
	}
	pixel := func(x, y int) [3]byte {
		t.Helper()
		b, err := ctl.GetImage(id, int16(x), int16(y), 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		return [3]byte{b[2], b[1], b[0]}
	}

	// Let the window map and take its first Expose, which a later frame
	// would otherwise repaint in full.
	for end := time.Now().Add(200 * time.Millisecond); time.Now().Before(end); {
		for e := range a.PollTimeout(20 * time.Millisecond) {
			got = append(got, e)
		}
	}
	// A full frame, then a damaged rectangle.
	fb := w.Framebuffer()
	if fw, fh := w.FramebufferSize(); fb.W != fw || fb.H != fh {
		t.Fatalf("framebuffer %dx%d, want %dx%d", fb.W, fb.H, fw, fh)
	}
	fb.Clear(gfx.RGB(255, 0, 0))
	if err := w.Present(); err != nil {
		t.Fatal(err)
	}
	settle()
	if p := pixel(100, 75); p != [3]byte{255, 0, 0} {
		t.Fatalf("pixel after Present = %v, want red (x errors %d %v, scale %v, size %v)", p, xb.c.AsyncErrors, xb.c.LastAsync, w.Scale(), fmt.Sprint(w.FramebufferSize()))
	}
	fb = w.Framebuffer()
	if age := w.FramebufferAge(); age != 1 {
		t.Fatalf("FramebufferAge = %d, want 1", age)
	}
	fb.Clear(gfx.RGB(0, 0, 255)) // the whole buffer, but only a corner is damaged
	if err := w.PresentDamage(gfx.Rect{X: 0, Y: 0, W: 10, H: 10}); err != nil {
		t.Fatal(err)
	}
	settle()
	if p := pixel(5, 5); p != [3]byte{0, 0, 255} {
		t.Fatalf("damaged pixel = %v, want blue", p)
	}
	if p := pixel(100, 75); p != [3]byte{255, 0, 0} {
		t.Fatalf("undamaged pixel = %v, want red still", p)
	}

	// Title.
	netName, _ := ctl.InternAtom("_NET_WM_NAME", false)
	if p, err := ctl.GetProperty(id, netName, 256); err != nil || string(p.Value) != "radui x11 ✓" {
		t.Fatalf("_NET_WM_NAME = %q, %v", p.Value, err)
	}
	if p, err := ctl.GetProperty(id, x11.AtomWMName, 256); err != nil || string(p.Value) != "radui x11 ?" {
		t.Fatalf("WM_NAME = %q, %v", p.Value, err)
	}
	w.SetTitle("renamed")
	ctl.Sync()
	time.Sleep(50 * time.Millisecond)
	for range a.PollTimeout(0) {
	}
	if p, _ := ctl.GetProperty(id, netName, 256); string(p.Value) != "renamed" {
		t.Fatalf("_NET_WM_NAME after SetTitle = %q", p.Value)
	}

	// A resize from outside.
	ctl.ConfigureWindow(id, x11.Values{{Bit: x11.ConfigWidth, Val: 320}, {Bit: x11.ConfigHeight, Val: 240}})
	ctl.Flush()
	waitFor("ResizeEvent to 320x240", func(e Event) bool {
		r, ok := e.(ResizeEvent)
		return ok && r.Width == 320 && r.Height == 240 && r.FramebufferWidth == 320
	})
	if fb := w.Framebuffer(); fb.W != 320 || w.FramebufferAge() != 0 {
		t.Fatalf("after resize: framebuffer width %d age %d", fb.W, w.FramebufferAge())
	}
	w.Framebuffer().Clear(gfx.RGB(0, 255, 0))
	w.Present()
	settle()
	if p := pixel(300, 220); p != [3]byte{0, 255, 0} {
		t.Fatalf("pixel after resize = %v, want green", p)
	}

	// Input through XTEST, with the window focused.
	ctl.SetInputFocus(id)
	ctl.FakeInput(x11.EvMotionNotify, 0, 40, 30)
	ctl.Flush()
	waitFor("focus", func(e Event) bool { f, ok := e.(FocusEvent); return ok && f.Focused })
	waitFor("pointer at 40,30", func(e Event) bool {
		p, ok := e.(PointerEvent)
		return ok && p.X == 40 && p.Y == 30
	})
	ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
	ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
	ctl.FakeInput(x11.EvButtonPress, 5, 0, 0)
	ctl.FakeInput(x11.EvButtonRelease, 5, 0, 0)
	ctl.FakeInput(x11.EvButtonPress, 6, 0, 0)
	ctl.FakeInput(x11.EvButtonRelease, 6, 0, 0)
	ctl.Flush()
	waitFor("left release", func(e Event) bool {
		b, ok := e.(ButtonEvent)
		return ok && b.Button == ButtonLeft && !b.Pressed && b.X == 40
	})
	waitFor("scroll down", func(e Event) bool { s, ok := e.(ScrollEvent); return ok && s.DY == 1 && s.DX == 0 })
	waitFor("scroll left", func(e Event) bool { s, ok := e.(ScrollEvent); return ok && s.DX == -1 })

	kcA, kcShift := x11FindKey(xb, 'a'), x11FindKey(xb, 0xffe1)
	if kcA == 0 || kcShift == 0 {
		t.Fatal("no keycode for a or Shift_L")
	}
	ctl.FakeInput(x11.EvKeyPress, kcA, 0, 0)
	ctl.FakeInput(x11.EvKeyRelease, kcA, 0, 0)
	ctl.FakeInput(x11.EvKeyPress, kcShift, 0, 0)
	ctl.FakeInput(x11.EvKeyPress, kcA, 0, 0)
	ctl.FakeInput(x11.EvKeyRelease, kcA, 0, 0)
	ctl.FakeInput(x11.EvKeyRelease, kcShift, 0, 0)
	ctl.Flush()
	waitFor("KeyA press", func(e Event) bool {
		k, ok := e.(KeyEvent)
		return ok && k.Key == KeyA && k.Pressed && k.Code == uint32(kcA)-8
	})
	waitFor("text a", func(e Event) bool { x, ok := e.(TextEvent); return ok && x.Text == "a" })
	waitFor("shifted KeyA", func(e Event) bool {
		k, ok := e.(KeyEvent)
		return ok && k.Key == KeyA && k.Pressed && k.Mods&ModShift != 0
	})
	waitFor("text A", func(e Event) bool { x, ok := e.(TextEvent); return ok && x.Text == "A" })

	// The keypad with Num Lock on types (#276), and off again it does not.
	kcNum, kc7 := x11FindKey(xb, 0xff7f), x11FindKey(xb, 0xff95)
	if kcNum == 0 || kc7 == 0 {
		t.Fatal("no keycode for Num_Lock or KP_Home")
	}
	tap := func(kc byte) {
		ctl.FakeInput(x11.EvKeyPress, kc, 0, 0)
		ctl.FakeInput(x11.EvKeyRelease, kc, 0, 0)
		ctl.Flush()
	}
	seven := func(e Event) bool {
		if x, ok := e.(TextEvent); ok {
			t.Errorf("text %q before the KP7 press", x.Text)
		}
		k, ok := e.(KeyEvent)
		return ok && k.Key == KeyKP7 && k.Pressed
	}
	tap(kcNum)
	tap(kc7)
	waitFor("KeyKP7 with Num Lock", seven)
	waitFor("text 7", func(e Event) bool { x, ok := e.(TextEvent); return ok && x.Text == "7" })
	tap(kcNum)
	tap(kc7)
	waitFor("KeyKP7 without Num Lock", seven)
	tap(kcA)
	waitFor("text a, none for the keypad", func(e Event) bool {
		x, ok := e.(TextEvent)
		if ok && x.Text != "a" {
			t.Errorf("text %q", x.Text)
		}
		return ok
	})

	// The focus goes with a key down: its release is made up. The user's
	// own releases before it are not.
	ctl.FakeInput(x11.EvKeyPress, kcA, 0, 0)
	ctl.Sync()
	ctl.SetInputFocus(ctl.Screen().Root)
	ctl.Flush()
	waitFor("KeyA let go with the focus", func(e Event) bool {
		k, ok := e.(KeyEvent)
		if ok && !k.Pressed && k.Key != KeyA && lostkey.Is(e) {
			t.Errorf("%+v is marked as made up", e)
		}
		return ok && lostkey.Is(e) && k.Key == KeyA
	})
	ctl.FakeInput(x11.EvKeyRelease, kcA, 0, 0)
	ctl.SetInputFocus(id)
	ctl.Flush()

	// Xft.dpi 192 makes the scale 2; the pixel size stays.
	ctl.ChangeProperty(ctl.Screen().Root, x11.AtomResourceManager, x11.AtomString, 8, []byte("Xft.dpi:\t192\n"))
	ctl.Flush()
	defer func() { ctl.DeleteProperty(ctl.Screen().Root, x11.AtomResourceManager); ctl.Sync() }()
	waitFor("scale 2", func(e Event) bool { s, ok := e.(ScaleEvent); return ok && s.Scale == 2 })
	waitFor("logical 160x120", func(e Event) bool {
		r, ok := e.(ResizeEvent)
		return ok && r.Width == 160 && r.Height == 120 && r.FramebufferWidth == 320
	})

	// WM_DELETE_WINDOW, as a window manager sends it.
	protos, _ := ctl.InternAtom("WM_PROTOCOLS", false)
	del, _ := ctl.InternAtom("WM_DELETE_WINDOW", false)
	ctl.SendEvent(false, id, 0, x11.ClientMessage(id, protos, del, 0))
	ctl.Flush()
	waitFor("CloseEvent", func(e Event) bool { c, ok := e.(CloseEvent); return ok && c.Window == w })
	w.Close()
	if a.Running() || a.Err() != nil {
		t.Fatalf("after Close: running %v, err %v", a.Running(), a.Err())
	}
	if xb.c.AsyncErrors != 0 {
		t.Fatalf("%d X errors, last %v", xb.c.AsyncErrors, xb.c.LastAsync)
	}
}

// x11FindKey returns a keycode whose first keysym is sym.
func x11FindKey(b *x11Backend, sym uint32) uint8 {
	for kc := int(b.keys.min); kc < 256; kc++ {
		if col := b.keys.column(uint8(kc)); len(col) > 0 && col[0] == sym {
			return uint8(kc)
		}
	}
	return 0
}
