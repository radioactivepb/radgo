package widget

import (
	"image"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// Fit says how an Image fills its rectangle.
type Fit uint8

const (
	FitContain Fit = iota // whole image visible, aspect kept
	FitCover              // fills the rectangle, aspect kept, cropped
	FitFill               // stretched to the rectangle
	FitNone               // natural size, centered
)

// Image shows a picture. Its natural size is the picture's size in
// logical pixels (device pixels divided by Scale), shrunk to fit the
// space it is given. The zero Image is usable and shows nothing until
// SetImage.
type Image struct {
	Base
	src *gfx.Surface
	Fit Fit // how the picture fills the widget; FitContain by default
	// Scale is how many image pixels make one logical pixel (2 for a
	// @2x asset); 0 means 1.
	Scale float64
}

// NewImage returns an Image showing img (converted once to a surface);
// nil shows nothing.
func NewImage(img image.Image) *Image {
	im := &Image{}
	im.SetImage(img)
	return im
}

// SetImage replaces the picture; nil shows nothing. A *gfx.Surface is
// used as it is, without a copy; other images are converted.
func (im *Image) SetImage(img image.Image) {
	switch v := img.(type) {
	case nil:
		im.src = nil
	case *gfx.Surface:
		im.src = v
	default:
		im.src = gfx.FromImage(v)
	}
	im.Relayout()
	im.Invalidate()
}

func (im *Image) natural() Size {
	if im.src == nil {
		return Size{}
	}
	s := im.Scale
	if s <= 0 {
		s = 1
	}
	return Size{float64(im.src.W) / s, float64(im.src.H) / s}
}

// Measure returns the size the Image wants within c (Widget).
func (im *Image) Measure(c Constraints) Size {
	n := im.natural()
	if n.W == 0 || n.H == 0 {
		return c.Clamp(Size{})
	}
	// Shrink to fit, keeping the aspect ratio.
	k := min(1, c.MaxW/n.W, c.MaxH/n.H)
	return c.Clamp(Size{n.W * k, n.H * k})
}

// Paint draws the Image (Widget).
func (im *Image) Paint(p *Painter) {
	if im.src == nil {
		return
	}
	n := im.natural()
	r := im.Bounds()
	var dst gfx.Rect
	switch im.Fit {
	case FitFill:
		dst = r
	case FitNone:
		dst = gfx.Rect{X: (r.W - n.W) / 2, Y: (r.H - n.H) / 2, W: n.W, H: n.H}
	default:
		k := min(r.W/n.W, r.H/n.H)
		if im.Fit == FitCover {
			k = max(r.W/n.W, r.H/n.H)
		}
		w, h := n.W*k, n.H*k
		dst = gfx.Rect{X: (r.W - w) / 2, Y: (r.H - h) / 2, W: w, H: h}
	}
	p.Save()
	p.Clip(r)
	p.Canvas.DrawImage(im.src, dst)
	p.Restore()
}
