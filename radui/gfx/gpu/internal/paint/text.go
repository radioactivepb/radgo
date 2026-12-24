package paint

import (
	"image"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// LCD masks are drawn with a coverage for each colour channel. The card
// blends by the three, which the shader gives it beside the colour.
var lcdBlend = device.Blend{Src: device.One, Dst: device.OneMinusSrc1Color}

// LCDText reports whether DrawMask would draw an LCD mask with a color in
// colour right now, and not in grey: the card can, the canvas is Opaque,
// and the drawing is straight onto it, source-over.
func (c *Canvas) LCDText() bool {
	return c.Opaque && len(c.layers) == 0 && c.st.mode == gfx.SrcOver && c.p.dev.Info().DualSource
}

// fromAtlas makes s, the part of m from from on, one that is read from the
// atlas, if m is there.
func (c *Canvas) fromAtlas(s *shape, m *gfx.Mask, from image.Point) bool {
	t, at, ok := c.p.mask(c, m, false)
	if ok {
		at = at.Add(from)
		s.form, s.atlas, s.first = atlasForm, t, device.At(at.X, at.Y)
	}
	return ok
}

// drawLCD draws the part b of an LCD mask whose first pixel is at o, as a
// Surface does where it is opaque.
func (c *Canvas) drawLCD(m *gfx.Mask, o image.Point, b image.Rectangle, col gfx.Color) {
	s := &c.shape
	br := brush{flags: device.Solid, word: premultiplied(col)}
	from := b.Min.Sub(o)
	if path := c.st.path; path != nil {
		if b = b.Intersect(path.box); b.Empty() {
			return
		}
		from = b.Min.Sub(o)
		s.cutLCD(m, from, b, path, 255-c.st.fade)
	} else {
		br.flags |= uint32(c.st.fade) << 8
		t, at, ok := c.p.mask(c, m, true)
		if ok {
			at = at.Add(image.Pt(3*from.X, from.Y))
			s.form, s.atlas, s.first = atlasForm, t, device.At(at.X, at.Y)
		} else {
			s.form, s.stride = lcdForm, m.Stride
			s.pix = m.Pix[from.Y*m.Stride+3*from.X:]
		}
	}
	s.box = b
	c.draw(&c.base, s, br, device.PaintLCD, lcdBlend)
	s.pix = nil // it is the caller's
}

// cutLCD makes s the part b of m, which begins at from in it, with each
// coverage multiplied by the clip's and by the opacity. The opacity goes
// first and into the clip's, as on a Surface.
func (s *shape) cutLCD(m *gfx.Mask, from image.Point, b image.Rectangle, c *clip, opacity uint8) {
	w := 3 * b.Dx()
	if n := w * b.Dy(); cap(s.cov) < n {
		s.cov = make([]uint8, n)
	} else {
		s.cov = s.cov[:n]
		clear(s.cov)
	}
	s.form, s.box, s.pix, s.stride = lcdForm, b, s.cov, w
	for y := b.Min.Y; y < b.Max.Y; y++ {
		dst := s.cov[(y-b.Min.Y)*w:][:w]
		src := m.Pix[(y-b.Min.Y+from.Y)*m.Stride+3*from.X:][:w]
		for _, q := range c.row(y) {
			x0, x1 := max(int(q.x0), b.Min.X), min(int(q.x1), b.Max.X)
			for x := x0; x < x1; x++ {
				k := opacity
				if q.at >= 0 {
					k = mul255(k, c.cov[int(q.at)+x-int(q.x0)])
				}
				for i := 3 * (x - b.Min.X); i < 3*(x-b.Min.X)+3; i++ {
					dst[i] = mul255(src[i], k)
				}
			}
		}
	}
}
