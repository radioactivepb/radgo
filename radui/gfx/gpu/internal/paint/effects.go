package paint

import (
	"image"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// Effects are still painted by a gfx.Surface, some after reading the
// pixels back, which is slow. Slice 7 of #37 replaces all of this file.

// filterReach returns how far f looks beyond the pixels that it paints. It
// reports false if f does nothing.
func filterReach(f gfx.Filter) (int, bool) {
	s := gfx.NewSurface(1, 1)
	s.SaveFilterLayer(1, gfx.SrcOver, f)
	return (s.Clip().Dx() - 1) / 2, true
}

func (c *Canvas) readBack(t *target) *gfx.Surface {
	s := gfx.NewSurface(t.box.Dx(), t.box.Dy())
	c.open(t)
	c.flush()
	if c.err == nil {
		c.fail(c.p.dev.Read(t.texture, image.Rectangle{Max: t.box.Size()}, s.Pix, s.Stride))
	}
	return s
}

// filterLayer runs l's filter over it.
func (c *Canvas) filterLayer(l *layer) {
	in := c.readBack(&l.target)
	if c.err != nil {
		return
	}
	s := gfx.NewSurface(l.out.Dx(), l.out.Dy())
	s.SaveFilterLayer(1, gfx.Src, l.filter)
	at := l.box.Min.Sub(l.out.Min)
	s.DrawImage(in, gfx.RectFrom(image.Rectangle{Min: at, Max: at.Add(l.box.Size())}))
	s.Restore()
	c.release(&l.target)
	b, ok := c.upload(&l.target, s, l.out.Min)
	if ok {
		l.target = target{b.image, l.out, true}
	}
}

func (c *Canvas) DrawShadow(p *gfx.Path, offset gfx.Point, blur float64, col gfx.Color) {
	if p == nil || p.Empty() || !finite(offset) || !c.ready() {
		return
	}
	pad := 0
	if blur > 0 {
		pad = -gfx.BlurMask(&gfx.Mask{Pix: []uint8{0}, Stride: 1, W: 1, H: 1}, blur/2).X
	}
	by := image.Pt(whole(offset.X), whole(offset.Y))
	s := &c.shape
	s.reset()
	if col.A > 0 {
		c.ras.Runs(p, c.st.xf, gfx.DefaultTolerance, c.base.box.Sub(by).Inset(-pad), c.st.clip.Sub(by).Inset(-pad), s.add)
	}
	if s.box.Empty() {
		c.fill(s, nil)
		return
	}
	m := &gfx.Mask{W: s.box.Dx(), H: s.box.Dy(), Stride: s.box.Dx(), X: s.box.Min.X, Y: s.box.Min.Y}
	m.Pix = make([]uint8, m.W*m.H)
	for _, r := range s.runs {
		d := m.Pix[(int(r.y)-m.Y)*m.Stride+int(r.x0)-m.X:][:r.x1-r.x0]
		for i := range d {
			if d[i] = 255; r.at >= 0 {
				d[i] = s.cov[int(r.at)+i]
			}
		}
	}
	if blur > 0 {
		m = gfx.BlurMask(m, blur/2)
	}
	c.DrawMask(m, by.X, by.Y, col)
}

func (c *Canvas) BackdropFilter(p *gfx.Path, f gfx.Filter) {
	if p == nil || p.Empty() || len(f) == 0 || c.st.clip.Empty() || !c.ready() {
		return
	}
	t := c.target()
	in := c.readBack(t)
	if c.err != nil {
		return
	}
	s := gfx.NewSurface(c.size.X, c.size.Y)
	if t != &c.base {
		s = gfx.NewSurface(t.box.Dx(), t.box.Dy())
	}
	s.DrawImage(in, gfx.Rect{W: float64(in.W), H: float64(in.H)})
	s.SetTransform(c.st.xf.Then(gfx.Translate(-float64(t.box.Min.X), -float64(t.box.Min.Y))))
	s.BackdropFilter(p, f)
	b, ok := c.upload(t, s, t.box.Min)
	if !ok {
		return
	}
	l := target{b.image, t.box, true}
	c.composite(&l, c.st.clip, 0, gfx.Src, c.st.path)
	c.done(b)
}
