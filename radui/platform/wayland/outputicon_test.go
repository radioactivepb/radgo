//go:build unix

package wayland_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"syscall"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// The helpers are those of package staging's tests.

// wirePair is a client Display and the raw server end of its socket.
type wirePair struct {
	t      *testing.T
	d      *wayland.Display
	server *net.UnixConn
}

func fileConn(t *testing.T, fd int) *net.UnixConn {
	t.Helper()
	f := os.NewFile(uintptr(fd), "sock")
	c, err := net.FileConn(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	return c.(*net.UnixConn)
}

func newWirePair(t *testing.T) *wirePair {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := &wirePair{t: t, d: wayland.NewConn(fileConn(t, fds[0])), server: fileConn(t, fds[1])}
	t.Cleanup(func() { p.server.Close(); p.d.Conn().Close() })
	return p
}

var le = binary.LittleEndian

// msg is one wire message: object id, size and opcode, body.
func msg(id uint32, op uint16, body []byte) []byte {
	b := le.AppendUint32(nil, id)
	b = le.AppendUint32(b, uint32(8+len(body))<<16|uint32(op))
	return append(b, body...)
}

// strArg is a non-null string argument: length with NUL, bytes, NUL, pad.
func strArg(s string) []byte {
	b := le.AppendUint32(nil, uint32(len(s)+1))
	b = append(b, s...)
	b = append(b, 0)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// expect reads one request from the server end and compares it with the
// message built from want, written out here word by word rather than
// through Encoder. Requests are written before the method returns, so the
// read does not wait; a missing request fails the test when the socket
// is closed at cleanup, not by a timer.
func (p *wirePair) expect(name string, id uint32, op uint16, want ...any) {
	p.t.Helper()
	var body []byte
	for _, w := range want {
		switch v := w.(type) {
		case uint32:
			body = le.AppendUint32(body, v)
		case int32:
			body = le.AppendUint32(body, uint32(v))
		case string:
			body = append(body, strArg(v)...)
		default:
			p.t.Fatalf("bad want type %T", w)
		}
	}
	wantMsg := msg(id, op, body)
	got := make([]byte, len(wantMsg))
	if _, err := io.ReadFull(p.server, got); err != nil {
		p.t.Fatalf("%s: read: %v", name, err)
	}
	if !bytes.Equal(got, wantMsg) {
		p.t.Errorf("%s:\n got %x\nwant %x", name, got, wantMsg)
	}
}

// event sends one event to the client and dispatches it.
func (p *wirePair) event(id uint32, op uint16, body []byte) {
	p.t.Helper()
	if _, err := p.server.Write(msg(id, op, body)); err != nil {
		p.t.Fatal(err)
	}
	if err := p.d.Conn().Dispatch(); err != nil {
		p.t.Fatal(err)
	}
}

func (p *wirePair) reg(px *wayland.Proxy, obj wayland.Object) { p.d.Conn().Register(px, obj) }

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestToplevelIconWire(t *testing.T) {
	p := newWirePair(t)
	m := &wayland.ToplevelIconManager{}
	p.reg(&m.Proxy, m)
	top := &wayland.Toplevel{}
	p.reg(&top.Proxy, top)
	buf := &wayland.Buffer{}
	p.reg(&buf.Proxy, buf)

	var sizes []int32
	dones := 0
	m.OnIconSize = func(v int32) { sizes = append(sizes, v) }
	m.OnDone = func() { dones++ }
	p.event(m.ID(), 0, le.AppendUint32(nil, 32))
	p.event(m.ID(), 0, le.AppendUint32(nil, 64))
	p.event(m.ID(), 1, nil)
	if len(sizes) != 2 || sizes[0] != 32 || sizes[1] != 64 || dones != 1 {
		t.Errorf("events: sizes %v, dones %d", sizes, dones)
	}
	if len(m.Sizes) != 2 || m.Sizes[1] != 64 {
		t.Errorf("Sizes = %v", m.Sizes)
	}
	// A new list after done replaces the old one, without writing over
	// the slice a caller kept.
	old := m.Sizes
	p.event(m.ID(), 0, le.AppendUint32(nil, 48))
	p.event(m.ID(), 1, nil)
	if len(m.Sizes) != 1 || m.Sizes[0] != 48 || dones != 2 {
		t.Errorf("second list: Sizes %v, dones %d", m.Sizes, dones)
	}
	if old[0] != 32 || old[1] != 64 {
		t.Errorf("old list overwritten: %v", old)
	}

	icon, err := m.CreateIcon()
	noErr(t, err)
	p.expect("create_icon", m.ID(), 1, icon.ID())
	noErr(t, icon.SetName("utilities-terminal"))
	p.expect("set_name", icon.ID(), 1, "utilities-terminal")
	noErr(t, icon.AddBuffer(buf, 2))
	p.expect("add_buffer", icon.ID(), 2, buf.ID(), int32(2))
	noErr(t, m.SetIcon(top, icon))
	p.expect("set_icon", m.ID(), 2, top.ID(), icon.ID())
	noErr(t, m.SetIcon(top, nil))
	p.expect("set_icon null", m.ID(), 2, top.ID(), uint32(0))
	noErr(t, icon.Destroy())
	p.expect("icon destroy", icon.ID(), 0)
	noErr(t, m.Destroy())
	p.expect("manager destroy", m.ID(), 0)
}

func TestXdgOutputWire(t *testing.T) {
	p := newWirePair(t)
	m := &wayland.XdgOutputManager{}
	p.reg(&m.Proxy, m)
	o := &wayland.Output{}
	p.reg(&o.Proxy, o)

	x, err := m.GetXdgOutput(o)
	noErr(t, err)
	p.expect("get_xdg_output", m.ID(), 1, x.ID(), o.ID())

	dones := 0
	x.OnDone = func() { dones++ }
	pt := func(a, b int32) []byte { return le.AppendUint32(le.AppendUint32(nil, uint32(a)), uint32(b)) }
	p.event(x.ID(), 0, pt(-1920, 40))
	p.event(x.ID(), 1, pt(1280, 720))
	p.event(x.ID(), 3, strArg("DP-2"))
	p.event(x.ID(), 4, strArg("Dell U2720Q"))
	p.event(x.ID(), 2, nil)
	want := wayland.XdgOutputInfo{X: -1920, Y: 40, Width: 1280, Height: 720, Name: "DP-2", Description: "Dell U2720Q"}
	if x.Info != want || dones != 1 {
		t.Errorf("Info %+v, dones %d; want %+v", x.Info, dones, want)
	}
	noErr(t, x.Destroy())
	p.expect("xdg_output destroy", x.ID(), 0)
	noErr(t, m.Destroy())
	p.expect("manager destroy", m.ID(), 0)
}
