// Package render is what package window and the renderers it can use (see
// package gfx/gpu) know of each other.
package render

import (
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
