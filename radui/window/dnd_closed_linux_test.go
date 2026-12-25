//go:build linux

package window

import (
	"net"
	"os"
	"syscall"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// fakeWaylandConn returns a client connection whose server end reads
// nothing, enough to send requests from tests.
func fakeWaylandConn(t *testing.T) *wayland.Conn {
	t.Helper()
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
	t.Cleanup(func() { server.Close() })
	d := wayland.NewConn(client.(*net.UnixConn))
	t.Cleanup(func() { d.Conn().Close() })
	return d.Conn()
}

// Closing a Wayland window forgets a drag over it and cancels the app's
// own drag out of it: the compositor's later motion and drop for the
// gone surface push no DropEvent for the closed window (#162).
func TestWaylandDnDClosedWindow(t *testing.T) {
	c := fakeWaylandConn(t)
	app := &App{}
	b := &wlBackend{app: app}
	w := &Window{app: app, width: 300, height: 200, scale: 1}
	ww := &wlWindow{w: w, b: b}
	other := &wlWindow{w: &Window{app: app, width: 100, height: 100, scale: 1}, b: b}
	dev := &wayland.DataDevice{}
	b.setupDnD(dev)

	offer := &wayland.DataOffer{}
	c.Register(&offer.Proxy, offer)
	src := &wayland.DataSource{}
	c.Register(&src.Proxy, src)
	d := &b.clip.dnd
	d.offer, d.win, d.accepted = offer, ww, "text/plain"
	d.src, d.srcWin = src, ww

	b.dndClosed(other) // another window: nothing changes
	if d.win != ww || d.src != src {
		t.Fatal("closing another window cleared the drag state")
	}
	b.dndClosed(ww)
	if d.win != nil || d.src != nil || d.srcWin != nil {
		t.Fatalf("drag state kept: win=%v src=%v srcWin=%v", d.win, d.src, d.srcWin)
	}
	dev.OnMotion(0, wayland.FixedFrom(10), wayland.FixedFrom(10))
	dev.OnDrop()
	if d.offer != nil { // kept until then, or KWin tells the source nothing
		t.Error("the offer outlived the drop")
	}
	dev.OnLeave()
	if len(app.queue) != 0 {
		t.Errorf("events for the closed window: %v", app.queue)
	}
}

// A drag that enters a window closed meanwhile is refused, and neither its
// offer nor the one before it is left behind.
func TestWaylandDnDEnterClosed(t *testing.T) {
	c := fakeWaylandConn(t)
	app := &App{}
	b := &wlBackend{app: app, windows: map[uint32]*wlWindow{}}
	ww := &wlWindow{w: &Window{app: app, width: 300, height: 200, scale: 1}, b: b}
	dev := &wayland.DataDevice{}
	b.setupDnD(dev)
	old, o := &wayland.DataOffer{}, &wayland.DataOffer{}
	c.Register(&old.Proxy, old)
	c.Register(&o.Proxy, o)
	b.windows[7] = ww
	dev.OnEnter(1, 7, 0, 0, old)
	b.dndClosed(ww)
	delete(b.windows, 7)
	app.queue = nil
	dev.OnEnter(2, 7, 0, 0, o)
	dev.OnMotion(0, 0, 0)
	dev.OnDrop()
	for i, x := range []*wayland.DataOffer{old, o} {
		if c.Lookup(x.ID()) != nil {
			t.Errorf("offer %d not destroyed", i)
		}
	}
	if b.clip.dnd.offer != nil || len(app.queue) != 0 {
		t.Errorf("offer %v kept, events %v", b.clip.dnd.offer, app.queue)
	}
}

// Hiding a window ends the drag and the finger scroll over it: KWin 5.27 sends
// no leave, and gives the hidden window the drop.
func TestWaylandHideUnderDrag(t *testing.T) {
	f, _, _ := dragFixture(t)
	b := f.ww.b
	dev := &wayland.DataDevice{}
	b.setupDnD(dev)
	o := &wayland.DataOffer{Mimes: []string{MimeText}}
	b.display.Conn().Register(&o.Proxy, o)
	dev.OnEnter(1, f.ww.surface.ID(), 0, 0, o)
	f.w.AcceptDrop(MimeText)
	b.finger = wlFinger{win: f.ww}
	f.a.queue = nil
	f.w.Hide()
	dev.OnMotion(0, 0, 0)
	dev.OnDrop()
	var drops []DropKind
	ends := 0
	for _, e := range f.events() {
		switch e := e.(type) {
		case DropEvent:
			drops = append(drops, e.Kind)
		case ScrollEvent:
			if e.End {
				ends++
			}
		}
	}
	if len(drops) != 1 || drops[0] != DropLeave || ends != 1 {
		t.Errorf("drop events %v and %d scroll ends, want one DropLeave and one end", drops, ends)
	}
}
