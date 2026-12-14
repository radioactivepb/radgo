//go:build unix

package wayland_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/platform/wayland"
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

// TokenManager binds a protocol this package has no bindings for,
// here xdg_activation_v1, with the raw layer.
type TokenManager struct{ wayland.Proxy }

// Dispatch handles the manager's events; it has none.
func (*TokenManager) Dispatch(uint16, *wayland.Decoder) error { return nil }

// Token is xdg_activation_token_v1.
type Token struct {
	wayland.Proxy
	OnDone func(token string)
}

// Dispatch handles the token's events: 0 is done(token).
func (t *Token) Dispatch(op uint16, d *wayland.Decoder) error {
	if op == 0 {
		if s := d.String(); d.Err == nil && t.OnDone != nil {
			t.OnDone(s)
		}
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
	g, ok := reg.Find("xdg_activation_v1")
	if !ok {
		return
	}
	m := &TokenManager{}
	if err := reg.Bind(g, 1, &m.Proxy, m); err != nil {
		panic(err)
	}
	tok := &Token{OnDone: func(s string) { fmt.Println("token", s) }}
	m.NewChild(&tok.Proxy, tok)                                           // version 1, like m
	m.Send(1, func(e *wayland.Encoder) { e.Uint(tok.ID()) })              // get_activation_token
	tok.Send(1, func(e *wayland.Encoder) { e.String("org.example.App") }) // set_app_id
	tok.Send(3, nil)                                                      // commit
	if err := d.Conn().Roundtrip(); err != nil {
		panic(err)
	}
	tok.SendDestructor(4, nil) // destroy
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
