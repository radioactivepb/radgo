//go:build linux

package window

import (
	"net"
	"os"
	"syscall"
	"testing"

	"git.radon.win/radon/radui-go/v2/platform/wayland"
)

// The seat loses its pointer (the last mouse is unplugged) while a button
// is held over the content. wl_seat promises no wl_pointer.leave before
// the capability goes, so seatCaps must do what leave does: the app gets
// the release of every button it saw pressed, then PointerLeave, and the
// window's grab is gone when a pointer comes back (#263).
func TestIssue263SeatPointerLostWhileHeld(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	cf, sf := os.NewFile(uintptr(fds[0]), "c"), os.NewFile(uintptr(fds[1]), "s")
	client, _ := net.FileConn(cf)
	cf.Close()
	server, _ := net.FileConn(sf)
	sf.Close()
	defer server.Close()
	d := wayland.NewConn(client.(*net.UnixConn))
	c := d.Conn()
	defer c.Close()

	app := &App{}
	b := &wlBackend{app: app, conn: c, display: d, windows: map[uint32]*wlWindow{}, outputs: map[uint32]*wayland.Output{}}
	b.comp, b.wm, b.seat = &wayland.Compositor{}, &wayland.WmBase{}, &wayland.Seat{}
	c.Register(&b.comp.Proxy, b.comp)
	c.Register(&b.wm.Proxy, b.wm)
	c.Register(&b.seat.Proxy, b.seat)
	ptr := &wayland.Pointer{}
	c.Register(&ptr.Proxy, ptr)
	b.pointer = ptr
	b.setupPointer(ptr)
	b.cursorDev = &wayland.CursorShapeDevice{}
	c.Register(&b.cursorDev.Proxy, b.cursorDev)

	pw := &Window{app: app, width: 300, height: 200, scale: 1}
	pww := &wlWindow{b: b, w: pw, entered: map[uint32]bool{}, bufferScale: 1, configured: true}
	pww.surface = &wayland.Surface{}
	c.Register(&pww.surface.Proxy, pww.surface)
	pw.be = pww
	b.windows[pww.surface.ID()] = pww
	app.be = b
	app.windows = []*Window{pw}

	b.ptrFocus, pww.inContent = pww, true // the pointer is over the content
	b.ptrX, b.ptrY = 50, 50
	ptr.OnButton(2, 0, wayland.BtnLeft, wayland.ButtonPressed)
	pressed := false
	for _, e := range app.queue {
		if be, ok := e.(ButtonEvent); ok && be.Pressed {
			pressed = true
		}
	}
	if !pressed {
		t.Fatalf("setup: no press reached the app: %v", app.queue)
	}
	app.queue = nil

	b.seatCaps(wayland.SeatKeyboard) // the pointer capability is gone

	var got []string
	for _, e := range app.queue {
		switch e := e.(type) {
		case ButtonEvent:
			if !e.Pressed && e.Button == ButtonLeft {
				got = append(got, "release")
			}
		case PointerEvent:
			if e.Kind == PointerLeave {
				got = append(got, "leave")
			}
		}
	}
	if len(got) != 2 || got[0] != "release" || got[1] != "leave" {
		t.Errorf("pointer capability lost with a button held: got %v of %v, want the release, then PointerLeave", got, app.queue)
	}
	if len(pww.held) != 0 || pww.grab != 0 || pww.inContent || b.ptrFocus != nil || b.pointer != nil {
		t.Errorf("stale pointer state: held %d, grab %d, inContent %v, ptrFocus %v, pointer %v", len(pww.held), pww.grab, pww.inContent, b.ptrFocus, b.pointer)
	}

	// Losing the capability with the pointer over no window is quiet.
	b.pointer = &wayland.Pointer{}
	c.Register(&b.pointer.Proxy, b.pointer)
	app.queue = nil
	b.seatCaps(wayland.SeatKeyboard)
	if len(app.queue) != 0 || b.pointer != nil {
		t.Errorf("capability lost with no pointer focus: events %v, pointer %v", app.queue, b.pointer)
	}
}
