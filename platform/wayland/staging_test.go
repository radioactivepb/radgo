//go:build unix

package wayland

import (
	"bytes"
	"encoding/binary"
	"net"
	"syscall"
	"testing"
	"time"
)

// wirePair is a client Display and the raw server end of its socket.
type wirePair struct {
	t      *testing.T
	d      *Display
	server *net.UnixConn
}

func newWirePair(t *testing.T) *wirePair {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := &wirePair{t: t, d: NewConn(fileConn(t, fds[0])), server: fileConn(t, fds[1])}
	t.Cleanup(func() { p.server.Close(); p.d.Conn().Close() })
	return p
}

// expect reads one request from the server end and compares it with the
// message built from want, written out here word by word rather than
// through Encoder.
func (p *wirePair) expect(name string, id uint32, op uint16, want ...any) {
	p.t.Helper()
	var body []byte
	for _, w := range want {
		switch v := w.(type) {
		case uint32:
			body = binary.LittleEndian.AppendUint32(body, v)
		case int32:
			body = binary.LittleEndian.AppendUint32(body, uint32(v))
		case string: // non-null string: length with NUL, bytes, NUL, pad
			body = binary.LittleEndian.AppendUint32(body, uint32(len(v)+1))
			body = append(body, v...)
			body = append(body, 0)
			for len(body)%4 != 0 {
				body = append(body, 0)
			}
		default:
			p.t.Fatalf("bad want type %T", w)
		}
	}
	wantMsg := binary.LittleEndian.AppendUint32(nil, id)
	wantMsg = binary.LittleEndian.AppendUint32(wantMsg, uint32(8+len(body))<<16|uint32(op))
	wantMsg = append(wantMsg, body...)

	p.server.SetReadDeadline(time.Now().Add(5 * time.Second))
	got := make([]byte, len(wantMsg))
	if _, err := ioReadFull(p.server, got); err != nil {
		p.t.Fatalf("%s: read: %v", name, err)
	}
	if !bytes.Equal(got, wantMsg) {
		p.t.Errorf("%s:\n got %x\nwant %x", name, got, wantMsg)
	}
}

func ioReadFull(c *net.UnixConn, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := c.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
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

func (p *wirePair) reg(px *Proxy, obj Object) { p.d.Conn().Register(px, obj) }

func strArg(s string) []byte {
	var e Encoder
	e.String(s)
	return e.buf
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestActivationWire(t *testing.T) {
	p := newWirePair(t)
	a := &Activation{}
	p.reg(&a.Proxy, a)
	s := &Surface{}
	p.reg(&s.Proxy, s)
	seat := &Seat{}
	p.reg(&seat.Proxy, seat)

	tok, err := a.GetActivationToken()
	noErr(t, err)
	p.expect("get_activation_token", a.id, 1, tok.id)
	noErr(t, tok.SetSerial(77, seat))
	p.expect("set_serial", tok.id, 0, uint32(77), seat.id)
	noErr(t, tok.SetAppID("win.radon.term"))
	p.expect("set_app_id", tok.id, 1, "win.radon.term")
	noErr(t, tok.SetSurface(s))
	p.expect("set_surface", tok.id, 2, s.id)
	noErr(t, tok.Commit())
	p.expect("commit", tok.id, 3)

	var got string
	tok.OnDone = func(v string) { got = v }
	p.event(tok.id, 0, strArg("tok-123"))
	if got != "tok-123" || tok.Token != "tok-123" {
		t.Errorf("done: got %q, Token %q", got, tok.Token)
	}

	noErr(t, a.Activate("tok-123", s))
	p.expect("activate", a.id, 2, "tok-123", s.id)
	noErr(t, tok.Destroy())
	p.expect("token destroy", tok.id, 4)
	noErr(t, a.Destroy())
	p.expect("activation destroy", a.id, 0)

	// A done event already on its way to the destroyed token is dropped.
	got = ""
	p.event(tok.id, 0, strArg("late"))
	if got != "" {
		t.Error("done delivered to a destroyed token")
	}
}

func TestToplevelIconWire(t *testing.T) {
	p := newWirePair(t)
	m := &ToplevelIconManager{}
	p.reg(&m.Proxy, m)
	top := &Toplevel{}
	p.reg(&top.Proxy, top)
	buf := &Buffer{}
	p.reg(&buf.Proxy, buf)

	var sizes []int32
	dones := 0
	m.OnIconSize = func(v int32) { sizes = append(sizes, v) }
	m.OnDone = func() { dones++ }
	p.event(m.id, 0, order.AppendUint32(nil, 32))
	p.event(m.id, 0, order.AppendUint32(nil, 64))
	p.event(m.id, 1, nil)
	if len(sizes) != 2 || sizes[0] != 32 || sizes[1] != 64 || dones != 1 {
		t.Errorf("events: sizes %v, dones %d", sizes, dones)
	}
	if len(m.Sizes) != 2 || m.Sizes[1] != 64 {
		t.Errorf("Sizes = %v", m.Sizes)
	}
	// A new list after done replaces the old one.
	p.event(m.id, 0, order.AppendUint32(nil, 48))
	p.event(m.id, 1, nil)
	if len(m.Sizes) != 1 || m.Sizes[0] != 48 || dones != 2 {
		t.Errorf("second list: Sizes %v, dones %d", m.Sizes, dones)
	}

	icon, err := m.CreateIcon()
	noErr(t, err)
	p.expect("create_icon", m.id, 1, icon.id)
	noErr(t, icon.SetName("utilities-terminal"))
	p.expect("set_name", icon.id, 1, "utilities-terminal")
	noErr(t, icon.AddBuffer(buf, 2))
	p.expect("add_buffer", icon.id, 2, buf.id, int32(2))
	noErr(t, m.SetIcon(top, icon))
	p.expect("set_icon", m.id, 2, top.id, icon.id)
	noErr(t, m.SetIcon(top, nil))
	p.expect("set_icon null", m.id, 2, top.id, uint32(0))
	noErr(t, icon.Destroy())
	p.expect("icon destroy", icon.id, 0)
	noErr(t, m.Destroy())
	p.expect("manager destroy", m.id, 0)
}

func TestBackgroundEffectWire(t *testing.T) {
	p := newWirePair(t)
	m := &BackgroundEffectManager{}
	p.reg(&m.Proxy, m)
	s := &Surface{}
	p.reg(&s.Proxy, s)
	r := &Region{}
	p.reg(&r.Proxy, r)

	var flags []uint32
	m.OnCapabilities = func(v uint32) { flags = append(flags, v) }
	p.event(m.id, 0, order.AppendUint32(nil, BackgroundEffectBlur))
	p.event(m.id, 0, order.AppendUint32(nil, 0))
	if len(flags) != 2 || flags[0] != 1 || flags[1] != 0 || m.Capabilities != 0 {
		t.Errorf("capabilities: %v, field %d", flags, m.Capabilities)
	}

	fx, err := m.GetBackgroundEffect(s)
	noErr(t, err)
	p.expect("get_background_effect", m.id, 1, fx.id, s.id)
	noErr(t, fx.SetBlurRegion(r))
	p.expect("set_blur_region", fx.id, 1, r.id)
	noErr(t, fx.SetBlurRegion(nil))
	p.expect("set_blur_region null", fx.id, 1, uint32(0))
	noErr(t, fx.Destroy())
	p.expect("effect destroy", fx.id, 0)
	noErr(t, m.Destroy())
	p.expect("manager destroy", m.id, 0)
}

func TestKWinBlurWire(t *testing.T) {
	p := newWirePair(t)
	m := &KWinBlurManager{}
	p.reg(&m.Proxy, m)
	s := &Surface{}
	p.reg(&s.Proxy, s)
	r := &Region{}
	p.reg(&r.Proxy, r)

	b, err := m.Create(s)
	noErr(t, err)
	p.expect("create", m.id, 0, b.id, s.id)
	noErr(t, b.SetRegion(r))
	p.expect("set_region", b.id, 1, r.id)
	noErr(t, b.SetRegion(nil))
	p.expect("set_region null", b.id, 1, uint32(0))
	noErr(t, b.Commit())
	p.expect("commit", b.id, 0)
	noErr(t, b.Release())
	p.expect("release", b.id, 2)
	noErr(t, m.Unset(s))
	p.expect("unset", m.id, 1, s.id)
}

func TestSessionWire(t *testing.T) {
	p := newWirePair(t)
	m := &SessionManager{}
	p.reg(&m.Proxy, m)
	top := &Toplevel{}
	p.reg(&top.Proxy, top)
	top2 := &Toplevel{}
	p.reg(&top2.Proxy, top2)

	// A new session: the id is a null string.
	s, err := m.GetSession(SessionReasonLaunch, "")
	noErr(t, err)
	p.expect("get_session null", m.id, 1, s.id, uint32(1), uint32(0))

	var created string
	s.OnCreated = func(id string) { created = id }
	p.event(s.id, 0, strArg("sess-abc"))
	if created != "sess-abc" || s.SessionID != "sess-abc" {
		t.Errorf("created: %q, SessionID %q", created, s.SessionID)
	}

	ts, err := s.AddToplevel(top, "main")
	noErr(t, err)
	p.expect("add_toplevel", s.id, 2, ts.id, top.id, "main")
	noErr(t, ts.Rename("main-2"))
	p.expect("rename", ts.id, 1, "main-2")
	noErr(t, ts.Destroy())
	p.expect("toplevel session destroy", ts.id, 0)
	noErr(t, s.RemoveToplevel("main-2"))
	p.expect("remove_toplevel", s.id, 4, "main-2")
	noErr(t, s.Remove())
	p.expect("remove", s.id, 1)

	// Restoring a known session.
	s2, err := m.GetSession(SessionReasonRestore, "sess-abc")
	noErr(t, err)
	p.expect("get_session", m.id, 1, s2.id, uint32(3), "sess-abc")
	ts2, err := s2.RestoreToplevel(top2, "main")
	noErr(t, err)
	p.expect("restore_toplevel", s2.id, 3, ts2.id, top2.id, "main")

	restored, replaced, tsRestored := 0, 0, 0
	s2.OnRestored = func() { restored++ }
	s2.OnReplaced = func() { replaced++ }
	ts2.OnRestored = func() { tsRestored++ }
	p.event(s2.id, 1, nil)
	p.event(ts2.id, 0, nil)
	p.event(s2.id, 2, nil)
	if restored != 1 || replaced != 1 || tsRestored != 1 || !ts2.Restored {
		t.Errorf("events: restored %d replaced %d toplevel %d (%v)", restored, replaced, tsRestored, ts2.Restored)
	}
	noErr(t, s2.Destroy())
	p.expect("session destroy", s2.id, 0)
	noErr(t, m.Destroy())
	p.expect("manager destroy", m.id, 0)
}

// TestStagingShortEvents checks that a truncated event fails the
// connection without calling its handler with garbage.
func TestStagingShortEvents(t *testing.T) {
	long := order.AppendUint32(nil, 100) // claims 100 bytes, has none
	cases := []struct {
		name string
		make func(p *wirePair, called *int) uint32
		body []byte
	}{
		{"activation done", func(p *wirePair, n *int) uint32 {
			o := &ActivationToken{OnDone: func(string) { *n++ }}
			p.reg(&o.Proxy, o)
			return o.id
		}, long},
		{"icon_size", func(p *wirePair, n *int) uint32 {
			o := &ToplevelIconManager{OnIconSize: func(int32) { *n++ }}
			p.reg(&o.Proxy, o)
			return o.id
		}, nil},
		{"capabilities", func(p *wirePair, n *int) uint32 {
			o := &BackgroundEffectManager{OnCapabilities: func(uint32) { *n++ }}
			p.reg(&o.Proxy, o)
			return o.id
		}, nil},
		{"session created", func(p *wirePair, n *int) uint32 {
			o := &Session{OnCreated: func(string) { *n++ }}
			p.reg(&o.Proxy, o)
			return o.id
		}, long},
	}
	for _, c := range cases {
		p := newWirePair(t)
		called := 0
		id := c.make(p, &called)
		if _, err := p.server.Write(msg(id, 0, c.body)); err != nil {
			t.Fatal(err)
		}
		if err := p.d.Conn().Dispatch(); err == nil {
			t.Errorf("%s: short event not reported", c.name)
		}
		if called != 0 {
			t.Errorf("%s: handler ran on a short event", c.name)
		}
	}
}
