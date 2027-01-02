package paint

import (
	"encoding/binary"
	"image"
	"math"
	"runtime"
	"time"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/internal/yuv"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

var _ video.Canvas = (*Canvas)(nil)

// film is a frame of a video on the card.
type film struct {
	number       uint64         // vidframe.Of
	luma, chroma device.Texture // chroma has pairs, or is nil
	size         int            // in bytes
	used         uint64         // clock, as with a picture
	seen         time.Time
	by           *Canvas // whose frame brings it and isn't submitted yet
}

func (x *film) free() {
	x.luma.Free()
	if x.chroma != nil {
		x.chroma.Free()
	}
}

// The words of the shader Video, from the paint's number on. As with those of
// other paints, the first is the device pixel that is the target's first.
//
//	0      the target's first pixel
//	1      points across and down in a pixel (yuv.Place.Taps)
//	2      the number of the first word of the tables, or 0
//	3, 4   the size of the luma and its place in the texture
//	5, 6   the same of the chroma
//	7-30   the lines X, Y, CX and CY: A, B and C each, high word first
//	31-42  the rows of the conversion, for samples from 0 to 1
//	43     0 if all rows are shown; 1 if only the even ones are, 2 if only the
//	       odd ones, and the others are made up (radlib/video/interlace.go)
//	44     0 for what a screen without HDR shows; else 1 more than the
//	       device.Curve that light goes on a wide canvas with
//
// The tables are those of yuv.Tables in their order there.
const videoWords = 45

// DrawVideo implements video.Canvas.
func (c *Canvas) DrawVideo(f *video.Frame, dst gfx.Rect) {
	if dst.Empty() || !c.ready() {
		return
	}
	if !c.p.shares(f) && (f.Load() != nil || f.Check() != nil) {
		return // its samples are lost
	}
	inv, ok := c.st.xf.Invert()
	if !ok || !c.imageShape(dst, image.Pt(f.Width, f.Height)) {
		return
	}
	m := inv.Then(gfx.Translate(-dst.X, -dst.Y)).Then(gfx.Scale(float64(f.Width)/dst.W, float64(f.Height)/dst.H))
	c.compose(&c.shape, func(t *target, box image.Rectangle) (brush, bool) {
		if b, ok := c.videoBrush(f, m, t); ok {
			return b, true
		}
		return c.byCPU(t, box, func(s *gfx.Surface, at image.Point) {
			s.SetTransform(c.st.xf.Then(gfx.Translate(-float64(at.X), -float64(at.Y))))
			f.Draw(s, dst)
		})
	})
	runtime.KeepAlive(f) // its planes can be the system's
}

// videoBrush returns the brush that paints f, which m takes device pixels to.
// It reports false if the card can't do it.
func (c *Canvas) videoBrush(f *video.Frame, m gfx.Affine, t *target) (brush, bool) {
	// Sizes are halves of words, with a sign.
	if most := min(c.p.dev.Info().MaxTexture, math.MaxInt16); f.Width > most || f.Height > most {
		return brush{}, false
	}
	place, ok := yuv.NewPlace(m, vidframe.Chroma(f), c.reach(t))
	if !ok {
		return brush{}, false
	}
	var at, chromaAt image.Point
	x, at, shared := c.p.share(c, f)
	if chromaAt = at.Div(2); !shared {
		err := f.Load() // if the device has just refused its memory
		if err == nil {
			x, err = c.p.film(c, f)
		}
		if err != nil && c.sendOff() {
			x, err = c.p.film(c, f)
		}
		if err != nil {
			c.fail(err)
			return brush{}, true
		}
	}
	conv, curve := vidframe.Conversion(f), uint32(0)
	if _, hdr := vidframe.Bright(f, 1); hdr && t == &c.base {
		c.film = true
		if l := c.light; l != nil {
			if v, ok := vidframe.Bright(f, l.Headroom); ok && l.Headroom > 1 {
				conv, curve = v, 1+uint32(l.Curve)
			}
		}
	}
	tables := uint32(0)
	if conv.Tables != nil {
		tables = c.videoTables(conv.Tables)
	}
	b := brush{shader: device.Video, image: x.luma, below: x.chroma}
	chroma := planeSize(f, 1)
	if b.below == nil { // the conversion doesn't look at it
		b.below, chroma = x.luma, image.Pt(1, 1)
	}
	w := append(c.words[:0], device.At(t.box.Min.X, t.box.Min.Y), uint32(place.Taps), tables,
		device.At(f.Width, f.Height), device.At(at.X, at.Y), device.At(chroma.X, chroma.Y), device.At(chromaAt.X, chromaAt.Y))
	for _, l := range [4]yuv.Line{place.X, place.Y, place.CX, place.CY} {
		for _, v := range [3]int64{l.A, l.B, l.C} {
			w = append(w, uint32(uint64(v)>>32), uint32(v))
		}
	}
	unit := sampleUnit(f.Format, x.luma.Format())
	for _, r := range conv.M {
		w = append(w, bits(r[0]*unit), bits(r[1]*unit), bits(r[2]*unit), bits(r[3]))
	}
	w = append(w, uint32(vidframe.Rows(f)), curve)
	c.words = w
	b.word = uint32(device.Add(&c.f.Paints, w...))
	return b, true
}

// sampleUnit returns the sample that a shader reads as 1 from a texture of the
// format to.
func sampleUnit(from video.Format, to device.Format) float64 {
	switch {
	case to == device.R16:
		return math.MaxUint16
	case from.SampleBytes() == 1:
		return math.MaxUint8
	}
	return math.MaxUint8 * float64(int(1)<<narrowing(from))
}

// narrowing returns how many bits samples of 16 bits lose when the card has
// only 8 for them.
func narrowing(f video.Format) int {
	if f == video.P010 {
		return 8
	}
	return f.Bits() - 8
}

// videoTables returns the number of the first word of the tables.
func (c *Canvas) videoTables(t *yuv.Tables) uint32 {
	if at, ok := c.lights[t]; ok {
		return at
	}
	w := make([]uint32, 0, 3*yuv.TableSize+9)
	for _, table := range []*[yuv.TableSize]float32{&t.Light, &t.Gain, &t.Shown} {
		for _, v := range table {
			w = append(w, math.Float32bits(v))
		}
	}
	for _, r := range t.Gamut {
		w = append(w, math.Float32bits(r[0]), math.Float32bits(r[1]), math.Float32bits(r[2]))
	}
	if c.f.Paints.Len() == 0 {
		device.Add(&c.f.Paints, uint32(0)) // the number 0 means that there are none
	}
	at := uint32(device.Add(&c.f.Paints, w...))
	c.lights[t] = at
	return at
}

// film returns f on the card. It uploads the planes in c's frame if the card
// doesn't have them.
func (p *Painter) film(c *Canvas, f *video.Frame) (*film, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := vidframe.Of(f)
	x := p.films[n]
	switch {
	case x == nil:
		var err error
		if x, err = p.newFilm(f); err != nil {
			return nil, err
		}
		x.number, x.by = n, c
		p.films[n] = x
		c.filmed = append(c.filmed, x)
		x.upload(c.f, f)
	case x.by != nil && x.by != c && !c.films[x]:
		// The other frame may be submitted after this one, or never.
		c.films[x] = true
		x.upload(c.f, f)
	}
	x.used, x.seen = p.clock, p.now
	return x, nil
}

// planeSize returns the samples in the plane of luma, 0, or the pairs in that
// of chroma, 1. It is zero if there is no chroma.
func planeSize(f *video.Frame, i int) image.Point {
	n, rows := f.Format.PlaneSize(i, f.Width, f.Height)
	n /= f.Format.SampleBytes()
	if i == 1 && f.Format.Planes() == 2 {
		n /= 2
	}
	return image.Pt(n, rows)
}

// newFilm returns textures for f: those of an earlier frame, if it can.
func (p *Painter) newFilm(f *video.Frame) (*film, error) {
	one, two := device.R8, device.RG8
	if info := p.dev.Info(); f.Format.SampleBytes() == 2 && info.Has(device.R16) && info.Has(device.RG16) {
		one, two = device.R16, device.RG16
	}
	luma, chroma := planeSize(f, 0), planeSize(f, 1)
	fits := func(x *film) bool {
		if x.luma.Size() != luma || x.luma.Format() != one || (x.chroma != nil) != (chroma.X != 0) {
			return false
		}
		return x.chroma == nil || x.chroma.Size() == chroma
	}
	// The card may still be at work with the last one, and would then have to
	// wait for it: so there are two at least.
	var old *film
	count, unused := 0, p.unused()
	for _, x := range p.films {
		if !fits(x) {
			continue
		}
		count++
		if x.by == nil && x.used < unused && (old == nil || x.used < old.used) {
			old = x
		}
	}
	if old != nil && count > 1 {
		delete(p.films, old.number)
		return &film{luma: old.luma, chroma: old.chroma, size: old.size}, nil
	}
	x := &film{size: luma.X * luma.Y * one.Size()}
	var err error
	if x.luma, err = p.newTexture(one, luma.X, luma.Y, false); err != nil {
		return nil, err
	}
	if chroma.X != 0 {
		if x.chroma, err = p.newTexture(two, chroma.X, chroma.Y, false); err != nil {
			x.luma.Free()
			return nil, err
		}
		x.size += chroma.X * chroma.Y * two.Size()
	}
	return x, nil
}

func (x *film) upload(to *device.Frame, f *video.Frame) {
	whole := func(t device.Texture) []byte {
		return to.Upload(t, image.Rectangle{Max: t.Size()}, true)
	}
	narrow := 0
	if f.Format.SampleBytes() == 2 && x.luma.Format() == device.R8 {
		narrow = narrowing(f.Format)
	}
	copyPlane(whole(x.luma), f.Planes[0], f.Stride[0], x.luma.Size().Y, narrow)
	switch f.Format.Planes() {
	case 2:
		copyPlane(whole(x.chroma), f.Planes[1], f.Stride[1], x.chroma.Size().Y, narrow)
	case 3:
		size := x.chroma.Size()
		dst := whole(x.chroma)
		n := len(dst) / size.Y
		for y := range size.Y {
			pairs(dst[y*n:][:n], f.Planes[1][y*f.Stride[1]:], f.Planes[2][y*f.Stride[2]:], f.Format.SampleBytes(), narrow)
		}
	}
}

// copyPlane copies the rows of a plane, without what is between them. If
// narrow isn't 0, samples of 16 bits lose that many.
func copyPlane(dst, src []byte, stride, rows, narrow int) {
	n := len(dst) / rows
	for y := range rows {
		to := dst[y*n:][:n]
		if narrow == 0 {
			copy(to, src[y*stride:][:n])
			continue
		}
		from := src[y*stride:][:2*n]
		for i := range to {
			to[i] = narrowed(from[2*i:], narrow)
		}
	}
}

func narrowed(b []byte, by int) byte {
	return byte(min((uint(binary.LittleEndian.Uint16(b))+1<<(by-1))>>by, 255))
}

// pairs fills a row with samples of a and b by turns.
func pairs(dst, a, b []byte, size, narrow int) {
	switch {
	case narrow != 0:
		n := len(dst) / 2
		a, b = a[:2*n], b[:2*n]
		for i := range n {
			dst[2*i], dst[2*i+1] = narrowed(a[2*i:], narrow), narrowed(b[2*i:], narrow)
		}
	case size == 2:
		n := len(dst) / 4
		a, b = a[:2*n], b[:2*n]
		for i := range n {
			v := uint32(binary.LittleEndian.Uint16(a[2*i:])) | uint32(binary.LittleEndian.Uint16(b[2*i:]))<<16
			binary.LittleEndian.PutUint32(dst[4*i:], v)
		}
	default:
		n := len(dst) / 2
		a, b = a[:n], b[:n]
		for len(a) >= 8 {
			x, y := binary.LittleEndian.Uint64(a), binary.LittleEndian.Uint64(b)
			binary.LittleEndian.PutUint64(dst, spread32(uint32(x))|spread32(uint32(y))<<8)
			binary.LittleEndian.PutUint64(dst[8:], spread32(uint32(x>>32))|spread32(uint32(y>>32))<<8)
			dst, a, b = dst[16:], a[8:], b[8:]
		}
		for i := range a {
			dst[2*i], dst[2*i+1] = a[i], b[i]
		}
	}
}

// spread32 puts a zero byte after each byte.
func spread32(v uint32) uint64 {
	x := uint64(v)
	x = (x | x<<16) & 0x0000ffff0000ffff
	return (x | x<<8) & 0x00ff00ff00ff00ff
}

// settleFilms is a part of settle.
func (p *Painter) settleFilms(c *Canvas, ok bool) {
	for _, x := range c.filmed {
		if x.by != c {
			continue
		}
		if x.by = nil; !ok {
			delete(p.films, x.number)
			p.discard(x)
		}
	}
	clear(c.filmed)
	c.filmed = c.filmed[:0]
}

// freeFilms frees the frames that weren't drawn since the clock was at before.
func (p *Painter) freeFilms(before uint64) {
	before = min(before, p.unused())
	for n, x := range p.films {
		if x.used < before && x.by == nil {
			delete(p.films, n)
			x.free()
		}
	}
	for n, x := range p.shared {
		if x.used < before {
			delete(p.shared, n)
			x.free()
		}
	}
}

// restFilms frees all but those that were drawn last or since then. It
// reports whether there were any, and whether some can go later.
func (p *Painter) restFilms(then time.Time) (freed, more bool) {
	all := [2]map[uint64]*film{p.films, p.shared}
	last := uint64(0)
	for _, films := range all {
		for _, x := range films {
			last = max(last, x.used)
		}
	}
	unused := p.unused()
	for _, films := range all {
		for k, x := range films {
			switch {
			case x.used == last || x.used >= unused || x.by != nil:
			case x.seen.Before(then):
				delete(films, k)
				x.free()
				freed = true
			default:
				more = true
			}
		}
	}
	return freed, more
}
