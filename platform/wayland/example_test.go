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
