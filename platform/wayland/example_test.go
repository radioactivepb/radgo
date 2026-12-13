//go:build unix

package wayland_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/platform/wayland"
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
