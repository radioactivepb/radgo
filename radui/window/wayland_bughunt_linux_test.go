//go:build linux

package window

import (
	"net"
	"os"
	"syscall"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/memfd"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/lostkey"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// A second destroy of a shmBuffer must not send a second wl_buffer.destroy
// or close the memfd's fd number again: both may belong to other objects
// by then (fallbackCursor after a failed newShmBuffer).
func TestShmBufferDestroyOnce(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	cf, sf := os.NewFile(uintptr(fds[0]), "c"), os.NewFile(uintptr(fds[1]), "s")
	client, err := net.FileConn(cf)
	cf.Close()
	if err != nil {
		t.Fatal(err)
	}
	server, err := net.FileConn(sf)
	sf.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	d := wayland.NewConn(client.(*net.UnixConn))
	defer d.Conn().Close()
	buf := &wayland.Buffer{}
	d.Conn().Register(&buf.Proxy, buf)
	f, err := memfd.Create("radui-test", 4096)
	if err != nil {
		t.Skip(err)
	}
	sb := &shmBuffer{file: f, buf: buf}
	sb.destroy()
	// The id is free again and a new object has it.
	// A stand-in: any further destroy must be a no-op, so the fd number
	// below (now closed) is not closed a second time.
	other, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if int(other.Fd()) != f.FD {
		t.Skip("fd number not reused")
	}
	sb.destroy()
	if _, err := other.Stat(); err != nil {
		t.Errorf("second destroy closed an unrelated fd: %v", err)
	}
}

// Losing the keyboard capability without a leave event does what a leave
// does: keys down are released, modifiers cleared, the window told it lost
// focus.
func TestKeyboardLostReleasesKeys(t *testing.T) {
	app := &App{}
	w := &Window{width: 300, height: 200, scale: 1, focused: true}
	ww := &wlWindow{w: w, b: &wlBackend{app: app}}
	b := ww.b
	b.kbFocus, b.keyboard = ww, &wayland.Keyboard{}
	b.keysDown = []uint32{50} // 8 + 42
	b.mods = ModShift
	b.repeatCode = 50
	b.seatCaps(0)
	if b.keyboard != nil || b.kbFocus != nil || b.repeatCode != 0 || len(b.keysDown) != 0 || b.mods != 0 {
		t.Errorf("state kept: keyboard=%v focus=%v repeat=%d down=%v mods=%v", b.keyboard, b.kbFocus, b.repeatCode, b.keysDown, b.mods)
	}
	if w.focused {
		t.Error("window still focused")
	}
	var released, lost bool
	for _, e := range app.queue {
		switch e := e.(type) {
		case KeyEvent:
			released = released || !e.Pressed
			if !lostkey.Is(e) {
				t.Errorf("%+v is not marked as made up", e)
			}
		case FocusEvent:
			lost = lost || !e.Focused
		}
	}
	if !released || !lost {
		t.Errorf("events %v: key released=%v focus lost=%v", app.queue, released, lost)
	}
}

// Drawing into a framebuffer view, or the whole buffer, after the buffer
// is destroyed (window Close, or an idle buffer dropped on a resize) must
// do nothing rather than fault on the unmapped memfd (#158). The view is
// also re-pointed in place when it moves, so the one the app holds is
// the one destroy empties.
func TestShmBufferDestroyEmptiesSurfaces(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	cf, sf := os.NewFile(uintptr(fds[0]), "c"), os.NewFile(uintptr(fds[1]), "s")
	client, err := net.FileConn(cf)
	cf.Close()
	if err != nil {
		t.Fatal(err)
	}
	server, err := net.FileConn(sf)
	sf.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	d := wayland.NewConn(client.(*net.UnixConn))
	defer d.Conn().Close()
	buf := &wayland.Buffer{}
	d.Conn().Register(&buf.Proxy, buf)
	const w, h = 64, 48
	f, err := memfd.Create("radui-test", w*h*4)
	if err != nil {
		t.Skip(err)
	}
	sb := &shmBuffer{file: f, buf: buf, w: w, h: h}
	sb.surf = gfx.NewSurfaceFrom(f.Data, w, h, w*4)
	sb.setView(0, 0, w, h)
	held := sb.view
	sb.setView(2, 4, w-4, h-8) // the view moves, e.g. the title bar appears
	if sb.view != held {
		t.Fatal("setView made a new Surface instead of re-pointing the held one")
	}
	surf := sb.surf
	sb.destroy()
	if held.W != 0 || held.H != 0 || held.Pix != nil || surf.W != 0 || surf.H != 0 || surf.Pix != nil {
		t.Fatalf("surfaces not emptied: view %dx%d, surf %dx%d", held.W, held.H, surf.W, surf.H)
	}
	held.Clear(gfx.RGB(255, 0, 0)) // would fault on the unmapped memory
	surf.Clear(gfx.RGB(255, 0, 0))
}
