package render

import (
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

type platform struct {
	// Wayland readies the renderer for the windows of a connection.
	Wayland func(reg *wayland.Registry) Display
}

// Display draws the windows of one connection. Its methods and those of
// its windows belong on the goroutine that dispatches the connection.
type Display interface {
	// NewWindow makes what draws the surface s, whose buffers all come
	// from it until its Close. It is nil without an error while the
	// graphics card is being opened, which goes on in the background.
	NewWindow(s *wayland.Surface, o WindowOptions) (Window, error)
	// Card returns the graphics card's name once it is known.
	Card() string
	Close()
}
