package paint

import (
	"image"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// LCD masks are drawn with a coverage for each colour channel. The card
// blends by the three, which the shader gives it beside the colour.
var lcdBlend = device.Blend{Src: device.One, Dst: device.OneMinusSrc1Color}

// LCDText reports whether the canvas wants LCD masks: it is Opaque and the
// card can blend by three coverages. In layers and other blend modes
// DrawMask then draws them in grey, the mean of the three, as a Surface does
// where it isn't opaque. Otherwise all of them would be drawn so, and masks
// that are grey to begin with are sharper than that.
func (c *Canvas) LCDText() bool { return c.Opaque && c.p.dev.Info().DualSource }

// colourText reports whether DrawMask draws an LCD mask with a color in
// colour right now: only straight onto the canvas, source-over.
func (c *Canvas) colourText() bool {
	return c.LCDText() && len(c.layers) == 0 && c.st.mode == gfx.SrcOver
}

// drawLCD draws the part b of an LCD mask whose first pixel is at o, as a
// Surface does where it is opaque.
func (c *Canvas) drawLCD(m *gfx.Mask, o image.Point, b image.Rectangle, col gfx.Color) {
	s := &c.shape
	br := brush{flags: device.Solid | device.ThreeCoverages, word: premultiplied(col)}
	from := b.Min.Sub(o)
	if path := c.st.path; path != nil {
		if b = b.Intersect(path.box); b.Empty() {
			return
		}
		from = b.Min.Sub(o)
		s.cutLCD(m, from, b, path, 255-c.st.fade)
	} else {
		br.flags |= uint32(c.st.fade) << 8
		s.form, s.stride = lcdForm, m.Stride
		s.pix, s.mask, s.from = m.Pix[from.Y*m.Stride+3*from.X:], m, from
	}
	s.box = b
	c.draw(&c.base, s, br, device.PaintLCD, lcdBlend)
	s.pix, s.mask = nil, nil // they are the caller's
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
