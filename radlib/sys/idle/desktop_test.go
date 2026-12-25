//go:build unix && !darwin

package idle

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// What real desktops answer. KWin 5.27 under Wayland refuses
// GetSessionIdleTime with NotSupported and offers ext_idle_notifier_v1
// version 1; logind's session then has IdleHint false and IdleSinceHint
// 0, which nothing ever set. KDE's locker on X11 (in ksmserver) answers
// GetSessionIdleTime in milliseconds (18263 after 18 seconds).

// compositor is a Wayland compositor that only knows idle notifications.
type compositor struct {
	l       net.Listener
	version uint32
	conns   chan *compositorConn
	// after says what follows the notification request's sync: "" answers
	// it, "error" sends wl_display.error, "close" hangs up, "drop"
	// answers and then hangs up.
	after    string
	accepted atomic.Int32
}

type compositorConn struct {
	net.Conn
	request uint16 // the get_..._notification request's opcode
	timeout uint32 // milliseconds
}

func startCompositor(t *testing.T, version uint32) *compositor {
	t.Helper()
	return startCompositorAfter(t, version, "")
}

func startCompositorAfter(t *testing.T, version uint32, after string) *compositor {
	t.Helper()
	sock := filepath.Join(testutil.IsolateSession(t), "wl")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("no unix sockets:", err)
	}
	t.Cleanup(func() { l.Close() })
	t.Setenv("WAYLAND_DISPLAY", sock)
	c := &compositor{l: l, version: version, after: after, conns: make(chan *compositorConn, 8)}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			c.accepted.Add(1)
			t.Cleanup(func() { conn.Close() })
			go c.serve(conn)
		}
	}()
	return c
}

func (c *compositor) serve(conn net.Conn) {
	for {
		obj, op, args, err := wlRead(conn)
		if err != nil {
			return
		}
		switch {
		case obj == wlDisplay && op == 0 && binary.NativeEndian.Uint32(args) != wlCallback:
			// The sync after the notification request.
			switch c.after {
			case "error":
				conn.Write(wlMessage(nil, wlDisplay, 0, wlUint(wlNotifier), wlUint(0), wlString("no")))
			case "close":
				conn.Close()
			case "drop":
				conn.Write(wlMessage(nil, wlBound, 0, wlUint(0)))
				conn.Close()
			default:
				conn.Write(wlMessage(nil, wlBound, 0, wlUint(0)))
			}
		case obj == wlDisplay && op == 0: // sync, after get_registry
			var b []byte
			for i, g := range []struct {
				iface   string
				version uint32
			}{{"wl_compositor", 5}, {"wl_seat", 8}, {notifierIface, c.version}} {
				if g.version != 0 {
					b = wlMessage(b, wlRegistry, 0, wlUint(uint32(i+1)), wlString(g.iface), wlUint(g.version))
				}
			}
			conn.Write(wlMessage(b, wlCallback, 0, wlUint(0)))
		case obj == wlNotifier:
			if len(args) == 12 && (c.after == "" || c.after == "drop") {
				c.conns <- &compositorConn{conn, op, binary.NativeEndian.Uint32(args[4:])}
			}
		}
	}
}

// send sends idled (0) or resumed (1).
func (c *compositorConn) send(event uint16) { c.Write(wlMessage(nil, wlNotify, event)) }

func nextEvent(t *testing.T, events <-chan Event) Event {
	t.Helper()
	select {
	case ev := <-events:
		return ev
	case <-time.After(testutil.ScaleMax(10*time.Second, 40*time.Second)):
		t.Fatal("no event")
		return Event{}
	}
}

// Under KDE Plasma Wayland the compositor's notification is the only
// source: Watch never reported idle there.
func TestWaylandNotify(t *testing.T) {
	ss := startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	sys := startBus(t, "DBUS_SYSTEM_BUS_ADDRESS")
	comp := startCompositor(t, 1)
	ss.Export(ssPath, ssName, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetSessionIdleTime": {Out: "u", Call: func(*dbus.Message, []any) ([]any, error) {
			return nil, &dbus.CallError{Name: "org.freedesktop.DBus.Error.NotSupported", Message: "GetSessionIdleTime is not supported on this platform"}
		}},
		"GetActive": {Out: "b", Call: func(*dbus.Message, []any) ([]any, error) { return []any{false}, nil }},
	}})
	sys.Export(session, sessIfc, &dbus.Interface{Props: map[string]dbus.Prop{
		"Type":          {Sig: "s", Get: func() any { return "wayland" }},
		"IdleHint":      {Sig: "b", Get: func() any { return false }},
		"IdleSinceHint": {Sig: "t", Get: func() any { return uint64(0) }},
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ss.RequestName(ctx, ssName, dbus.NameFlagDoNotQueue)
	sys.RequestName(ctx, login, dbus.NameFlagDoNotQueue)

	// Nothing can tell how long the user has been away: not zero.
	if d, err := Time(ctx); err != ErrUnsupported {
		t.Errorf("Time %v %v, want ErrUnsupported", d, err)
	}

	events, err := Watch(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if ev := nextEvent(t, events); ev.Idle || ev.For != 0 {
		t.Errorf("first event %+v", ev)
	}
	conn := <-comp.conns
	if conn.request != 1 || conn.timeout != 3600000 {
		t.Errorf("request %d with %d ms", conn.request, conn.timeout)
	}
	conn.send(0)
	if ev := nextEvent(t, events); !ev.Idle || ev.For < time.Hour {
		t.Errorf("idled: %+v", ev)
	}
	conn.send(1)
	if ev := nextEvent(t, events); ev.Idle || ev.For != 0 {
		t.Errorf("resumed: %+v", ev)
	}
	// The compositor restarts: the next poll connects again.
	conn.send(0)
	nextEvent(t, events)
	conn.Close()
	if ev := nextEvent(t, events); ev.Idle {
		t.Errorf("connection closed: %+v", ev)
	}
	select {
	case conn = <-comp.conns:
	case <-time.After(testutil.ScaleMax(12*time.Second, 40*time.Second)):
		t.Fatal("no second connection")
	}
	conn.send(0)
	if ev := nextEvent(t, events); !ev.Idle {
		t.Errorf("idled again: %+v", ev)
	}
}

// Version 2 offers a notification that idle inhibitors do not hold back.
func TestWaylandNotifyVersion2(t *testing.T) {
	for _, have := range []uint32{2, 7} {
		comp := startCompositor(t, have)
		ctx, cancel := context.WithCancel(context.Background())
		events, err := Watch(ctx, 1500*time.Microsecond)
		if err != nil {
			t.Fatal(err)
		}
		conn := <-comp.conns
		if conn.request != 2 || conn.timeout != 1 {
			t.Errorf("request %d with %d ms", conn.request, conn.timeout)
		}
		nextEvent(t, events)
		cancel()
		for range events {
		}
	}
}

// A compositor without the protocol (GNOME's has its own IdleMonitor)
// leaves the other sources.
func TestWaylandWithoutNotify(t *testing.T) {
	ss := startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	startCompositor(t, 0)
	ss.Export(ssPath, ssName, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetSessionIdleTime": {Out: "u", Call: func(*dbus.Message, []any) ([]any, error) { return []any{uint32(90)}, nil }},
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ss.RequestName(ctx, ssName, dbus.NameFlagDoNotQueue)
	events, err := Watch(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if ev := nextEvent(t, events); !ev.Idle || ev.For != 90*time.Second {
		t.Errorf("event %+v", ev)
	}
}

// KDE's locker owns org.kde.screensaver too, and counts in milliseconds.
func TestKDEMilliseconds(t *testing.T) {
	ss := startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	var n atomic.Uint32
	n.Store(18263)
	ss.Export(ssPath, ssName, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetSessionIdleTime": {Out: "u", Call: func(*dbus.Message, []any) ([]any, error) { return []any{n.Load()}, nil }},
	}})
	ctx := context.Background()
	ss.RequestName(ctx, ssName, dbus.NameFlagDoNotQueue)
	ss.RequestName(ctx, "org.kde.screensaver", dbus.NameFlagDoNotQueue)
	if d, err := Time(ctx); err != nil || d != 18263*time.Millisecond {
		t.Errorf("Time %v %v", d, err)
	}
}

func TestHintIdle(t *testing.T) {
	ago := uint64(time.Now().Add(-time.Minute).UnixMicro())
	for _, c := range []struct {
		kind  string
		hint  bool
		since uint64
		min   time.Duration
		err   error
	}{
		{"wayland", false, 0, 0, ErrUnsupported}, // never set
		{"x11", false, ago, 0, nil},              // set, and active again
		{"wayland", true, ago, time.Minute, nil},
		{"tty", false, ago, time.Minute, nil}, // the terminal's last input
		{"tty", false, 0, 0, ErrUnsupported},
	} {
		d, err := hintIdle(map[string]any{"Type": c.kind, "IdleHint": c.hint, "IdleSinceHint": c.since})
		if err != c.err || d < c.min || d > c.min+time.Minute/2 {
			t.Errorf("%s %v %d: %v %v", c.kind, c.hint, c.since, d, err)
		}
	}
}

// A compositor that refuses the notification, with an error or by
// hanging up, has none to give: it is not asked again.
func TestWaylandRefused(t *testing.T) {
	for _, after := range []string{"error", "close"} {
		t.Run(after, func(t *testing.T) {
			comp := startCompositorAfter(t, 1, after)
			if _, err := dialWaylandIdle(context.Background(), time.Minute, make(chan struct{}, 1)); err != ErrUnsupported {
				t.Errorf("dial: %v, want ErrUnsupported", err)
			}
			b := &buses{threshold: time.Minute, changed: make(chan struct{}, 1)}
			defer b.close()
			for range 3 {
				if _, ok := b.compositor(context.Background()); ok {
					t.Error("a refused notification counts")
				}
			}
			if n := comp.accepted.Load(); n != 2 {
				t.Errorf("%d connections, want 2", n)
			}
		})
	}
}

// A compositor that drops the connection later is dialed again, but not
// at once.
func TestWaylandRedialWaits(t *testing.T) {
	comp := startCompositorAfter(t, 1, "drop")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &buses{threshold: time.Hour, changed: make(chan struct{}, 1)}
	defer b.close()
	if _, ok := b.compositor(ctx); !ok {
		t.Fatal("no notification")
	}
	<-b.changed // the connection has ended
	for range 100 {
		b.compositor(ctx)
	}
	if n := comp.accepted.Load(); n != 1 {
		t.Errorf("%d connections within %v, want 1", n, waylandRedial)
	}
	b.dialed = time.Now().Add(-waylandRedial)
	if _, ok := b.compositor(ctx); !ok || comp.accepted.Load() != 2 {
		t.Errorf("not dialed again: %d connections", comp.accepted.Load())
	}
}

// A compositor that never answers does not hold up the caller.
func TestWaylandSilent(t *testing.T) {
	sock := filepath.Join(testutil.IsolateSession(t), "wl")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("no unix sockets:", err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		io.Copy(io.Discard, c)
	}()
	t.Setenv("WAYLAND_DISPLAY", sock)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := dialWaylandIdle(ctx, time.Minute, make(chan struct{}, 1)); err == nil {
		t.Error("connected to a silent compositor")
	}
	if d := time.Since(start); d > testutil.ScaleMax(time.Second, 1500*time.Millisecond) {
		t.Errorf("took %v", d)
	}
}
