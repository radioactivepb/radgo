package paint

import (
	"image"
	"math"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// brush is what a shape is painted with, as the shader Paint takes it on
// one target.
type brush struct {
	shader device.Shader // Paint or Video
	flags  uint32
	word   uint32 // Instance.Paint, unless it is a Blit
	image  device.Texture
	at     image.Point    // Blit: where the target's pixel (0,0) is in image
	spare  device.Texture // image, if it is to be given back

	below   device.Texture // for the shaders Composite and Video
	belowAt image.Point    // as at
}

// The layouts of the paints' words. All begin with the device pixel that is
// the target's first, as device.At packs it, and the kind: bits that are
// listed below and in the lowest two the gfx.Spread. Transforms are from
// device pixels.
//
// Linear: the number of the first word of the table of colours; the
// transform (see fixed) to t, or for gfx.Pad to the entry of the table.
//
// Radial: the table; the transform (see floats) to the vector from C0;
// C1-C0, R0, R1-R0 and |C1-C0|² - (R1-R0)².
//
// Conic: the table; the transform to the vector from the centre; the angle
// in turns.
//
// Sample: the size of the image and its place in the texture; the
// transforms to its x and y, less half a pixel for smooth sampling.
//
// Blurred: the size of the blocks of a shadow's blurred shape; the device
// pixel where they are counted from; the first and last of those that the
// image holds (see paintShadow); the colour.
//
// Grid is different: the target's pixel that the first column and row are
// for; how many columns there are; the image's place in the texture; and
// two words for each column and then for each row: the numbers of two
// texels, or noTexel, and the weight of the second one, up to 256.
const (
	dithered = 4
	oneRoot  = 8

	tileX      = 1
	tileY      = 2
	nearest    = 4
	clampEdges = 8

	noTexel = 0xffff
)

// brushFor returns the brush that paints box, device pixels of the
// target t, with paint under the current transform. It reports false when
// nothing is painted.
func (c *Canvas) brushFor(paint gfx.Paint, t *target, box image.Rectangle) (brush, bool) {
	var none brush
	paint = value(paint)
	if paint == nil {
		return none, false
	}
	if p, ok := paint.(gfx.Color); ok {
		return brush{flags: device.Solid, word: premultiplied(p)}, true
	}
	inv, ok := c.st.xf.Invert()
	if !ok {
		return none, false
	}
	origin := device.At(t.box.Min.X, t.box.Min.Y)
	reach := c.reach(t)
	// The Surface's tests for gradients that paint nothing come first.
	switch g := paint.(type) {
	case gfx.LinearGradient:
		d := g.End.Sub(g.Start)
		l2 := d.Dot(d)
		if !(l2 > 0) || math.IsInf(l2, 0) || len(g.Stops) == 0 {
			return none, false
		}
		g.Spread = gfx.Spread(spread(g.Spread))
		k := d.Mul(1 / l2)
		ax, ay := inv.A*k.X+inv.B*k.Y, inv.C*k.X+inv.D*k.Y
		off := (inv.E-g.Start.X)*k.X + (inv.F-g.Start.Y)*k.Y
		if g.Spread == gfx.Pad {
			ax, ay, off = ax*1023, ay*1023, off*1023+0.5
		}
		m, ok := fixed(ax, ay, off, reach)
		if !ok {
			break
		}
		table, kind := c.gradient(g.Stops, g.Unpremultiplied, g.Dither)
		w := device.Add(&c.f.Paints, origin, kind|spread(g.Spread), table, m[0], m[1], m[2], m[3], m[4], m[5])
		return brush{flags: device.Linear, word: uint32(w)}, true
	case gfx.RadialGradient:
		if g.R0 < 0 || g.R1 < 0 || g.C0 == g.C1 && g.R0 == g.R1 || !finite(g.C0) || !finite(g.C1) || len(g.Stops) == 0 {
			return none, false
		}
		if !finite(gfx.Pt(g.R0, g.R1)) {
			return none, false
		}
		cd, dr := g.C1.Sub(g.C0), g.R1-g.R0
		a := cd.Dot(cd) - dr*dr
		if !small(inv, g.C0, reach, cd.X, cd.Y, g.R0, g.R1) {
			break
		}
		table, kind := c.gradient(g.Stops, g.Unpremultiplied, g.Dither)
		if math.Abs(a) < 1e-12 {
			kind |= oneRoot
		}
		m := floats(inv, g.C0)
		w := device.Add(&c.f.Paints, origin, kind|spread(g.Spread), table, m[0], m[1], m[2], m[3], m[4], m[5],
			bits(cd.X), bits(cd.Y), bits(g.R0), bits(dr), bits(a))
		return brush{flags: device.Radial, word: uint32(w)}, true
	case gfx.ConicGradient:
		if len(g.Stops) == 0 || !finite(g.Center) || math.IsNaN(g.Angle) || math.IsInf(g.Angle, 0) {
			return none, false
		}
		if !small(inv, g.Center, reach) {
			break
		}
		table, kind := c.gradient(g.Stops, g.Unpremultiplied, g.Dither)
		m := floats(inv, g.Center)
		turns := g.Angle / (2 * math.Pi)
		w := device.Add(&c.f.Paints, origin, kind, table, m[0], m[1], m[2], m[3], m[4], m[5], bits(turns-math.Floor(turns)))
		return brush{flags: device.Conic, word: uint32(w)}, true
	case gfx.Pattern:
		if g.Image == nil || g.Image.W == 0 || g.Image.H == 0 {
			return none, false
		}
		m := g.Transform
		if m == (gfx.Affine{}) {
			m = gfx.Identity
		}
		if m, ok = m.Then(c.st.xf).Invert(); !ok {
			return none, false
		}
		kind := uint32(0)
		if g.RepeatX {
			kind |= tileX
		}
		if g.RepeatY {
			kind |= tileY
		}
		if g.Nearest {
			kind |= nearest
		}
		if b, ok := c.imageBrush(g.Image, m, kind, t, box); ok {
			return b, true
		}
	}
	// The numbers are too large for the shader, or the picture for the
	// card: a gradient of a millionth of a pixel, say.
	return c.byCPU(t, box, func(s *gfx.Surface, at image.Point) {
		s.SetTransform(c.st.xf.Then(gfx.Translate(-float64(at.X), -float64(at.Y))))
		full := make([]uint8, s.W*s.H)
		for i := range full {
			full[i] = 255
		}
		s.DrawMask(&gfx.Mask{Pix: full, Stride: s.W, W: s.W, H: s.H}, 0, 0, paint)
	})
}

// reach returns the pixels for which a paint's numbers must be right. It is
// more than those of t, so that a layer that is only a part of the canvas
// is painted in the same way as a whole one.
func (c *Canvas) reach(t *target) image.Rectangle { return c.base.box.Union(t.box) }

// imageBrush samples img through m, from device to image pixels.
func (c *Canvas) imageBrush(img *gfx.Surface, m gfx.Affine, kind uint32, t *target, box image.Rectangle) (brush, bool) {
	if most := c.p.dev.Info().MaxTexture; img.W > most || img.H > most {
		return brush{}, false
	}
	size := image.Pt(img.W, img.H)
	return c.textureBrush(func() (device.Texture, image.Point, error) {
		return c.picture(img, sampledPart(m, kind, box, size))
	}, size, m, kind, t, box)
}

// textureBrush is imageBrush for a picture of the size that get returns, with
// where its first pixel is in the texture.
func (c *Canvas) textureBrush(get func() (device.Texture, image.Point, error), size image.Point, m gfx.Affine, kind uint32, t *target, box image.Rectangle) (brush, bool) {
	if m.B == 0 && m.C == 0 {
		x, origin, err := get()
		if err != nil {
			c.fail(err)
			return brush{}, true
		}
		by := image.Pt(whole(m.E), whole(m.F))
		if m == gfx.Translate(float64(by.X), float64(by.Y)) && box.Add(by).In(image.Rectangle{Max: size}) {
			return brush{flags: device.Blit, image: x, at: t.box.Min.Add(by).Add(origin)}, true
		}
		c.words = append(c.words[:0], device.At(box.Min.X-t.box.Min.X, box.Min.Y-t.box.Min.Y), uint32(box.Dx()), device.At(origin.X, origin.Y))
		c.words = texels(c.words, m.A, m.E, box.Min.X, box.Max.X, size.X, kind&tileX != 0, kind)
		c.words = texels(c.words, m.D, m.F, box.Min.Y, box.Max.Y, size.Y, kind&tileY != 0, kind)
		w := device.Add(&c.f.Paints, c.words...)
		return brush{flags: device.Grid, word: uint32(w), image: x}, true
	}
	reach := c.reach(t)
	half := 0.5
	if kind&nearest != 0 {
		half = 0
	}
	u, ok1 := fixed(m.A, m.C, m.E-half, reach)
	v, ok2 := fixed(m.B, m.D, m.F-half, reach)
	if !ok1 || !ok2 {
		return brush{}, false
	}
	x, origin, err := get()
	if err != nil {
		c.fail(err)
		return brush{}, true
	}
	w := device.Add(&c.f.Paints, device.At(t.box.Min.X, t.box.Min.Y), kind, device.At(size.X, size.Y), device.At(origin.X, origin.Y),
		u[0], u[1], u[2], u[3], u[4], u[5], v[0], v[1], v[2], v[3], v[4], v[5])
	return brush{flags: device.Sample, word: uint32(w), image: x}, true
}

// picture is Painter.picture for a picture that the frame needs.
func (c *Canvas) picture(img *gfx.Surface, part image.Rectangle) (device.Texture, image.Point, error) {
	x, at, err := c.p.picture(c, img, part)
	if err != nil && c.sendOff() {
		x, at, err = c.p.picture(c, img, part)
	}
	return x, at, err
}

// texels adds what Grid needs for the pixels from from to to of one axis,
// which sample an image of size pixels at a*x + b. This is a gfx.Surface's
// arithmetic. When the middles of pixels are on the edges of texels, only
// the last bit of a float64 says which texel it is.
func texels(words []uint32, a, b float64, from, to, size int, tile bool, kind uint32) []uint32 {
	index := func(i int) uint32 {
		switch {
		case kind&clampEdges != 0:
			i = min(max(i, 0), size-1)
		case tile:
			if i %= size; i < 0 {
				i += size
			}
		case i < 0 || i >= size:
			return noTexel
		}
		return uint32(i)
	}
	const most = 1 << 30
	for x := from; x < to; x++ {
		u := float64(a*(float64(x)+0.5)) + b // rounded twice on every machine
		if kind&clampEdges != 0 {
			u = min(max(u, -most), most)
		}
		if !(u >= -most && u <= most) {
			words = append(words, noTexel|noTexel<<16, 0)
			continue
		}
		if kind&nearest != 0 {
			i := index(int(math.Floor(u)))
			words = append(words, i|i<<16, 0)
			continue
		}
		u -= 0.5
		f := math.Floor(u)
		i := int(f)
		words = append(words, index(i)|index(i+1)<<16, uint32((u-f)*256+0.5))
	}
	return words
}

// byCPU paints box on the CPU and returns a brush with the result. draw
// gets a surface whose first pixel is the device's pixel at.
func (c *Canvas) byCPU(t *target, box image.Rectangle, draw func(s *gfx.Surface, at image.Point)) (brush, bool) {
	at := image.Pt(box.Min.X&^3, box.Min.Y&^3) // for the dither
	s := gfx.NewSurface(box.Max.X-at.X, box.Max.Y-at.Y)
	draw(s, at)
	return c.upload(t, s, at)
}

// upload returns a brush with the pixels of s, whose first one is the
// device's pixel at.
func (c *Canvas) upload(t *target, s *gfx.Surface, at image.Point) (brush, bool) {
	x, err := c.borrow(s.W, s.H)
	if err != nil {
		c.fail(err)
		return brush{}, false
	}
	c.pass = nil
	uploadPicture(c.f, x, image.Point{}, s, false)
	return brush{flags: device.Blit, image: x, at: t.box.Min.Sub(at), spare: x}, true
}

// gradient returns the number of the first word of a gradient's table,
// and the kind.
func (c *Canvas) gradient(stops []gfx.Stop, unpremultiplied, dither bool) (uint32, uint32) {
	key, words := c.p.table(stops, unpremultiplied, dither)
	at, ok := c.tables[key]
	if !ok {
		at = uint32(device.Add(&c.f.Paints, words...))
		c.tables[key] = at
	}
	kind := uint32(0)
	if dither {
		kind = dithered
	}
	return at, kind
}

func spread(s gfx.Spread) uint32 {
	if s > gfx.Reflect {
		s = gfx.Pad
	}
	return uint32(s)
}

// value returns what a pointer to a paint points to, or nil.
func value(p gfx.Paint) gfx.Paint {
	switch p := p.(type) {
	case *gfx.Color:
		return deref(p)
	case *gfx.LinearGradient:
		return deref(p)
	case *gfx.RadialGradient:
		return deref(p)
	case *gfx.ConicGradient:
		return deref(p)
	case *gfx.Pattern:
		return deref(p)
	case nil, gfx.Color, gfx.LinearGradient, gfx.RadialGradient, gfx.ConicGradient, gfx.Pattern:
		return p
	}
	panic("gpu: unsupported paint")
}

func deref[T gfx.Paint](p *T) gfx.Paint {
	if p == nil {
		return nil
	}
	return *p
}

func premultiplied(c gfx.Color) uint32 {
	return uint32(mul255(c.B, c.A)) | uint32(mul255(c.G, c.A))<<8 | uint32(mul255(c.R, c.A))<<16 | uint32(c.A)<<24
}

func finite(p gfx.Point) bool {
	return !math.IsNaN(p.X) && !math.IsInf(p.X, 0) && !math.IsNaN(p.Y) && !math.IsInf(p.Y, 0)
}

// small reports whether the shader's float32 can reckon with the vectors
// from the point from to the places of box under m, and with the sizes.
func small(m gfx.Affine, from gfx.Point, box image.Rectangle, sizes ...float64) bool {
	const least, most = 1e-9, 1 << 15
	x, y := math.Abs(float64(max(box.Max.X, -box.Min.X))), math.Abs(float64(max(box.Max.Y, -box.Min.Y)))
	far := (math.Abs(m.A)+math.Abs(m.B))*x + (math.Abs(m.C)+math.Abs(m.D))*y + math.Abs(m.E-from.X) + math.Abs(m.F-from.Y)
	if !(far < most && math.Abs(m.Det()) > least*least) {
		return false
	}
	for _, v := range sizes {
		if !(math.Abs(v) < most) {
			return false
		}
	}
	return true
}

func bits(v float64) uint32 { return math.Float32bits(float32(v)) }

// floats returns the words for a transform to vectors from the point from,
// as float32.
func floats(m gfx.Affine, from gfx.Point) [6]uint32 {
	return [6]uint32{bits(m.A), bits(m.B), bits(m.C), bits(m.D), bits(m.E - from.X), bits(m.F - from.Y)}
}

// fixed returns the words for a*x + b*y + c in the middle of pixels in box:
// a/2, b/2 and c with 32 bits after the point, high words first. It
// reports false if a result can be too large.
func fixed(a, b, c float64, box image.Rectangle) ([6]uint32, bool) {
	const most = 1 << 30
	x, y := max(box.Max.X, -box.Min.X), max(box.Max.Y, -box.Min.Y)
	if !(math.Abs(a)*float64(x)+math.Abs(b)*float64(y)+math.Abs(c) < most) {
		return [6]uint32{}, false
	}
	var w [6]uint32
	for i, v := range [3]float64{a / 2, b / 2, c} {
		n := uint64(int64(math.Round(v * (1 << 32))))
		if i == 2 {
			// Halves that aren't exact, times 32768, must not take a
			// point on the edge between two texels to the wrong side.
			n += 1 << 15
		}
		w[2*i], w[2*i+1] = uint32(n>>32), uint32(n)
	}
	return w, true
}
