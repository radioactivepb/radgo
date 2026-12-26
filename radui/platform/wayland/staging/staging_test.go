//go:build unix

package staging_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland"
	"git.radon.win/radon/radgo/radui/platform/wayland/staging"
)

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

func TestActivationWire(t *testing.T) {
	p := newWirePair(t)
	a := &wayland.Activation{}
	p.reg(&a.Proxy, a)
	s := &wayland.Surface{}
	p.reg(&s.Proxy, s)
	seat := &wayland.Seat{}
	p.reg(&seat.Proxy, seat)

	tok, err := a.GetActivationToken()
	noErr(t, err)
	p.expect("get_activation_token", a.ID(), 1, tok.ID())
	noErr(t, tok.SetSerial(77, seat))
	p.expect("set_serial", tok.ID(), 0, uint32(77), seat.ID())
	noErr(t, tok.SetAppID("win.radon.term"))
	p.expect("set_app_id", tok.ID(), 1, "win.radon.term")
	noErr(t, tok.SetSurface(s))
	p.expect("set_surface", tok.ID(), 2, s.ID())
	noErr(t, tok.Commit())
	p.expect("commit", tok.ID(), 3)

	var got string
	tok.OnDone = func(v string) { got = v }
	p.event(tok.ID(), 0, strArg("tok-123"))
	if got != "tok-123" || tok.Token != "tok-123" {
		t.Errorf("done: got %q, Token %q", got, tok.Token)
	}

	noErr(t, a.Activate("tok-123", s))
	p.expect("activate", a.ID(), 2, "tok-123", s.ID())
	noErr(t, tok.Destroy())
	p.expect("token destroy", tok.ID(), 4)
	noErr(t, a.Destroy())
	p.expect("activation destroy", a.ID(), 0)

	// A done event already on its way to the destroyed token is dropped.
	got = ""
	p.event(tok.ID(), 0, strArg("late"))
	if got != "" {
		t.Error("done delivered to a destroyed token")
	}
}

func TestToplevelIconWire(t *testing.T) {
	p := newWirePair(t)
	m := &staging.ToplevelIconManager{}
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

func TestBackgroundEffectWire(t *testing.T) {
	p := newWirePair(t)
	m := &staging.BackgroundEffectManager{}
	p.reg(&m.Proxy, m)
	s := &wayland.Surface{}
	p.reg(&s.Proxy, s)
	r := &wayland.Region{}
	p.reg(&r.Proxy, r)

	var flags []uint32
	m.OnCapabilities = func(v uint32) { flags = append(flags, v) }
	p.event(m.ID(), 0, le.AppendUint32(nil, staging.BackgroundEffectBlur))
	p.event(m.ID(), 0, le.AppendUint32(nil, 0))
	if len(flags) != 2 || flags[0] != 1 || flags[1] != 0 || m.Capabilities != 0 {
		t.Errorf("capabilities: %v, field %d", flags, m.Capabilities)
	}

	fx, err := m.GetBackgroundEffect(s)
	noErr(t, err)
	p.expect("get_background_effect", m.ID(), 1, fx.ID(), s.ID())
	noErr(t, fx.SetBlurRegion(r))
	p.expect("set_blur_region", fx.ID(), 1, r.ID())
	noErr(t, fx.SetBlurRegion(nil))
	p.expect("set_blur_region null", fx.ID(), 1, uint32(0))
	noErr(t, fx.Destroy())
	p.expect("effect destroy", fx.ID(), 0)
	noErr(t, m.Destroy())
	p.expect("manager destroy", m.ID(), 0)
}

func TestKWinBlurWire(t *testing.T) {
	p := newWirePair(t)
	m := &staging.KWinBlurManager{}
	p.reg(&m.Proxy, m)
	s := &wayland.Surface{}
	p.reg(&s.Proxy, s)
	r := &wayland.Region{}
	p.reg(&r.Proxy, r)

	b, err := m.Create(s)
	noErr(t, err)
	p.expect("create", m.ID(), 0, b.ID(), s.ID())
	noErr(t, b.SetRegion(r))
	p.expect("set_region", b.ID(), 1, r.ID())
	noErr(t, b.SetRegion(nil))
	p.expect("set_region null", b.ID(), 1, uint32(0))
	noErr(t, b.Commit())
	p.expect("commit", b.ID(), 0)
	noErr(t, b.Release())
	p.expect("release", b.ID(), 2)
	noErr(t, m.Unset(s))
	p.expect("unset", m.ID(), 1, s.ID())
}

func TestSessionWire(t *testing.T) {
	p := newWirePair(t)
	m := &staging.SessionManager{}
	p.reg(&m.Proxy, m)
	top := &wayland.Toplevel{}
	p.reg(&top.Proxy, top)
	top2 := &wayland.Toplevel{}
	p.reg(&top2.Proxy, top2)

	// A new session: the id is a null string.
	s, err := m.GetSession(staging.SessionReasonLaunch, "")
	noErr(t, err)
	p.expect("get_session null", m.ID(), 1, s.ID(), uint32(1), uint32(0))
	if s.SessionID != "" {
		t.Errorf("SessionID of a new session = %q before created", s.SessionID)
	}

	var created string
	s.OnCreated = func(id string) { created = id }
	p.event(s.ID(), 0, strArg("sess-abc"))
	if created != "sess-abc" || s.SessionID != "sess-abc" {
		t.Errorf("created: %q, SessionID %q", created, s.SessionID)
	}

	ts, err := s.AddToplevel(top, "main")
	noErr(t, err)
	p.expect("add_toplevel", s.ID(), 2, ts.ID(), top.ID(), "main")
	noErr(t, ts.Rename("main-2"))
	p.expect("rename", ts.ID(), 1, "main-2")
	noErr(t, ts.Destroy())
	p.expect("toplevel session destroy", ts.ID(), 0)
	noErr(t, s.RemoveToplevel("main-2"))
	p.expect("remove_toplevel", s.ID(), 4, "main-2")
	noErr(t, s.Remove())
	p.expect("remove", s.ID(), 1)

	// Restoring a known session.
	s2, err := m.GetSession(staging.SessionReasonRestore, "sess-abc")
	noErr(t, err)
	p.expect("get_session", m.ID(), 1, s2.ID(), uint32(3), "sess-abc")
	if s2.SessionID != "sess-abc" {
		t.Errorf("SessionID after GetSession = %q, want the id asked for", s2.SessionID)
	}
	ts2, err := s2.RestoreToplevel(top2, "main")
	noErr(t, err)
	p.expect("restore_toplevel", s2.ID(), 3, ts2.ID(), top2.ID(), "main")

	restored, replaced, tsRestored := 0, 0, 0
	s2.OnRestored = func() { restored++ }
	s2.OnReplaced = func() { replaced++ }
	ts2.OnRestored = func() { tsRestored++ }
	p.event(s2.ID(), 1, nil)
	p.event(ts2.ID(), 0, nil)
	p.event(s2.ID(), 2, nil)
	if restored != 1 || replaced != 1 || tsRestored != 1 || !ts2.Restored {
		t.Errorf("events: restored %d replaced %d toplevel %d (%v)", restored, replaced, tsRestored, ts2.Restored)
	}
	noErr(t, s2.Destroy())
	p.expect("session destroy", s2.ID(), 0)
	noErr(t, m.Destroy())
	p.expect("manager destroy", m.ID(), 0)
}

// TestStagingShortEvents checks that a truncated event fails the
// connection without calling its handler with garbage.
func TestStagingShortEvents(t *testing.T) {
	long := le.AppendUint32(nil, 100) // claims 100 bytes, has none
	cases := []struct {
		name string
		make func(p *wirePair, called *int) uint32
		body []byte
	}{
		{"activation done", func(p *wirePair, n *int) uint32 {
			o := &wayland.ActivationToken{OnDone: func(string) { *n++ }}
			p.reg(&o.Proxy, o)
			return o.ID()
		}, long},
		{"icon_size", func(p *wirePair, n *int) uint32 {
			o := &staging.ToplevelIconManager{OnIconSize: func(int32) { *n++ }}
			p.reg(&o.Proxy, o)
			return o.ID()
		}, nil},
		{"capabilities", func(p *wirePair, n *int) uint32 {
			o := &staging.BackgroundEffectManager{OnCapabilities: func(uint32) { *n++ }}
			p.reg(&o.Proxy, o)
			return o.ID()
		}, nil},
		{"session created", func(p *wirePair, n *int) uint32 {
			o := &staging.Session{OnCreated: func(string) { *n++ }}
			p.reg(&o.Proxy, o)
			return o.ID()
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

// #211: a new-id request refused as too large must not use up its id:
// libwayland-server kills a client whose next new id skips one.
func TestSessionRefusedNewIDFreed(t *testing.T) {
	p := newWirePair(t)
	m := &staging.SessionManager{}
	p.reg(&m.Proxy, m)

	long := strings.Repeat("x", 4076)
	if s, err := m.GetSession(staging.SessionReasonRestore, long); err == nil || s != nil {
		t.Fatalf("oversized get_session = %v, %v; want nil and an error", s, err)
	}
	s, err := m.GetSession(staging.SessionReasonLaunch, "")
	noErr(t, err)
	p.expect("get_session", m.ID(), 1, s.ID(), uint32(1), uint32(0))
	if want := m.ID() + 1; s.ID() != want {
		t.Errorf("new id after a refused get_session = %d, want %d", s.ID(), want)
	}
	top := &wayland.Toplevel{}
	p.reg(&top.Proxy, top)
	for _, f := range []func() (*staging.ToplevelSession, error){
		func() (*staging.ToplevelSession, error) { return s.AddToplevel(top, long) },
		func() (*staging.ToplevelSession, error) { return s.RestoreToplevel(top, long) },
	} {
		if ts, err := f(); err == nil || ts != nil {
			t.Fatalf("oversized toplevel session = %v, %v; want nil and an error", ts, err)
		}
	}
	// The longest name that fits is still sent.
	ts, err := s.AddToplevel(top, long[:4075])
	noErr(t, err)
	if want := top.ID() + 1; ts.ID() != want {
		t.Errorf("new id after refused requests = %d, want %d", ts.ID(), want)
	}
}

// TestDialogWire checks xdg-dialog-v1 against staging/xdg-dialog/
// xdg-dialog-v1.xml: xdg_wm_dialog_v1 destroy (0) and get_xdg_dialog
// (1: new_id, object toplevel); xdg_dialog_v1 destroy (0), set_modal
// (1) and unset_modal (2), none with arguments.
func TestDialogWire(t *testing.T) {
	p := newWirePair(t)
	m := &wayland.WmDialog{}
	p.reg(&m.Proxy, m)
	top := &wayland.Toplevel{}
	p.reg(&top.Proxy, top)

	d, err := m.GetDialog(top)
	noErr(t, err)
	p.expect("get_xdg_dialog", m.ID(), 1, d.ID(), top.ID())
	noErr(t, d.SetModal())
	p.expect("set_modal", d.ID(), 1)
	noErr(t, d.UnsetModal())
	p.expect("unset_modal", d.ID(), 2)
	noErr(t, d.Destroy())
	p.expect("dialog destroy", d.ID(), 0)
	noErr(t, m.Destroy())
	p.expect("wm_dialog destroy", m.ID(), 0)
}

// TestLayerShellWire checks zwlr_layer_shell_v1 and zwlr_layer_surface_v1
// against wlr-layer-shell-unstable-v1.xml, version 4.
func TestLayerShellWire(t *testing.T) {
	p := newWirePair(t)
	m := &staging.LayerShell{}
	p.reg(&m.Proxy, m)
	surf, out := &wayland.Surface{}, &wayland.Output{}
	p.reg(&surf.Proxy, surf)
	p.reg(&out.Proxy, out)

	l, err := m.GetLayerSurface(surf, nil, staging.LayerOverlay, "launcher")
	noErr(t, err)
	p.expect("get_layer_surface", m.ID(), 0, l.ID(), surf.ID(), uint32(0), uint32(3), "launcher")
	l2, err := m.GetLayerSurface(surf, out, staging.LayerBackground, "")
	noErr(t, err)
	p.expect("get_layer_surface on an output", m.ID(), 0, l2.ID(), surf.ID(), out.ID(), uint32(0), "")

	noErr(t, l.SetSize(0, 32))
	p.expect("set_size", l.ID(), 0, uint32(0), uint32(32))
	noErr(t, l.SetAnchor(staging.LayerAnchorTop|staging.LayerAnchorLeft|staging.LayerAnchorRight))
	p.expect("set_anchor", l.ID(), 1, uint32(13))
	noErr(t, l.SetExclusiveZone(-1))
	p.expect("set_exclusive_zone", l.ID(), 2, int32(-1))
	noErr(t, l.SetMargin(1, 2, 3, -4))
	p.expect("set_margin", l.ID(), 3, int32(1), int32(2), int32(3), int32(-4))
	noErr(t, l.SetKeyboardInteractivity(staging.LayerKeyboardOnDemand))
	p.expect("set_keyboard_interactivity", l.ID(), 4, uint32(2))
	pop := &wayland.Popup{}
	p.reg(&pop.Proxy, pop)
	noErr(t, l.GetPopup(pop))
	p.expect("get_popup", l.ID(), 5, pop.ID())
	noErr(t, l.AckConfigure(77))
	p.expect("ack_configure", l.ID(), 6, uint32(77))
	noErr(t, l.SetLayer(staging.LayerBottom))
	p.expect("set_layer", l.ID(), 8, uint32(1))

	var got [3]uint32
	closed := 0
	l.OnConfigure = func(s, w, h uint32) { got = [3]uint32{s, w, h} }
	l.OnClosed = func() { closed++ }
	p.event(l.ID(), 0, le.AppendUint32(le.AppendUint32(le.AppendUint32(nil, 9), 800), 600))
	if got != [3]uint32{9, 800, 600} {
		t.Errorf("configure = %v", got)
	}
	p.event(l.ID(), 1, nil)
	if closed != 1 {
		t.Errorf("closed ran %d times", closed)
	}
	noErr(t, l.Destroy())
	p.expect("layer surface destroy", l.ID(), 7)

	// A refused namespace uses up no id, and the longest one that fits is sent.
	long := strings.Repeat("x", 4096)
	if l, err := m.GetLayerSurface(surf, nil, 0, long); err == nil || l != nil {
		t.Fatalf("oversized namespace = %v, %v; want nil and an error", l, err)
	}
	l3, err := m.GetLayerSurface(surf, nil, 0, long[:4067])
	noErr(t, err)
	p.expect("longest namespace", m.ID(), 0, l3.ID(), surf.ID(), uint32(0), uint32(0), long[:4067])
}
