//go:build unix

package staging_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/platform/wayland/staging"
)

// The compositor announces the icon sizes it prefers with icon_size
// events, ended by done. Set the callbacks before the roundtrip that
// binds the manager reaches the compositor.
func ExampleToplevelIconManager() {
	m := &staging.ToplevelIconManager{}
	m.OnIconSize = func(size int32) { fmt.Println("prefers", size) }
	m.OnDone = func() { fmt.Println("sizes:", m.Sizes) }
	// Bind m from the registry (xdg_toplevel_icon_manager_v1), then
	// call Conn().Roundtrip so the events arrive.
}
