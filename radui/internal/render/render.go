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
