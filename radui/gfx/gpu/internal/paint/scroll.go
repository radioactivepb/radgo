package paint

import (
	"image"
)

// CopyArea copies the pixels r of the canvas so that r.Min comes to at, as
// gfx.Surface.CopyFrom does: it ignores the transform, the clip and the
// blending. In a layer it does nothing.
func (c *Canvas) CopyArea(r image.Rectangle, at image.Point) {
	by := at.Sub(r.Min)
	all := image.Rectangle{Max: c.size}
	r = r.Intersect(all).Intersect(all.Sub(by))
	if r.Empty() || by == (image.Point{}) || len(c.layers) > 0 || !c.ready() {
		return
	}
	if !c.base.filled {
		return // it is all transparent
	}
	from, to := c.base.texture, r.Min.Add(by)
	c.pass = nil
	if r.Overlaps(r.Add(by)) {
		t, err := c.borrowAs(from.Format(), r.Dx(), r.Dy())
		if err != nil {
			c.fail(err)
			return
		}
		c.f.Copy(t, image.Point{}, from, r)
		from, r = t, image.Rectangle{Max: r.Size()}
		defer c.p.giveBack(c, t)
	}
	c.f.Copy(c.base.texture, to, from, r)
	c.opaque.copy(to, &c.opaque, image.Rectangle{Min: to, Max: to.Add(r.Size())}.Sub(by), c.size)
	c.base.drawn = c.base.drawn.Union(image.Rectangle{Min: to, Max: to.Add(r.Size())})
}
