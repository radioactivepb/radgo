// Package render is what package window and the renderers it can use (see
// package gfx/gpu) know of each other.
package render

import (
	"errors"
	"image"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Renderer is the inside of a window.Renderer: a way in for each platform
// that it works on.
type Renderer struct{ platform }

// Canvas is a window.FrameCanvas.
type Canvas interface {
	gfx.Canvas
	Kept() bool
	CopyArea(r image.Rectangle, to image.Point)
	LCDText() bool
}

// BackdropCanvas is a Canvas that can keep a copy of its pixels from frame to
// frame, for what stays the same under something that changes.
type BackdropCanvas interface {
	// SaveBackdrop keeps a copy of all pixels as they are now. It reports
	// whether it could.
	SaveBackdrop() bool
	// DrawBackdrop copies the pixels r back, whatever the transform and the
	// clip. It reports false when nothing is kept: a canvas drops the copy
	// after a frame that hasn't used it.
	DrawBackdrop(r image.Rectangle) bool
}

// ErrUnsupported marks errors after which it is no use trying again.
var ErrUnsupported = errors.New("the renderer can't draw this window")

// ErrBusy marks errors that say nothing against the renderer: trying again
// later will do.
var ErrBusy = errors.New("the graphics card is busy")

// Card is what a display knows of its graphics card.
type Card struct {
	Name     string
	NoHelper error // why the driver runs in the app and not in a helper
}

// WindowOptions say how a window is shown.
type WindowOptions struct {
	Translucent bool // the content may be see-through
	Decorated   bool // there is a border around the content, which may be
}

// Corner is a round corner of a window's content.
type Corner struct {
	At image.Point // in the content
	// Cut says how much of each pixel goes. Under is added in its place, and
	// has the same size. Neither changes any more.
	Cut   *gfx.Mask
	Under *gfx.Surface
}

// CornerWindow is a Window that can show its content with round corners.
type CornerWindow interface {
	// SetCorners says which ones the next frames have, from their End on.
	// The canvas keeps the pixels that are cut away.
	SetCorners([]Corner)
}

// ChangingWindow is a Window that can change how it draws between frames.
type ChangingWindow interface {
	// Again reports, once each time, that it is worth drawing the whole window
	// again though nothing in it has changed. The display's wake function is
	// called when it is time to ask.
	Again() bool
	// HDR reports whether the last frame has shown HDR video with its light.
	HDR() bool
}

// Window draws one surface. After an error it is of no more use.
type Window interface {
	// Ready reports whether a frame can begin whose buffer has that size.
	// If not, the display's wake function is called when it is worth asking
	// again.
	Ready(size image.Point) (bool, error)
	// Begin starts a frame after Ready was true for size. The canvas is the
	// part content of the buffer.
	Begin(size image.Point, content image.Rectangle) (Canvas, error)
	// End sends the frame off and shows it. On Wayland it only attaches the
	// buffer to the surface, and the caller adds the damage and commits. Only damage, in pixels of the
	// content, differs from the last frame; nil means that everything may.
	// border, if not nil, is a new picture of what is around the content,
	// of the buffer's size.
	End(damage []image.Rectangle, border *gfx.Surface) error
	// Drop ends the frame without showing it.
	Drop()
	// Err returns why nothing more can be drawn, or nil. The display's wake
	// function is called when that changes between frames: what was drawn
	// last may be lost too.
	Err() error
	Close()
}
