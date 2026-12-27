package paint

import (
	"image"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// cutPart is a part of the canvas that Cut has changed.
type cutPart struct {
	r  image.Rectangle
	at image.Point // where its pixels are kept
}

// Cut cuts round corners out of the canvas for the rest of the frame: for the
// function that End calls. After that End puts the pixels back, as the next
// frame goes on with them. Without memory to keep them the corners stay.
func (c *Canvas) Cut(corners []render.Corner) {
	if len(corners) == 0 || c.f == nil {
		return
	}
	c.resetState()
	all := image.Rectangle{Max: c.size}
	var size image.Point
	parts := c.cut[:0]
	for _, k := range corners {
		r := image.Rectangle{Min: k.At, Max: k.At.Add(image.Pt(k.Cut.W, k.Cut.H))}.Intersect(all)
		if !r.Empty() {
			parts = append(parts, cutPart{r, image.Pt(0, size.Y)})
			size = image.Pt(max(size.X, r.Dx()), size.Y+r.Dy())
		}
	}
	if len(parts) == 0 || !c.ready() {
		return
	}
	if t := c.kept; t == nil || t.Size().X < size.X || t.Size().Y < size.Y {
		c.p.mu.Lock()
		t, err := c.p.newTexture(device.BGRA8, size.X, size.Y, false)
		c.p.mu.Unlock()
		if err != nil {
			return
		}
		if c.kept != nil {
			c.kept.Free()
		}
		c.kept = t
	}
	if c.open(&c.base); c.err != nil {
		return
	}
	c.pass = nil
	for _, p := range parts {
		c.f.Copy(c.kept, p.at, c.base.texture, p.r)
	}
	c.cut = parts
	c.cutOpaque.rows = append(c.cutOpaque.rows[:0], c.opaque.rows...)
	for _, k := range corners {
		c.SetBlendMode(gfx.DstOut)
		c.DrawMask(k.Cut, k.At.X, k.At.Y, gfx.RGB(255, 255, 255))
		c.SetBlendMode(gfx.Plus)
		c.DrawImage(k.Under, gfx.Rect{X: float64(k.At.X), Y: float64(k.At.Y), W: float64(k.Under.W), H: float64(k.Under.H)})
	}
	c.resetState()
	c.pass = nil
}

// uncut puts back what Cut has cut away.
func (c *Canvas) uncut() {
	if len(c.cut) == 0 {
		return
	}
	for _, p := range c.cut {
		c.f.Copy(c.base.texture, p.r.Min, c.kept, image.Rectangle{Min: p.at, Max: p.at.Add(p.r.Size())})
	}
	c.opaque.rows = append(c.opaque.rows[:0], c.cutOpaque.rows...)
}
