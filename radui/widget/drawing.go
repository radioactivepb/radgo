package widget

import (
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Drawing shows what its Draw function paints: a few shapes, a gauge, a
// picture made by the program, without a widget type of its own. A
// widget that takes input, or that changes size with what it shows, is
// still written as a type that embeds Base (see Widget).
//
// Draw runs when the Drawing is painted, so it should only draw. After
// a change to what it reads, call Invalidate to have it painted again.
//
// Screen readers pass over a Drawing with no Label. One that says
// something needs a Label or Tooltip saying it in words, and is then
// read as an image.
//
// Make one with NewDrawing; the zero Drawing is usable and draws
// nothing until Draw is set.
//
// Experimental: new in 1.5, may change in a minor release.
type Drawing struct {
	Base
	// Draw paints the widget. r is the whole of it in its own
	// coordinates: (0, 0) at the top left, in logical pixels. What is
	// drawn outside r is cut off. Nil draws nothing.
	Draw func(p *Painter, r gfx.Rect)
	// Width and Height are the natural size in logical pixels. The
	// layout may give more or less (Grow, stretching), and r says how
	// much it gave.
	Width, Height float64
}

// NewDrawing returns a Drawing of the given natural size painted by
// draw:
//
//	dot := widget.NewDrawing(24, 24, func(p *widget.Painter, r gfx.Rect) {
//		p.FillCircle(r.W/2, r.H/2, min(r.W, r.H)/2, p.Theme.Accent)
//	})
//
// Experimental: new in 1.5, may change in a minor release.
func NewDrawing(width, height float64, draw func(p *Painter, r gfx.Rect)) *Drawing {
	return &Drawing{Width: width, Height: height, Draw: draw}
}

// Measure returns Width and Height, within c (Widget).
func (d *Drawing) Measure(c Constraints) Size { return c.Clamp(Size{d.Width, d.Height}) }

// Paint calls Draw (Widget).
func (d *Drawing) Paint(p *Painter) {
	r := d.Bounds()
	if d.Draw == nil || r.Empty() {
		return
	}
	p.Save()
	p.Clip(r)
	d.Draw(p, r)
	p.Restore()
}

// Access describes the Drawing to assistive technology (Accessible).
func (d *Drawing) Access(c *AccessContext) {
	if d.Label != "" || d.Tooltip != "" {
		c.Node.Role = a11y.RoleImage
	}
}
