//go:build linux

package window

import (
	"encoding/binary"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Issue 215: a grabbing popup opened from a click (a Dropdown opens on the
// button's release) must ask for its grab with the press serial, not the
// serial of the latest input event (the release). Mutter and Weston only
// take the serial of the press that started the implicit grab and answer
// any other with popup_done at once. The fake compositor below applies
// that rule.
func TestIssue215PopupGrabUsesPressSerial(t *testing.T) {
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

	// The parent top-level, already mapped.
	pw := &Window{app: app, width: 300, height: 200, scale: 1}
	pww := &wlWindow{mapped: true, b: b, w: pw, entered: map[uint32]bool{}, bufferScale: 1, configured: true}
	pww.surface = &wayland.Surface{}
	c.Register(&pww.surface.Proxy, pww.surface)
	pww.xsurf = &wayland.XdgSurface{}
	c.Register(&pww.xsurf.Proxy, pww.xsurf)
	pw.be = pww
	b.windows[pww.surface.ID()] = pww
	app.be = b
	app.windows = []*Window{pw}

	const pressSerial, releaseSerial = 100, 101
	wmID, seatID := b.wm.ID(), b.seat.ID()
	grabSerial := make(chan uint32, 1)
	go func() { // the compositor
		xdgSurfaces := map[uint32]bool{}
		popups := map[uint32]uint32{} // popup id -> its xdg_surface id
		send := func(id uint32, op uint16, args ...uint32) {
			buf := make([]byte, 8+4*len(args))
			binary.NativeEndian.PutUint32(buf, id)
			binary.NativeEndian.PutUint32(buf[4:], uint32(len(buf))<<16|uint32(op))
			for i, a := range args {
				binary.NativeEndian.PutUint32(buf[8+4*i:], a)
			}
			server.Write(buf)
		}
		for {
			var h [8]byte
			if _, err := io.ReadFull(server, h[:]); err != nil {
				return
			}
			id := binary.NativeEndian.Uint32(h[:])
			w := binary.NativeEndian.Uint32(h[4:])
			body := make([]byte, int(w>>16)-8)
			if _, err := io.ReadFull(server, body); err != nil {
				return
			}
			op := uint16(w)
			u := func(i int) uint32 { return binary.NativeEndian.Uint32(body[4*i:]) }
			switch {
			case id == 1 && op == 0: // wl_display.sync
				send(u(0), 0, 0)
			case id == wmID && op == 2: // xdg_wm_base.get_xdg_surface
				xdgSurfaces[u(0)] = true
			case xdgSurfaces[id] && op == 2: // xdg_surface.get_popup
				popups[u(0)] = id
			case popups[id] != 0 && op == 1: // xdg_popup.grab(seat, serial)
				if u(0) != seatID {
					continue
				}
				grabSerial <- u(1)
				if u(1) != pressSerial {
					send(id, 1) // popup_done: not the implicit grab's serial
				} else {
					send(id, 0, 0, 0, 50, 50) // xdg_popup.configure
					send(popups[id], 0, 7)    // xdg_surface.configure
				}
			}
		}
	}()

	// A click on the parent: press, release.
	b.ptrFocus, pww.inContent = pww, true // the pointer is over the content
	ptr.OnButton(pressSerial, 0, wayland.BtnLeft, wayland.ButtonPressed)
	ptr.OnButton(releaseSerial, 0, wayland.BtnLeft, wayland.ButtonPressed-1)
	app.queue = nil

	done := make(chan struct{})
	var pop *Window
	var perr error
	go func() {
		pop, perr = pw.NewPopup(PopupOptions{Width: 50, Height: 50, Grab: true})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("NewPopup did not return")
	}
	if perr != nil {
		t.Fatal(perr)
	}
	got := <-grabSerial
	dismissed := pop.be.(*wlWindow).dismissed
	t.Logf("xdg_popup.grab serial = %d (press %d, release %d); dismissed at once = %v", got, pressSerial, releaseSerial, dismissed)
	if got != pressSerial || dismissed {
		t.Errorf("the popup asked for its grab with serial %d, not the press serial %d: a compositor that checks the implicit grab serial (Mutter, Weston) dismisses it at once (dismissed = %v, queued events %v)",
			got, pressSerial, dismissed, app.queue)
	}
}

// Issue 215: start_drag needs the button press serial too, so a release
// must not replace the serial kept for grabs and drags.
func TestIssue215DragUsesPressSerial(t *testing.T) {
	b := &wlBackend{app: &App{}}
	ptr := &wayland.Pointer{}
	b.setupPointer(ptr)
	ptr.OnButton(7, 0, wayland.BtnLeft, wayland.ButtonPressed)
	ptr.OnButton(8, 0, wayland.BtnLeft, wayland.ButtonPressed-1)
	if b.pressSerial != 7 || b.grabSerial != 7 {
		t.Errorf("pressSerial %d, grabSerial %d; want 7, 7", b.pressSerial, b.grabSerial)
	}
}
