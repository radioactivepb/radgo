//go:build linux

package wltest

import (
	"context"
	"errors"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

func state(pressed bool) uint32 {
	if pressed {
		return 1
	}
	return 0
}

// kwinInput is org_kde_kwin_fake_input.
type kwinInput struct {
	wayland.Proxy
	conn *wayland.Conn
}

func (*kwinInput) Dispatch(uint16, *wayland.Decoder) error { return nil }

func newKWinInput(c *wayland.Conn, reg *wayland.Registry, g wayland.Global) (*kwinInput, error) {
	k := &kwinInput{conn: c}
	if g.Version < 4 {
		c.Close()
		return nil, errors.New("wltest: org_kde_kwin_fake_input is too old")
	}
	if err := reg.Bind(g, 4, &k.Proxy, k); err != nil {
		c.Close()
		return nil, err
	}
	k.Send(0, func(e *wayland.Encoder) { e.String("wltest"); e.String("test") }) // authenticate
	return k, c.Roundtrip()
}

func (k *kwinInput) do(op uint16, build func(e *wayland.Encoder)) error {
	if err := k.Send(op, build); err != nil {
		return err
	}
	return k.conn.Roundtrip()
}

func (k *kwinInput) move(dx, dy float64) error {
	return k.do(1, func(e *wayland.Encoder) { e.Fixed(wayland.FixedFrom(dx)); e.Fixed(wayland.FixedFrom(dy)) })
}

func (k *kwinInput) moveTo(x, y float64) error {
	return k.do(9, func(e *wayland.Encoder) { e.Fixed(wayland.FixedFrom(x)); e.Fixed(wayland.FixedFrom(y)) })
}

func (k *kwinInput) button(b uint32, pressed bool) error {
	return k.do(2, func(e *wayland.Encoder) { e.Uint(b); e.Uint(state(pressed)) })
}

func (k *kwinInput) key(code uint32, pressed bool) error {
	return k.do(10, func(e *wayland.Encoder) { e.Uint(code); e.Uint(state(pressed)) })
}

func (k *kwinInput) close() { k.conn.Close() }

// mutterInput is a session of org.gnome.Mutter.RemoteDesktop.
type mutterInput struct {
	bus  *dbus.Client
	path string
	x, y float64 // where the pointer is
}

const mutterDesktop = "org.gnome.Mutter.RemoteDesktop"

func newMutterInput() (*mutterInput, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bus, err := mutterBus(ctx)
	if err != nil {
		return nil, err
	}
	vs, err := bus.Call(ctx, mutterDesktop, "/org/gnome/Mutter/RemoteDesktop", mutterDesktop, "CreateSession", "")
	if err != nil || len(vs) != 1 {
		bus.Close()
		return nil, errors.Join(errors.New("wltest: no Mutter to give input to"), err)
	}
	m := &mutterInput{bus: bus}
	m.path, _ = vs[0].(string)
	if err := m.call("Start", ""); err != nil {
		bus.Close()
		return nil, err
	}
	// Only moves by a distance work without a screen cast: start from a
	// corner that is known.
	return m, m.home()
}

func (m *mutterInput) call(method, sig string, args ...any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := m.bus.Call(ctx, mutterDesktop, m.path, mutterDesktop+".Session", method, sig, args...)
	return err
}

func (m *mutterInput) home() error {
	m.x, m.y = 0, 0
	return m.call("NotifyPointerMotionRelative", "dd", -1e5, -1e5)
}

func (m *mutterInput) move(dx, dy float64) error {
	m.x, m.y = m.x+dx, m.y+dy
	return m.call("NotifyPointerMotionRelative", "dd", dx, dy)
}

func (m *mutterInput) moveTo(x, y float64) error { return m.move(x-m.x, y-m.y) }

func (m *mutterInput) button(b uint32, pressed bool) error {
	return m.call("NotifyPointerButton", "ib", int32(b), pressed)
}

func (m *mutterInput) key(code uint32, pressed bool) error {
	return m.call("NotifyKeyboardKeycode", "ub", code, pressed)
}

func (m *mutterInput) close() {
	m.call("Stop", "")
	m.bus.Close()
}

// MutterBusEnv names the session bus of the Mutter in $WAYLAND_DISPLAY, for
// tests that have DBUS_SESSION_BUS_ADDRESS taken away (package testutil).
const MutterBusEnv = "RADUI_E2E_MUTTER_BUS"

func mutterBus(ctx context.Context) (*dbus.Client, error) {
	a := os.Getenv(MutterBusEnv)
	if a == "" {
		return dbus.SessionClientContext(ctx)
	}
	network, addr, err := dbus.ParseAddress(a)
	if err != nil {
		return nil, err
	}
	c, err := dbus.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return dbus.NewClient(c), nil
}
