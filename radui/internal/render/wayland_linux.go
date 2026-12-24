package render

import (
	"errors"
	"image"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

type platform struct {
	// Wayland readies the renderer for the windows of a connection.
	Wayland func(reg *wayland.Registry) Display
}

// ErrUnsupported marks errors after which it is no use trying again.
var ErrUnsupported = errors.New("the renderer can't draw this window")

// ErrBusy marks errors that say nothing against the renderer: trying again
// later will do.
var ErrBusy = errors.New("the graphics card is busy")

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

// WindowOptions say how a window is shown.
type WindowOptions struct {
	Translucent bool // the content may be see-through
	Decorated   bool // there is a border around the content, which may be
}

// Window draws one surface. After an error it is of no more use.
type Window interface {
	// Ready reports whether a frame can begin whose buffer has that size.
	// If not, the connection is woken up when it is worth asking again.
	Ready(size image.Point) (bool, error)
	// Begin starts a frame after Ready was true for size. The canvas is the
	// part content of the buffer.
	Begin(size image.Point, content image.Rectangle) (Canvas, error)
	// End sends the frame off and attaches its buffer to the surface; the
	// caller adds the damage and commits. Only damage, in pixels of the
	// content, differs from the last frame; nil means that everything may.
	// border, if not nil, is a new picture of what is around the content,
	// of the buffer's size.
	End(damage []image.Rectangle, border *gfx.Surface) error
	// Drop ends the frame without showing it.
	Drop()
	Close()
}
