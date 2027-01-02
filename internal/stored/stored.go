// Package stored lets radlib/video draw a frame where a gfx.Surface has its
// pixels, without a picture in between and without exported API in
// radlib/image/gfx. That package fills the variable in when it is initialised;
// nothing else may set it.
package stored

import "image"

// Pixels is where a picture goes on a surface.
type Pixels struct {
	At      image.Rectangle // the whole picture, in pixels of the surface
	Visible image.Rectangle // the part of it that the clip lets through
	// Pix begins with the first visible pixel. It has rows of Stride bytes.
	Pix    []byte
	Stride int
}

// Opaque returns where surface (a *gfx.Surface) stores an opaque picture that
// is drawn into the rectangle at (x, y) in user coordinates. It reports false if
// drawing is more than storing: the picture wouldn't be upright on whole
// pixels, or a mask, an opacity or a blend mode is set. With true the caller has
// to write all visible pixels, unless there are none, before the surface is used
// again.
var Opaque func(surface any, x, y, w, h float64) (Pixels, bool)
