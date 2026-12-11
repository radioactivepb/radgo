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
