package gfx

// Drawing pictures: the frames of videos and animations, and large artwork.
// What is done here is done for speed only. The pixels are those of blendOver
// for a copy and of imagePainter for a scaled picture, one at a time.

import (
	"encoding/binary"
	"image"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
)

const (
	// A picture of this many pixels or more is drawn on several cores.
	bandedCopy   = 1 << 18
	bandedSample = 1 << 15
	// bandRows is how many rows a core takes at a time.
	bandRows = 32
)

// inBands calls work in as many goroutines as there are cores for, the
// calling one included. Each takes bands of the rows y0 to y1 until none is
// left. work must not panic, as only the caller's goroutine could recover.
func inBands(y0, y1 int, work func(take func() (int, int, bool))) {
	var next atomic.Int64
	take := func() (int, int, bool) {
		lo := y0 + int(next.Add(1)-1)*bandRows
		return lo, min(lo+bandRows, y1), lo < y1
	}
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), (y1-y0+bandRows-1)/bandRows) - 1 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			work(take)
		}()
	}
	work(take)
	wg.Wait()
}

// apart reports that drawing on s can't change the pixels of src, so that
// they may be read in any order and several at a time.
func (s *Surface) apart(src *Surface) bool {
	a, b := s.Pix, src.Pix
	if s.layer != nil {
		a = s.layer.pix
	}
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	a0, b0 := uintptr(unsafe.Pointer(&a[0])), uintptr(unsafe.Pointer(&b[0]))
	return a0+uintptr(len(a)) <= b0 || b0+uintptr(len(b)) <= a0
}

// whole reports that s has all the pixels it says it has, each row apart
// from the next, so that goroutines drawing with it can't panic or write the
// same bytes. A Surface's fields can be set to anything.
func (s *Surface) whole() bool {
	return s.W > 0 && s.H > 0 && s.W <= math.MaxInt/4 && s.Stride >= s.W*4 &&
		len(s.Pix) >= s.W*4 && (len(s.Pix)-s.W*4)/s.Stride >= s.H-1
}

// blitRows composites the part of src that falls on r, with src's top-left
// corner at (x, y).
func (s *Surface) blitRows(src *Surface, x, y int, r image.Rectangle, apart bool) {
	n := r.Dx() * 4
	for dy := r.Min.Y; dy < r.Max.Y; dy++ {
		d := s.row(r.Min.X, dy, r.Dx())
		sp := src.Pix[(dy-y)*src.Stride+(r.Min.X-x)*4:][:n]
		if apart {
			over(d, sp)
			continue
		}
		for i := 0; i < n; i += 4 {
			blendOver(d[i:i+4:i+4], pixel{sp[i], sp[i+1], sp[i+2], sp[i+3]})
		}
	}
}

// over composites the premultiplied pixels of src over those of dst, which
// is as long and elsewhere in memory. Runs of opaque pixels are copied and
// runs of empty ones skipped.
func over(dst, src []byte) {
	const alphas = 0xff000000_ff000000
	dst = dst[:len(src)]
	for len(src) > 0 {
		n := 0
		for n+32 <= len(src) {
			q := src[n : n+32 : n+32]
			if binary.LittleEndian.Uint64(q)&binary.LittleEndian.Uint64(q[8:])&
				binary.LittleEndian.Uint64(q[16:])&binary.LittleEndian.Uint64(q[24:])&alphas != alphas {
				break
			}
			n += 32
		}
		for n < len(src) && src[n+3] == 255 {
			n += 4
		}
		copy(dst, src[:n])
		dst, src = dst[n:], src[n:]

		n = 0
		for n < len(src) && src[n+3] != 255 {
			if src[n+3] == 0 && n+32 <= len(src) {
				q := src[n : n+32 : n+32]
				if binary.LittleEndian.Uint64(q)|binary.LittleEndian.Uint64(q[8:])|
					binary.LittleEndian.Uint64(q[16:])|binary.LittleEndian.Uint64(q[24:]) == 0 {
					n += 32
					continue
				}
			}
			blendOver(dst[n:n+4:n+4], pixel{src[n], src[n+1], src[n+2], src[n+3]})
			n += 4
		}
		dst, src = dst[n:], src[n:]
	}
}

// drawSampled draws src into the polygons of a rectangle, sampled
// bilinearly through m (device to src pixels). It paints what fillPolys with
// an imagePainter would.
func (s *Surface) drawSampled(src *Surface, m Affine, polys []polyline) {
	box, ok := polyBounds(polys)
	if !ok {
		return
	}
	// As in fillPolys: the shape's extent on the surface is what is
	// rasterized, and the clip's part of it what is painted.
	frame := box.Intersect(s.Bounds())
	vis := box.Intersect(s.st.clip).Intersect(frame)
	if vis.Empty() {
		return
	}
	// A rectangle on whole pixels covers each of them fully: there is
	// nothing to rasterize.
	full := onPixels(polys)
	apart := s.apart(src)
	var cols []sampleColumn
	// Without rotation or skew the columns are the same in every row.
	if m.B == 0 && m.C == 0 && apart && moderate(m) {
		cols = s.sampleColumns(src, m, vis)
	}

	if apart && vis.Dx()*vis.Dy() >= bandedSample && s.whole() && src.whole() && runtime.GOMAXPROCS(0) > 1 {
		if s.layer == nil && s.frozen != 0 {
			s.frozen = 0 // before the goroutines, which would all do it
		}
		inBands(vis.Min.Y, vis.Max.Y, func(take func() (int, int, bool)) {
			mem := bandPool.Get().(*scaleScratch)
			var pt painter = &imagePainter{src: src, m: m}
			var sc *scaler
			if cols != nil {
				sc = &mem.sc
				*sc = newScaler(src, m, vis.Min.X, cols, mem)
				pt = sc
			}
			if s.st.cm != nil || s.st.fade != 0 {
				pt = &maskedPainter{pt: pt, m: s.st.cm, a: 255 - s.st.fade}
			}
			for y0, y1, ok := take(); ok; y0, y1, ok = take() {
				s.paintRows(&mem.ras, frame, image.Rect(vis.Min.X, y0, vis.Max.X, y1), polys, full, pt)
			}
			if sc != nil {
				sc.src = nil
			}
			bandPool.Put(mem)
		})
		return
	}
	var pt painter = &imagePainter{src: src, m: m}
	if cols != nil {
		sc := &s.sampled.sc
		*sc = newScaler(src, m, vis.Min.X, cols, &s.sampled)
		pt = sc
		defer func() { sc.src = nil }() // don't keep the picture
	}
	s.paintRows(&s.ras, frame, vis, polys, full, s.wrap(pt))
}

// paintRows paints the pixels of the rectangle polys that lie in vis.
func (s *Surface) paintRows(ras *rasterizer, frame, vis image.Rectangle, polys []polyline, full bool, pt painter) {
	if full {
		if cap(ras.cov) < vis.Dx() {
			ras.cov = make([]uint8, vis.Dx())
		}
		cov := ras.cov[:vis.Dx()]
		fillCov(cov, 255)
		for y := vis.Min.Y; y < vis.Max.Y; y++ {
			pt.span(s, vis.Min.X, y, cov)
		}
		return
	}
	ras.reset(frame, vis)
	for _, pl := range polys {
		ras.addPoly(pl.pts)
	}
	ras.render(s, NonZero, pt)
}

// onPixels reports that polys is one rectangle, upright, with its corners on
// whole pixels.
func onPixels(polys []polyline) bool {
	if len(polys) != 1 || len(polys[0].pts) < 4 {
		return false
	}
	pts := polys[0].pts
	last := pts[len(pts)-1]
	for _, q := range pts {
		if !isInt(q.X) || !isInt(q.Y) || (q.X != last.X && q.Y != last.Y) {
			return false
		}
		last = q
	}
	return true
}

// moderate reports that m's numbers are of a size at which no coordinate
// overflows. Others are left to imagePainter.
func moderate(m Affine) bool {
	const most = 1e15
	return math.Abs(m.A) < most && math.Abs(m.D) < most && math.Abs(m.E) < most && math.Abs(m.F) < most
}

// sampleColumn is what a column of device pixels is mixed of: the source
// pixels at byte offsets a and b of a row, the second weighing w of 256.
type sampleColumn struct {
	a, b, w uint32
}

// scaleScratch is what is kept between draws of scaled pictures: by a
// surface, and in bandPool for each goroutine of a large draw.
type scaleScratch struct {
	cols []sampleColumn // of a surface
	ras  rasterizer     // of a goroutine
	rows [2][]uint64
	sc   scaler
}

var bandPool = sync.Pool{New: func() any { return new(scaleScratch) }}

// sampleColumns works out the columns of vis as sample does.
func (s *Surface) sampleColumns(src *Surface, m Affine, vis image.Rectangle) []sampleColumn {
	if src.W > math.MaxInt32/4 {
		return nil
	}
	if cap(s.sampled.cols) < vis.Dx() {
		s.sampled.cols = make([]sampleColumn, vis.Dx())
	}
	cols := s.sampled.cols[:vis.Dx()]
	for i := range cols {
		cx := float64(vis.Min.X+i) + 0.5
		// The conversion keeps the compiler from fusing the two into one
		// operation, which would round differently from imagePainter.
		u := float64(m.A*cx) + m.E
		u -= 0.5
		fx := math.Floor(u)
		tx := u - fx
		cols[i] = sampleColumn{
			a: uint32(clampInt(toInt(fx), 0, src.W-1)) * 4,
			b: uint32(clampInt(toInt(fx)+1, 0, src.W-1)) * 4,
			w: uint32(tx*256 + 0.5),
		}
	}
	return cols
}

// scaler is imagePainter for a picture that isn't rotated or skewed: each
// row of the source is mixed across once, and two such rows are mixed down
// for each row of pixels. The sums are kept whole in between, so that the
// pixels are rounded once, as imagePainter's are.
type scaler struct {
	src  *Surface
	d, f float64 // a row of pixels at cy samples the source at d*cy+f
	x0   int     // the column of cols[0]
	cols []sampleColumn
	// rows are source rows mixed across: of each pixel, four lanes of 16
	// bits.
	rows   [2][]uint64
	y      [2]int  // which rows those are, or -1
	opaque [2]bool // whether all their pixels are
}

// newScaler returns a scaler that uses the row memory of keep.
func newScaler(src *Surface, m Affine, x0 int, cols []sampleColumn, keep *scaleScratch) scaler {
	p := scaler{src: src, d: m.D, f: m.F, x0: x0, cols: cols, y: [2]int{-1, -1}}
	for i := range p.rows {
		if cap(keep.rows[i]) < len(cols) {
			keep.rows[i] = make([]uint64, len(cols))
		}
		p.rows[i] = keep.rows[i][:len(cols)]
	}
	return p
}

// across returns source row y mixed across, and whether it is opaque. The
// row kept is left alone.
func (p *scaler) across(y, kept int) ([]uint64, bool) {
	for i := range p.y {
		if p.y[i] == y {
			return p.rows[i], p.opaque[i]
		}
	}
	i := 0
	if p.y[0] == kept {
		i = 1
	}
	p.y[i] = y
	src := p.src.Pix[y*p.src.Stride:][:p.src.W*4]
	row := p.rows[i][:len(p.cols)]
	all := ^uint64(0)
	for x := range row {
		c := &p.cols[x]
		a, b := inLanes(binary.LittleEndian.Uint32(src[c.a:])), inLanes(binary.LittleEndian.Uint32(src[c.b:]))
		v := a*uint64(256-c.w) + b*uint64(c.w)
		row[x] = v
		all &= v
	}
	// The alpha of an opaque pixel is 255*256, and no lane is larger.
	p.opaque[i] = all>>56 == 0xff
	return row, p.opaque[i]
}

// inLanes puts the four bytes of v into four lanes of 16 bits.
func inLanes(v uint32) uint64 {
	x := uint64(v)
	x = (x | x<<16) & 0x0000ffff_0000ffff
	return (x | x<<8) & 0x00ff00ff_00ff00ff
}

// mixDown mixes two rows scaled across, the second weighing w1 of 256, into
// a pixel.
func mixDown(a, b, w0, w1 uint64) uint32 {
	const lanes, half = 0x0000ffff_0000ffff, 0x00008000_00008000
	// Lanes of 32 bits now: blue and red, then green and alpha.
	br := (a&lanes)*w0 + (b&lanes)*w1 + half
	ga := (a>>16&lanes)*w0 + (b>>16&lanes)*w1 + half
	return uint32(br>>16)&0x000000ff | uint32(br>>32)&0x00ff0000 |
		uint32(ga>>8)&0x0000ff00 | uint32(ga>>24)&0xff000000
}

func (p *scaler) span(s *Surface, x, y int, cov []uint8) {
	cy := float64(y) + 0.5
	v := float64(p.d*cy) + p.f // not fused: see sampleColumns
	v -= 0.5
	fy := math.Floor(v)
	y0 := clampInt(toInt(fy), 0, p.src.H-1)
	y1 := clampInt(toInt(fy)+1, 0, p.src.H-1)
	w1 := uint64(uint32((v-fy)*256 + 0.5))
	w0 := 256 - w1
	a, opaqueA := p.across(y0, y1)
	b, opaqueB := p.across(y1, y0)
	a, b = a[x-p.x0:][:len(cov)], b[x-p.x0:][:len(cov)]
	opaque := opaqueA && opaqueB
	px := s.row(x, y, len(cov))[:len(cov)*4]
	for j := 0; j < len(cov); j++ {
		k := cov[j]
		if k == 0 {
			continue
		}
		if k == 255 && opaque && j+8 <= len(cov) && binary.LittleEndian.Uint64(cov[j:]) == math.MaxUint64 {
			// Eight or more pixels well inside an opaque picture: several
			// at once, and nothing to blend.
			e := j + 8
			for e+8 <= len(cov) && binary.LittleEndian.Uint64(cov[e:]) == math.MaxUint64 {
				e += 8
			}
			mixRows(px[j*4:e*4], a[j:e], b[j:e], w0, w1)
			j = e - 1
			continue
		}
		c := mixDown(a[j], b[j], w0, w1)
		d := px[j*4 : j*4+4 : j*4+4]
		if k != 255 {
			c = scale32(c, uint32(k))
		}
		if c>>24 == 255 {
			binary.LittleEndian.PutUint32(d, c)
			continue
		}
		blendOver(d, pixel{uint8(c), uint8(c >> 8), uint8(c >> 16), uint8(c >> 24)})
	}
}
