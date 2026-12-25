//go:build linux

package window

import (
	"encoding/binary"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/radui/gfx"
)

// TestX11CustomTitleBarE2E checks a custom title bar against Xvfb
// (RADUI_E2E=1 and DISPLAY set), with XInput 2 and with core events. A
// second connection plays the window manager: it selects
// SubstructureRedirect on the root window and reads the requests the
// window sends there.
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run X11CustomTitleBar ./window
func TestX11CustomTitleBarE2E(t *testing.T) {
	for _, mode := range []string{"xi2", "core"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("RADUI_X11_NOXI2", "")
			if mode == "core" {
				t.Setenv("RADUI_X11_NOXI2", "1")
			}
			titleBarX11E2E(t)
		})
	}
}

func titleBarX11E2E(t *testing.T) {
	needX11E2E(t)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	t.Cleanup(a.Close)
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctl.Close() })
	if x, err := ctl.QueryExtension("XTEST"); err != nil || !x.Present {
		t.Skip("the X server has no XTEST extension to play the user")
	}
	var evs []Event
	poll := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				evs = append(evs, e)
			}
		}
	}
	w, err := a.NewWindow(Options{Title: "custom", Width: 300, Height: 200, CustomTitleBar: true})
	if err != nil {
		t.Fatal(err)
	}
	id := uint32(w.Native())
	ctl.ConfigureWindow(id, x11.Values{{Bit: x11.ConfigX, Val: 100}, {Bit: x11.ConfigY, Val: 100}})
	ctl.Sync()
	poll(200 * time.Millisecond)

	motif, _ := ctl.InternAtom("_MOTIF_WM_HINTS", false)
	p, err := ctl.GetProperty(id, motif, 64)
	le := binary.LittleEndian
	if err != nil || len(p.Value) != 20 || le.Uint32(p.Value) != 2 || le.Uint32(p.Value[8:]) != 0 {
		t.Errorf("_MOTIF_WM_HINTS %v (%v), want decorations 0", p, err)
	}

	w.SetTitleBarAreas(
		TitleBarArea{gfx.Rect{W: 300, H: 30}, TitleBarDrag},
		TitleBarArea{gfx.Rect{X: 100, W: 50, H: 30}, TitleBarClient},
	)
	root := ctl.Screen().Root
	if err := ctl.ChangeWindowAttributes(root, x11.Values{{Bit: x11.CWEventMask, Val: x11.SubstructureRedirect}}); err != nil {
		t.Fatal(err)
	}
	ctl.Sync()
	moveResize, _ := ctl.InternAtom("_NET_WM_MOVERESIZE", false)
	showMenu, _ := ctl.InternAtom("_GTK_SHOW_WINDOW_MENU", false)
	netState, _ := ctl.InternAtom("_NET_WM_STATE", false)
	// request waits for the window's next client message of type typ to
	// the root window and returns its data.
	request := func(what string, typ uint32) [5]uint32 {
		t.Helper()
		var got *x11.ClientMessageEvent
		end := time.Now().Add(2 * time.Second)
		for got == nil && time.Now().Before(end) {
			poll(20 * time.Millisecond)
			ctl.WaitEvent(time.Now().Add(10*time.Millisecond), func(ev []byte) (bool, bool) {
				if x11.Code(ev) != x11.EvClientMessage {
					return true, false
				}
				cm := x11.DecodeClientMessage(ev)
				if cm.Window == id && cm.Type == typ {
					got = &cm
					return true, true
				}
				return true, false
			})
		}
		if got == nil {
			t.Fatalf("%s: no request", what)
		}
		return got.Data
	}
	click := func(x, y int16, btn uint8) {
		ctl.FakeInput(x11.EvMotionNotify, 0, 100+x, 100+y)
		ctl.FakeInput(x11.EvButtonPress, btn, 0, 0)
		ctl.FakeInput(x11.EvButtonRelease, btn, 0, 0)
		ctl.Sync()
	}
	buttons := func() int {
		n := 0
		for _, e := range evs {
			if _, ok := e.(ButtonEvent); ok {
				n++
			}
		}
		evs = evs[:0]
		return n
	}

	click(200, 10, 1) // drag area: a move from the press's root position
	if d := request("move", moveResize); d[0] != 300 || d[1] != 110 || d[2] != x11MoveResizeMove || d[3] != 1 || d[4] != 1 {
		t.Errorf("_NET_WM_MOVERESIZE %v, want 300 110 move button 1 source 1", d)
	}
	click(200, 10, 1) // the second click of a double click maximizes
	if d := request("maximize", netState); d[0] != 1 {
		t.Errorf("_NET_WM_STATE %v, want add maximized", d)
	}
	click(200, 10, 3)
	if d := request("window menu", showMenu); d[1] != 300 || d[2] != 110 {
		t.Errorf("_GTK_SHOW_WINDOW_MENU %v, want at 300 110", d)
	}
	poll(100 * time.Millisecond)
	if n := buttons(); n != 0 {
		t.Errorf("%d button events from the drag area, want 0", n)
	}
	click(297, 100, 1) // the right resize band
	if d := request("resize", moveResize); d[2] != x11MoveResizeRight {
		t.Errorf("_NET_WM_MOVERESIZE %v, want the right edge", d)
	}
	click(2, 198, 1)
	if d := request("resize", moveResize); d[2] != x11MoveResizeBottomLeft {
		t.Errorf("_NET_WM_MOVERESIZE %v, want the bottom left corner", d)
	}
	poll(100 * time.Millisecond)
	if n := buttons(); n != 0 {
		t.Errorf("%d button events from the resize band, want 0", n)
	}
	click(120, 10, 1)  // a control in the title bar
	click(150, 100, 1) // the content
	poll(200 * time.Millisecond)
	if n := buttons(); n != 4 {
		t.Errorf("%d button events from a control and the content, want 4", n)
	}
	b := a.be.(*x11Backend)
	ctl.FakeInput(x11.EvMotionNotify, 0, 100+150, 100+198)
	ctl.Sync()
	poll(100 * time.Millisecond)
	if c, ok := w.be.(*x11Window).titleBarCursor(); !ok || c != CursorResizeNS {
		t.Errorf("cursor over the bottom band %v %v, want CursorResizeNS", c, ok)
	}

	// Areas changed under a still pointer hold from the next press,
	// without a motion in between (#466).
	still := func() {
		ctl.FakeInput(x11.EvButtonPress, 1, 0, 0)
		ctl.FakeInput(x11.EvButtonRelease, 1, 0, 0)
		ctl.Sync()
	}
	areas := w.TitleBarAreas()
	ctl.FakeInput(x11.EvMotionNotify, 0, 100+200, 100+10)
	ctl.Sync()
	poll(500 * time.Millisecond) // past the double-click time
	evs = evs[:0]
	w.SetTitleBarAreas()
	still()
	poll(200 * time.Millisecond)
	if n := buttons(); n != 2 {
		t.Errorf("%d button events where the drag area was, want 2", n)
	}
	w.SetTitleBarAreas(areas...)
	still()
	if d := request("move under a still pointer", moveResize); d[0] != 300 || d[1] != 110 || d[2] != x11MoveResizeMove {
		t.Errorf("_NET_WM_MOVERESIZE %v, want a move at 300 110", d)
	}
	poll(100 * time.Millisecond)
	if n := buttons(); n != 0 {
		t.Errorf("%d button events from the drag area put back, want 0", n)
	}

	// While the window holds the pointer lock (#279), presses go to the
	// app even over a drag area: the lock reports them where it began.
	ctl.FakeInput(x11.EvMotionNotify, 0, 100+200, 100+10)
	ctl.SetInputFocus(id)
	ctl.Sync()
	poll(200 * time.Millisecond)
	if !w.LockPointer() {
		t.Fatal("LockPointer = false")
	}
	poll(100 * time.Millisecond)
	evs = evs[:0]
	ctl.FakeInput(x11.EvButtonPress, 3, 0, 0)
	ctl.FakeInput(x11.EvButtonRelease, 3, 0, 0)
	ctl.Sync()
	poll(200 * time.Millisecond)
	if n := buttons(); n != 2 {
		t.Errorf("%d button events over the drag area with the pointer locked, want 2", n)
	}
	w.UnlockPointer()
	if err := b.c.Sync(); err != nil || a.Err() != nil {
		t.Fatal(err, a.Err())
	}
}
