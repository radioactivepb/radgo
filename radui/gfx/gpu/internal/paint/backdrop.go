package paint

import (
	"image"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// SaveBackdrop keeps a copy of the canvas's pixels for DrawBackdrop, in
// this frame and in the next ones for as long as each of them draws it. It
// reports whether there is memory for that.
func (c *Canvas) SaveBackdrop() bool {
	if len(c.layers) > 0 || !c.ready() {
		return false
	}
	if c.open(&c.base); c.err != nil {
		return false
	}
	c.pass = nil
	if c.backdrop == nil {
		c.p.mu.Lock()
		t, err := c.p.newTexture(device.BGRA8, c.size.X, c.size.Y, false)
		c.p.mu.Unlock()
		if err != nil {
			return false
		}
		c.backdrop = t
	}
	c.f.Copy(c.backdrop, image.Point{}, c.base.texture, image.Rectangle{Max: c.size})
	c.backdropUsed = true
	c.backdropOpaque.rows = append(c.backdropOpaque.rows[:0], c.opaque.rows...)
	return true
}

// DrawBackdrop copies r from what SaveBackdrop kept to the same place on the
// canvas, whatever the transform and the clip. It reports whether there is
// something kept.
func (c *Canvas) DrawBackdrop(r image.Rectangle) bool {
	if c.backdrop == nil || len(c.layers) > 0 || !c.ready() {
		return false
	}
	c.backdropUsed = true
	r = r.Intersect(image.Rectangle{Max: c.size})
	if r.Empty() {
		return true
	}
	if c.open(&c.base); c.err != nil {
		return false
	}
	c.pass = nil
	c.f.Copy(c.base.texture, r.Min, c.backdrop, r)
	c.opaque.copy(r.Min, &c.backdropOpaque, r, c.size)
	c.base.drawn = c.base.drawn.Union(r)
	return true
}

// dropBackdrop frees what is kept unless the frame that has ended used it.
// After an error it may never have been drawn.
func (c *Canvas) dropBackdrop() {
	if c.backdrop != nil && (!c.backdropUsed || c.err != nil) {
		c.backdrop.Free()
		c.backdrop = nil
	}
	c.backdropUsed = false
}
