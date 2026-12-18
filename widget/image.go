package widget

import (
	"image"
	"math"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// Fit says how an Image fills its rectangle.
type Fit uint8

const (
	FitContain Fit = iota // whole image visible, aspect kept
	FitCover              // fills the rectangle, aspect kept, cropped
	FitFill               // stretched to the rectangle
	FitNone               // natural size, centered
)

// Image shows a picture, or an animated GIF, APNG or WebP
// (SetAnimation, DecodeAnimation). Its natural size is the picture's
// size in logical pixels (device pixels divided by Scale), shrunk to
// fit the space it is given. The zero Image is usable and shows nothing
// until SetImage.
type Image struct {
	Base
	src *gfx.Surface
	Fit Fit // how the picture fills the widget; FitContain by default
	// Scale is how many image pixels make one logical pixel (2 for a
	// @2x asset); 0 means 1.
	Scale float64
	// Zoomable lets the user zoom into the picture with a pinch (two
	// fingers on a touchscreen or a touchpad), from 1 up to MaxZoom,
	// and move the zoomed picture with the pinch. The widget's size
	// does not change; the picture is clipped to it.
	Zoomable bool

	zoom  float64   // 0 means 1
	pan   gfx.Point // the zoomed picture's offset from centred
	zoom0 float64   // the zoom when the pinch began

	play   *imageAnim // the animation SetAnimation plays, if any
	paused bool
}

// MaxZoom is the largest zoom a pinch gives an Image.
const MaxZoom = 8

// Zoom returns the picture's zoom: 1 when it is not zoomed.
func (im *Image) Zoom() float64 {
	if im.zoom <= 0 {
		return 1
	}
	return im.zoom
}

// SetZoom zooms the picture to z (1 to MaxZoom), centred on the
// widget's centre; 1 shows it whole again.
func (im *Image) SetZoom(z float64) {
	if math.IsNaN(z) {
		z = 1
	}
	z = max(1, min(MaxZoom, z))
	b := im.Bounds()
	im.zoomAt(z, gfx.Point{X: b.W / 2, Y: b.H / 2})
}

// zoomAt zooms to z keeping the picture's point under c (widget
// coordinates) under c.
func (im *Image) zoomAt(z float64, c gfx.Point) {
	z0 := im.Zoom()
	b := im.Bounds()
	mid := gfx.Point{X: b.W / 2, Y: b.H / 2}
	k := z / z0
	im.pan = gfx.Point{
		X: c.X - mid.X - (c.X-mid.X-im.pan.X)*k,
		Y: c.Y - mid.Y - (c.Y-mid.Y-im.pan.Y)*k,
	}
	im.zoom = z
	im.clampPan()
	im.Invalidate()
}

// fitRect is where the picture goes at zoom 1, in widget coordinates.
func (im *Image) fitRect() gfx.Rect { return fitIn(im.Fit, im.natural(), im.Bounds()) }

// fitIn is where a picture of natural size n goes in a
// rectangle the size of r, at the origin, for fit f.
func fitIn(f Fit, n Size, r gfx.Rect) gfx.Rect {
	switch f {
	case FitFill:
		return gfx.Rect{W: r.W, H: r.H}
	case FitNone:
		return gfx.Rect{X: (r.W - n.W) / 2, Y: (r.H - n.H) / 2, W: n.W, H: n.H}
	}
	k := min(r.W/n.W, r.H/n.H)
	if f == FitCover {
		k = max(r.W/n.W, r.H/n.H)
	}
	w, h := n.W*k, n.H*k
	return gfx.Rect{X: (r.W - w) / 2, Y: (r.H - h) / 2, W: w, H: h}
}

// clampPan keeps a zoomed picture covering the widget where it is
// larger than it, and centred where it is not.
func (im *Image) clampPan() {
	if im.src == nil {
		im.pan = gfx.Point{}
		return
	}
	f, b, z := im.fitRect(), im.Bounds(), im.Zoom()
	lim := func(p, size, view float64) float64 {
		m := max(0, (size*z-view)/2)
		return max(-m, min(m, p))
	}
	im.pan = gfx.Point{X: lim(im.pan.X, f.W, b.W), Y: lim(im.pan.Y, f.H, b.H)}
}

// Event zooms a Zoomable image with a pinch (Widget).
func (im *Image) Event(e Event) bool {
	g, ok := e.(*GestureEvent)
	if !ok || !im.Zoomable || im.src == nil {
		return false
	}
	switch g.Kind {
	case window.GesturePinchBegin:
		im.zoom0 = im.Zoom()
	case window.GesturePinchUpdate:
		if im.zoom0 == 0 {
			return false
		}
		im.pan.X += g.Delta.X
		im.pan.Y += g.Delta.Y
		s := g.Scale
		if !(s > 0) || math.IsInf(s, 0) {
			s = 1
		}
		im.zoomAt(max(1, min(MaxZoom, im.zoom0*s)), g.Pos)
	case window.GesturePinchEnd:
		im.zoom0 = 0
	default:
		return false
	}
	return true
}

// NewImage returns an Image showing img (converted once to a surface);
// nil shows nothing.
func NewImage(img image.Image) *Image {
	im := &Image{}
	im.SetImage(img)
	return im
}

// SetImage replaces the picture; nil shows nothing. A *gfx.Surface is
// used as it is, without a copy; other images are converted. It ends
// an animation SetAnimation started.
func (im *Image) SetImage(img image.Image) {
	im.stopAnim()
	switch v := img.(type) {
	case nil:
		im.src = nil
	case *gfx.Surface:
		im.src = v
	default:
		im.src = gfx.FromImage(v)
	}
	im.zoom, im.pan = 0, gfx.Point{}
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
	r := im.Bounds()
	dst := im.fitRect()
	if z := im.Zoom(); z != 1 || im.pan != (gfx.Point{}) {
		im.clampPan() // the widget may have been resized
		cx, cy := r.W/2+im.pan.X, r.H/2+im.pan.Y
		dst = gfx.Rect{X: cx + (dst.X-r.W/2)*z, Y: cy + (dst.Y-r.H/2)*z, W: dst.W * z, H: dst.H * z}
	}
	p.Save()
	p.Clip(r)
	p.Canvas.DrawImage(im.src, dst)
	p.Restore()
	im.paintedAnim()
}
