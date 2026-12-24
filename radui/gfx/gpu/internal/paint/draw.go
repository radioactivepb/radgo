package paint

import (
	"image"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// draw adds the instances that paint s, whose box isn't empty, on t.
func (c *Canvas) draw(t *target, s *shape, b brush, sh device.Shader, blend device.Blend) {
	if c.open(t); c.err != nil {
		return
	}
	n := c.f.Instances.Len() / device.InstanceSize
	off := t.box.Min
	switch s.form {
	case rectForm:
		c.instance(b, s.box.Sub(off), 0, 0)
	case atlasForm:
		c.instance(b, s.box.Sub(off), device.AtlasCoverage, int(s.first))
	case tableForm, lcdForm:
		w := s.box.Dx()
		if s.form == lcdForm {
			w *= 3
		}
		at, dst := c.f.Paints.Append(w * s.box.Dy())
		for y := range s.box.Dy() {
			copy(dst[y*w:][:w], s.pix[y*s.stride:])
		}
		c.instance(b, s.box.Sub(off), device.BytesCoverage, at)
	default:
		c.build.build(s)
		for _, r := range c.build.solid {
			c.instance(b, r.image(off), 0, 0)
		}
		for _, e := range c.build.edges {
			at, dst := c.f.Paints.Append(int((e.x1 - e.x0) * (e.y1 - e.y0)))
			c.build.table(s, e, dst)
			c.instance(b, e.image(off), device.BytesCoverage, at)
		}
	}
	count := c.f.Instances.Len()/device.InstanceSize - n
	if count == 0 {
		return
	}
	var textures [device.Slots]device.Texture
	textures[device.Atlas], textures[device.Image], textures[device.Below] = s.atlas, b.image, b.below
	if k := len(c.pass.Draws); k > 0 {
		// One draw can hold both if they need no two textures in one slot.
		d := &c.pass.Draws[k-1]
		if d.Shader == sh && d.Blend == blend && d.First+d.Count == n && join(&d.Textures, textures) {
			d.Count += count
			return
		}
	}
	c.pass.Draws = append(c.pass.Draws, device.Draw{
		Shader: sh, Blend: blend, Textures: textures,
		Clip: image.Rectangle{Max: t.box.Size()}, First: n, Count: count,
	})
}

func join(a *[device.Slots]device.Texture, b [device.Slots]device.Texture) bool {
	for i, t := range b {
		if t != nil && a[i] != nil && a[i] != t {
			return false
		}
	}
	for i, t := range b {
		if t != nil {
			a[i] = t
		}
	}
	return true
}

func (r rect) image(off image.Point) image.Rectangle {
	return image.Rect(int(r.x0)-off.X, int(r.y0)-off.Y, int(r.x1)-off.X, int(r.y1)-off.Y)
}

// instance adds one for r, in pixels of the target.
func (c *Canvas) instance(b brush, r image.Rectangle, coverage uint32, at int) {
	q := device.Instance{
		X0: int16(r.Min.X), Y0: int16(r.Min.Y), X1: int16(r.Max.X), Y1: int16(r.Max.Y),
		Coverage: uint32(at), Flags: b.flags | coverage, Paint: b.word,
	}
	if b.flags&(7<<2) == device.Blit {
		q.Paint = device.At(r.Min.X+b.at.X, r.Min.Y+b.at.Y)
	}
	if b.below != nil {
		q.More = device.At(r.Min.X+b.belowAt.X, r.Min.Y+b.belowAt.Y)
	}
	device.Add(&c.f.Instances, q)
}
