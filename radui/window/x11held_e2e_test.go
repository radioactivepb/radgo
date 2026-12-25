//go:build linux

package window

import (
	"errors"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/radui/gfx"
)

// x11User plays the user with XTEST.
type x11User struct{ c *x11.Conn }

func newX11User() (*x11User, error) {
	c, err := x11.Dial()
	if err != nil {
		return nil, err
	}
	if x, err := c.QueryExtension("XTEST"); err != nil || !x.Present {
		c.Close()
		return nil, errors.New("no XTEST")
	}
	return &x11User{c}, nil
}

func (u *x11User) MoveTo(x, y uint32) error {
	u.c.FakeInput(x11.EvMotionNotify, 0, int16(x), int16(y))
	return u.c.Sync()
}

func (u *x11User) Button(b uint32, pressed bool) error {
	ev := uint8(x11.EvButtonRelease)
	if pressed {
		ev = x11.EvButtonPress
	}
	u.c.FakeInput(ev, uint8(b-0x110+1), 0, 0)
	return u.c.Sync()
}

func (u *x11User) Key(code uint32, pressed bool) error {
	ev := uint8(x11.EvKeyRelease)
	if pressed {
		ev = x11.EvKeyPress
	}
	u.c.FakeInput(ev, uint8(code+8), 0, 0)
	return u.c.Sync()
}

func (u *x11User) Close() { u.c.Close() }

// A window that is minimized or hidden with a button down on it hears of the
// release all the same: ButtonEvent promises one for every press. The
// server ends the press's grab then, and sends the release to nobody.
func TestX11PressUnmappedE2E(t *testing.T) {
	needX11E2E(t)
	for _, away := range []bool{false, true} {
		a := NewApp()
		if a.Err() != nil {
			t.Fatal(a.Err())
		}
		w, err := a.NewWindow(Options{Title: "held", Width: 300, Height: 200, Positioned: true, ScreenX: 100, ScreenY: 100})
		if err != nil {
			t.Fatal(err)
		}
		u, err := newX11User()
		if err != nil {
			t.Skip(err)
		}
		var got []bool
		pump := func(d time.Duration) {
			for end := time.Now().Add(d); time.Now().Before(end); {
				for e := range a.PollTimeout(10 * time.Millisecond) {
					if e, ok := e.(ButtonEvent); ok {
						got = append(got, e.Pressed)
					}
				}
			}
		}
		pump(300 * time.Millisecond)
		u.MoveTo(200, 200)
		u.Button(0x110, true)
		pump(100 * time.Millisecond)
		if away {
			u.MoveTo(700, 600)
			pump(100 * time.Millisecond)
		}
		w.Minimize()
		pump(300 * time.Millisecond)
		u.Button(0x110, false)
		pump(300 * time.Millisecond)
		if len(got) != 2 || !got[0] || got[1] {
			t.Errorf("pointer away %v: button events %v, want a press and a release", away, got)
		}
		u.Close()
		a.Close()
	}
}

// A press on the app's window that closes its menu is let go outside the
// window: the release and the motion before it still come. The press came
// under the menu's grab, which ends with the menu.
func TestX11PressClosesMenuE2E(t *testing.T) {
	needX11E2E(t)
	for _, core := range []string{"", "1"} {
		t.Setenv("RADUI_X11_NOXI2", core)
		a := NewApp()
		if a.Err() != nil {
			t.Fatal(a.Err())
		}
		w, err := a.NewWindow(Options{Title: "menu", Width: 300, Height: 200, Positioned: true, ScreenX: 100, ScreenY: 100})
		if err != nil {
			t.Fatal(err)
		}
		u, err := newX11User()
		if err != nil {
			t.Skip(err)
		}
		var menu *Window
		var got []bool
		moved := false
		pump := func(d time.Duration) {
			for end := time.Now().Add(d); time.Now().Before(end); {
				for e := range a.PollTimeout(10 * time.Millisecond) {
					switch e := e.(type) {
					case ButtonEvent:
						if e.Window != w {
							t.Errorf("button event for the menu: %+v", e)
						}
						got = append(got, e.Pressed)
						if menu != nil {
							menu.Close()
							menu = nil
						}
					case PointerEvent:
						moved = moved || e.Window == w && e.Kind == PointerMove && e.X > 400
					}
				}
			}
		}
		pump(300 * time.Millisecond)
		u.MoveTo(200, 200)
		pump(100 * time.Millisecond)
		if menu, err = w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 20, H: 20}, Width: 60, Height: 40, Grab: true}); err != nil {
			t.Fatal(err)
		}
		menu.Framebuffer().Clear(gfxWhite)
		menu.Present()
		pump(200 * time.Millisecond)
		u.Button(0x110, true)
		pump(200 * time.Millisecond)
		u.MoveTo(700, 600)
		pump(100 * time.Millisecond)
		u.Button(0x110, false)
		pump(200 * time.Millisecond)
		if len(got) != 2 || !got[0] || got[1] || !moved {
			t.Errorf("core %q: button events %v, motion outside %v; want a press, motion and a release", core, got, moved)
		}
		if a.be.(*x11Backend).heldGrab != nil {
			t.Error("the pointer is still held after the release")
		}
		u.Close()
		a.Close()
	}
}

// The press that closed a menu starts a drag, or locks the pointer. The grab
// that kept the pointer for its release ends with the button, also when
// Escape has ended the drag before, and never takes the lock's.
func TestX11HeldGrabEndsE2E(t *testing.T) {
	needX11E2E(t)
	for _, core := range []string{"", "1"} {
		for _, lock := range []bool{false, true} {
			t.Setenv("RADUI_X11_NOXI2", core)
			a := NewApp()
			if a.Err() != nil {
				t.Fatal(a.Err())
			}
			w, err := a.NewWindow(Options{Title: "menu", Width: 300, Height: 200, Positioned: true, ScreenX: 100, ScreenY: 100})
			if err != nil {
				t.Fatal(err)
			}
			u, err := newX11User()
			if err != nil {
				t.Skip(err)
			}
			var menu *Window
			began, ups := false, 0
			pump := func(d time.Duration) {
				for end := time.Now().Add(d); time.Now().Before(end); {
					for e := range a.PollTimeout(10 * time.Millisecond) {
						switch e := e.(type) {
						case ButtonEvent:
							if !e.Pressed {
								ups++
							} else if menu != nil {
								menu.Close()
								menu = nil
								if lock {
									began = w.LockPointer()
								}
							}
						case PointerEvent:
							if !lock && !began && e.Kind == PointerMove && menu == nil {
								began = w.StartDrag(map[string][]byte{MimeText: []byte("x")})
							}
						}
					}
				}
			}
			// free reports whether another client can have the pointer.
			free := func() bool {
				st, err := u.c.GrabPointer(u.c.Screen().Root, x11.ButtonPressMask)
				u.c.UngrabPointer()
				u.c.Sync()
				return err == nil && st == x11.GrabSuccess
			}
			pump(300 * time.Millisecond)
			u.c.SetInputFocus(w.be.(*x11Window).id) // LockPointer wants it
			u.MoveTo(200, 200)
			pump(100 * time.Millisecond)
			if menu, err = w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 20, H: 20}, Width: 60, Height: 40, Grab: true}); err != nil {
				t.Fatal(err)
			}
			menu.Framebuffer().Clear(gfxWhite)
			menu.Present()
			pump(200 * time.Millisecond)
			u.Button(0x110, true)
			pump(200 * time.Millisecond)
			if !lock {
				u.MoveTo(210, 210)
				pump(100 * time.Millisecond)
				u.Key(1, true) // Escape
				u.Key(1, false)
				pump(200 * time.Millisecond)
			}
			u.Button(0x110, false)
			pump(200 * time.Millisecond)
			if !began || ups != 1 {
				t.Errorf("core %q lock %v: began %v, %d releases", core, lock, began, ups)
			}
			if got := free(); got == lock {
				t.Errorf("core %q lock %v: another program can have the pointer: %v", core, lock, got)
			}
			u.Close()
			a.Close()
		}
	}
}
