//go:build unix

package wayland_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// List the compositor's globals. Most programs use the window package,
// which drives this one.
func Example() {
	d, err := wayland.Dial() // WAYLAND_DISPLAY in XDG_RUNTIME_DIR
	if err != nil {
		fmt.Println("no compositor:", err)
		return
	}
	defer d.Conn().Close()
	reg, err := d.GetRegistry()
	if err != nil {
		panic(err)
	}
	if err := d.Conn().Roundtrip(); err != nil { // wait for the globals
		panic(err)
	}
	for _, g := range reg.Globals {
		fmt.Println(g.Interface, g.Version)
	}
	if g, ok := reg.Find("wl_compositor"); ok {
		fmt.Println("compositor version", g.Version)
	}
}

// Follow touch points once the seat says it has touch.
func ExampleSeat_GetTouch() {
	var seat *wayland.Seat // bound from the registry
	if seat == nil {
		return
	}
	points := map[int32][2]float64{}
	seat.OnCapabilities = func(caps uint32) {
		if caps&wayland.SeatTouch == 0 {
			return
		}
		t, err := seat.GetTouch()
		if err != nil {
			return
		}
		t.OnDown = func(serial, time, surface uint32, id int32, x, y wayland.Fixed) {
			points[id] = [2]float64{x.Float(), y.Float()}
		}
		t.OnMotion = func(time uint32, id int32, x, y wayland.Fixed) {
			points[id] = [2]float64{x.Float(), y.Float()}
		}
		t.OnUp = func(serial, time uint32, id int32) { delete(points, id) }
		t.OnCancel = func() { clear(points) }
		t.OnFrame = func() { fmt.Println(len(points), "points down") }
	}
}

// IdleNotifier binds a protocol this package has no bindings for,
// here ext_idle_notifier_v1 (ext-idle-notify-v1), with the raw layer.
type IdleNotifier struct{ wayland.Proxy }

// Dispatch handles the notifier's events; it has none.
func (*IdleNotifier) Dispatch(uint16, *wayland.Decoder) error { return nil }

// IdleNotification is ext_idle_notification_v1.
type IdleNotification struct {
	wayland.Proxy
	OnIdle func(idle bool)
}

// Dispatch handles the notification's events: 0 is idled, 1 is resumed.
func (n *IdleNotification) Dispatch(op uint16, _ *wayland.Decoder) error {
	if n.OnIdle != nil && op <= 1 {
		n.OnIdle(op == 0)
	}
	return nil
}

// Bindings for other protocols create objects with Proxy.NewChild, so
// they speak their parent's version, and end them with
// Proxy.SendDestructor, so events still on their way are dropped.
func ExampleProxy_SendDestructor() {
	d, err := wayland.Dial()
	if err != nil {
		fmt.Println("no compositor:", err)
		return
	}
	defer d.Conn().Close()
	reg, err := d.GetRegistry()
	if err != nil {
		panic(err)
	}
	if err := d.Conn().Roundtrip(); err != nil {
		panic(err)
	}
	gn, ok := reg.Find("ext_idle_notifier_v1")
	gs, ok2 := reg.Find("wl_seat")
	if !ok || !ok2 {
		return
	}
	seat := &wayland.Seat{}
	if err := reg.Bind(gs, 1, &seat.Proxy, seat); err != nil {
		panic(err)
	}
	m := &IdleNotifier{}
	if err := reg.Bind(gn, 1, &m.Proxy, m); err != nil {
		panic(err)
	}
	n := &IdleNotification{OnIdle: func(idle bool) { fmt.Println("idle", idle) }}
	m.NewChild(&n.Proxy, n) // version 1, like m
	// get_idle_notification(id, timeout, seat)
	m.Send(1, func(e *wayland.Encoder) {
		e.Uint(n.ID())
		e.Uint(60000) // timeout in milliseconds
		e.Uint(seat.ID())
	})
	if err := d.Conn().Roundtrip(); err != nil {
		panic(err)
	}
	n.SendDestructor(0, nil) // destroy; an idled or resumed already sent is dropped
}

// A string argument marked allow-null="true" is sent as null with
// NullString, here session_id in xdg_session_manager_v1.get_session
// (opcode 1), where null asks for a new session.
func ExampleEncoder_NullString() {
	getSession := func(m, session *wayland.Proxy, reason uint32, id string) error {
		return m.Send(1, func(e *wayland.Encoder) {
			e.Uint(session.ID())
			e.Uint(reason)
			if id == "" {
				e.NullString()
			} else {
				e.String(id)
			}
		})
	}
	_ = getSession
}

// Ask the compositor to draw attention to a surface with
// xdg-activation-v1: a token made without an input serial cannot steal
// focus, so compositors flag the window (its taskbar entry lights up).
// A real app passes its window's surface instead of a new one.
func ExampleActivation() {
	d, err := wayland.Dial()
	if err != nil {
		fmt.Println("no compositor:", err)
		return
	}
	defer d.Conn().Close()
	reg, err := d.GetRegistry()
	if err != nil {
		panic(err)
	}
	if err := d.Conn().Roundtrip(); err != nil {
		panic(err)
	}
	ga, ok := reg.Find("xdg_activation_v1")
	gc, ok2 := reg.Find("wl_compositor")
	if !ok || !ok2 {
		fmt.Println("no xdg-activation")
		return
	}
	a, comp := &wayland.Activation{}, &wayland.Compositor{}
	if err := reg.Bind(ga, 1, &a.Proxy, a); err != nil {
		panic(err)
	}
	if err := reg.Bind(gc, 4, &comp.Proxy, comp); err != nil {
		panic(err)
	}
	surface, err := comp.CreateSurface()
	if err != nil {
		panic(err)
	}
	tok, err := a.GetActivationToken()
	if err != nil {
		panic(err)
	}
	tok.OnDone = func(token string) {
		a.Activate(token, surface)
		tok.Destroy()
	}
	tok.SetSurface(surface)
	tok.Commit()
	if err := d.Conn().Roundtrip(); err != nil { // the token arrives
		panic(err)
	}
}
