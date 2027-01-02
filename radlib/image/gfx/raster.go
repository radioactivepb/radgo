package gfx

import (
	"encoding/binary"
	"image"
	"math"
	"math/bits"
)

// rasterizer accumulates the signed area that edges contribute to each
// pixel of a bounding box. After all edges are added, a running sum along
// each row gives the winding coverage of every pixel, exact up to float
// precision. This is the signed-area accumulation approach used by modern
// font rasterizers; it anti-aliases analytically without supersampling.
//
// Coverage is only clip-invariant if the arithmetic is: edges are
// measured from box's corner, pinned to its left edge and cut at its
// right edge, and each row is summed from its left edge, all in floats
// whose rounding depends on those positions. So callers pass as box the
// shape's whole extent on the target (never the clip) and as vis the
// part they want painted; only vis's rows are stored and only its
// columns reach the painter, and the pixels there come out the same
// whatever vis is.
//
// Most pixels of a large shape lie on no edge. edge notes which blocks of
// cells it writes, and render takes the others as a whole: every cell in
// them is zero, so the running sum, and with it the coverage, stays what
// it was in the block before.
type rasterizer struct {
	box    image.Rectangle // device frame: origin, left pin and right cut
	w      int             // box width
	y0, y1 int             // rows of box (relative) that acc holds
	x0, x1 int             // columns of box (relative) handed to the painter
	acc    []float32       // y1-y0 rows of w+2 cells
	cov    []uint8         // one row of coverage, reused
	touch  []uint64        // per row, a bit for each block of acc that edge wrote to
	tw     int             // words of touch per row
	dirty  bool            // between reset and the end of render: acc and touch may hold values
}

// blockShift is the size of a block of cells as a power of two: 16
// cells. Most edges touch one or two pixels of a row.
const blockShift = 4

// reset prepares to rasterize within box, keeping the part in vis.
func (r *rasterizer) reset(box, vis image.Rectangle) {
	vis = vis.Intersect(box)
	r.box = box
	r.w = box.Dx()
	r.y0, r.y1 = vis.Min.Y-box.Min.Y, vis.Max.Y-box.Min.Y
	r.x0, r.x1 = vis.Min.X-box.Min.X, vis.Max.X-box.Min.X
	if vis.Empty() {
		r.y0, r.y1, r.x0, r.x1 = 0, 0, 0, 0
	}
	if r.dirty {
		// A painter panicked in the last fill, and the caller recovered.
		clear(r.acc[:cap(r.acc)])
		clear(r.touch[:cap(r.touch)])
	}
	r.dirty = true
	n := (r.w + 2) * (r.y1 - r.y0)
	if cap(r.acc) < n {
		r.acc = make([]float32, n)
	} else {
		r.acc = r.acc[:n] // always left zeroed by the previous fill
	}
	const cells = 64 << blockShift // in one word of touch
	r.tw = (r.w + 2 + cells - 1) / cells
	if n := r.tw * (r.y1 - r.y0); cap(r.touch) < n {
		r.touch = make([]uint64, n)
	} else {
		r.touch = r.touch[:n] // zeroed, like acc
	}
	if cap(r.cov) < r.w {
		r.cov = make([]uint8, r.w)
	}
	r.cov = r.cov[:r.w]
}

// addPoly adds the edges of a closed polygon in device coordinates.
func (r *rasterizer) addPoly(pts []Point) {
	if len(pts) < 2 {
		return
	}
	prev := pts[len(pts)-1]
	for _, p := range pts {
		r.line(prev, p)
		prev = p
	}
}

// line adds one edge, clipping it to the box horizontally. Parts left of
// the box are pinned to its left edge, where they still change the winding
// of every pixel to their right; parts right of it change nothing visible.
func (r *rasterizer) line(p0, p1 Point) {
	if !finite(p0) || !finite(p1) {
		return
	}
	ox, oy := float64(r.box.Min.X), float64(r.box.Min.Y)
	x0, y0, x1, y1 := p0.X-ox, p0.Y-oy, p1.X-ox, p1.Y-oy
	top, bot := float64(r.y0), float64(r.y1)
	if y0 == y1 || (y0 >= bot && y1 >= bot) || (y0 <= top && y1 <= top) {
		return
	}
	w := float64(r.w)
	// Order by x for clipping, remembering the original direction because
	// it decides the sign of the winding.
	flip := x0 > x1
	if flip {
		x0, y0, x1, y1 = x1, y1, x0, y0
	}
	e := func(ax, ay, bx, by float64) {
		// Only ys are pulled in, and only here, once the segment lies
		// within the box horizontally: edge divides by the height, and a
		// 1e308 height overflows. Clamping x instead (as this once did)
		// bent every segment that started beyond 2^30 pixels.
		const far = 1 << 60
		ay, by = clamp(ay, -far, far), clamp(by, -far, far)
		if flip {
			r.edge(bx, by, ax, ay)
		} else {
			r.edge(ax, ay, bx, by)
		}
	}
	if x0 >= w {
		return
	}
	if x0 < 0 {
		if x1 <= 0 {
			e(0, y0, 0, y1)
			return
		}
		// Halving keeps x1-x0 and y1-y0 finite for coordinates near
		// MaxFloat64 (and is exact otherwise).
		ym := y0 + (y1/2-y0/2)*((-x0/2)/(x1/2-x0/2))*2
		e(0, y0, 0, ym)
		x0, y0 = 0, ym
	}
	if x1 > w {
		ym := y0 + (y1/2-y0/2)*(((w-x0)/2)/(x1/2-x0/2))*2
		e(x0, y0, w, ym)
		return
	}
	e(x0, y0, x1, y1)
}

// edge accumulates a segment that lies within [0, w] horizontally.
func (r *rasterizer) edge(x0, y0, x1, y1 float64) {
	if y0 == y1 {
		return
	}
	dir := 1.0
	if y0 > y1 {
		x0, y0, x1, y1 = x1, y1, x0, y0
		dir = -1
	}
	// An edge this flat covers nothing visible, and dividing by its
	// height could overflow.
	if !(y1-y0 > 1e-9) {
		return
	}
	dxdy := (x1 - x0) / (y1 - y0)
	// Compare as floats first: y0 may be 2^60, which int() cannot hold on
	// 32-bit platforms.
	if y0 >= float64(r.y1) || y1 <= float64(r.y0) {
		return
	}
	ystart := int(math.Max(float64(r.y0), math.Floor(y0)))
	yend := int(math.Min(float64(r.y1), math.Ceil(y1)))
	stride := r.w + 2
	maxX := float64(r.w)
	for y := ystart; y < yend; y++ {
		top := max(float64(y), y0)
		bot := min(float64(y+1), y1)
		d := (bot - top) * dir
		xa := clamp(x0+(top-y0)*dxdy, 0, maxX)
		xb := clamp(x0+(bot-y0)*dxdy, 0, maxX)
		lo, hi := xa, xb
		if lo > hi {
			lo, hi = hi, lo
		}
		row := r.acc[(y-r.y0)*stride : (y-r.y0+1)*stride]
		lof := math.Floor(lo)
		loi := int(lof)
		hic := math.Ceil(hi)
		hii := int(hic)
		for b := loi >> blockShift; b <= max(hii, loi+1)>>blockShift; b++ {
			r.touch[(y-r.y0)*r.tw+b>>6] |= 1 << (b & 63)
		}
		if hii <= loi+1 {
			// The segment stays inside one pixel column.
			xm := 0.5*(xa+xb) - lof
			row[loi] += float32(d * (1 - xm))
			row[loi+1] += float32(d * xm)
			continue
		}
		s := 1 / (hi - lo)
		x0f := lo - lof
		a0 := 0.5 * s * (1 - x0f) * (1 - x0f)
		x1f := hi - hic + 1
		am := 0.5 * s * x1f * x1f
		row[loi] += float32(d * a0)
		if hii == loi+2 {
			row[loi+1] += float32(d * (1 - a0 - am))
		} else {
			a1 := s * (1.5 - x0f)
			row[loi+1] += float32(d * (a1 - a0))
			ds := float32(d * s)
			for xi := loi + 2; xi < hii-1; xi++ {
				row[xi] += ds
			}
			a2 := a1 + float64(hii-loi-3)*s
			row[hii-1] += float32(d * (1 - a2 - am))
		}
		row[hii] += float32(d * am)
	}
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// coverage turns a winding sum into the coverage of its pixel.
func coverage(a float32, rule FillRule, aliased bool) uint8 {
	if rule == NonZero && !aliased {
		return smoothNonZero(a)
	}
	if a < 0 {
		a = -a
	}
	if rule == EvenOdd {
		if a >= 2 {
			a = float32(math.Mod(float64(a), 2))
		}
		if a > 1 {
			a = 2 - a
		}
	}
	if aliased {
		if a >= 0.5 {
			return 255
		}
		return 0
	}
	return uint8(a*255 + 0.5)
}

// smoothNonZero is coverage for the non-zero rule with antialiasing, the
// common case, small enough to be inlined.
func smoothNonZero(a float32) uint8 {
	if a < 0 {
		a = -a
	}
	if a > 1 {
		a = 1
	}
	return uint8(a*255 + 0.5)
}

// render resolves coverage row by row, hands the covered pixels of each
// row to pt from left to right, and leaves the accumulator zeroed for the
// next fill. A row is one span, or several where blocks without coverage
// lie between them; each starts and ends with a covered pixel.
func (r *rasterizer) render(s *Surface, rule FillRule, pt painter) {
	aliased := s != nil && s.st.aliased
	common := rule == NonZero && !aliased
	stride := r.w + 2
	for y := r.y0; y < r.y1; y++ {
		row := r.acc[(y-r.y0)*stride : (y-r.y0+1)*stride]
		touch := r.touch[(y-r.y0)*r.tw : (y-r.y0+1)*r.tw]
		var a float32
		start, end := -1, 0 // cov[start:end] is still to be painted, if start >= 0
		// Columns left of the visible ones only feed the running sum;
		// those right of them are just cleared.
		for x := 0; x < r.x1; {
			b := x >> blockShift
			if touch[b>>6]>>(b&63)&1 != 0 {
				next := min((b+1)<<blockShift, r.x1)
				for ; x < min(r.x0, next); x++ {
					a += row[x]
				}
				if x == next {
					continue
				}
				cells, cov := row[x:next], r.cov[x:next]
				if common {
					for i, d := range cells {
						a += d
						cov[i] = smoothNonZero(a)
					}
				} else {
					for i, d := range cells {
						a += d
						cov[i] = coverage(a, rule, aliased)
					}
				}
				n := len(cov)
				for n > 0 && cov[n-1] == 0 {
					n--
				}
				if n > 0 {
					if start < 0 {
						i := 0
						for cov[i] == 0 {
							i++
						}
						start = x + i
					}
					end = x + n
				}
				x = next
				continue
			}
			next := min(nextBlock(touch, b)<<blockShift, r.x1)
			x = max(x, r.x0)
			if x >= next {
				x = next
				continue
			}
			if v := coverage(a, rule, aliased); v != 0 {
				fillCov(r.cov[x:next], v)
				if start < 0 {
					start = x
				}
				end = next
			} else if start >= 0 {
				pt.span(s, r.box.Min.X+start, r.box.Min.Y+y, r.cov[start:end])
				start = -1
			}
			x = next
		}
		if start >= 0 {
			pt.span(s, r.box.Min.X+start, r.box.Min.Y+y, r.cov[start:end])
		}
		for i, w := range touch {
			for ; w != 0; w &= w - 1 {
				b := i<<6 + bits.TrailingZeros64(w)
				clear(row[b<<blockShift : min((b+1)<<blockShift, stride)])
			}
			touch[i] = 0
		}
	}
	r.dirty = false
}

// nextBlock returns the first block from b on whose bit is set in touch, or
// one behind the row.
func nextBlock(touch []uint64, b int) int {
	i := b >> 6
	if w := touch[i] >> (b & 63); w != 0 {
		return b + bits.TrailingZeros64(w)
	}
	for i++; i < len(touch); i++ {
		if touch[i] != 0 {
			return i<<6 + bits.TrailingZeros64(touch[i])
		}
	}
	return i << 6
}

// fillCov sets all of cov to v.
func fillCov(cov []uint8, v uint8) {
	w := uint64(v) * 0x0101010101010101
	for len(cov) >= 8 {
		binary.LittleEndian.PutUint64(cov, w)
		cov = cov[8:]
	}
	for i := range cov {
		cov[i] = v
	}
}

// painter blends a run of pixels with per-pixel coverage.
type painter interface {
	span(s *Surface, x, y int, cov []uint8)
}

// solidPainter paints one premultiplied color with source-over.
type solidPainter struct{ c pixel }

func (p solidPainter) span(s *Surface, x, y int, cov []uint8) {
	px := s.row(x, y, len(cov))
	c := p.c
	src := uint32(c.b) | uint32(c.g)<<8 | uint32(c.r)<<16 | uint32(c.a)<<24
	for j := 0; j < len(cov); j++ {
		if c.a == 255 && j+8 <= len(cov) && binary.LittleEndian.Uint64(cov[j:]) == math.MaxUint64 {
			// Eight pixels and more inside an opaque shape: just store them.
			e := j + 8
			for e+8 <= len(cov) && binary.LittleEndian.Uint64(cov[e:]) == math.MaxUint64 {
				e += 8
			}
			fillWords(px[j*4:e*4], src)
			j = e - 1
			continue
		}
		k := cov[j]
		if k == 0 {
			continue
		}
		d := px[j*4 : j*4+4 : j*4+4]
		sv := src
		if k != 255 {
			sv = scale32(src, uint32(k))
		} else if c.a == 255 {
			binary.LittleEndian.PutUint32(d, src)
			continue
		}
		binary.LittleEndian.PutUint32(d, over32(binary.LittleEndian.Uint32(d), sv))
	}
}

// fillWords sets the pixels of d, a multiple of eight of them, to v.
func fillWords(d []byte, v uint32) {
	two := uint64(v)<<32 | uint64(v)
	n := min(len(d), 256)
	for i := 0; i+32 <= n; i += 32 {
		e := d[i : i+32 : i+32]
		binary.LittleEndian.PutUint64(e, two)
		binary.LittleEndian.PutUint64(e[8:], two)
		binary.LittleEndian.PutUint64(e[16:], two)
		binary.LittleEndian.PutUint64(e[24:], two)
	}
	// The rest of a long run by copying what is there, which is faster.
	for ; n < len(d); n *= 2 {
		copy(d[n:], d[:n])
	}
}

// scale32 multiplies all four 8-bit channels of v by k/255, rounding.
func scale32(v, k uint32) uint32 {
	rb := (v & 0x00ff00ff) * k
	ag := (v >> 8 & 0x00ff00ff) * k
	rb += 0x00800080
	ag += 0x00800080
	rb = (rb + (rb >> 8 & 0x00ff00ff)) >> 8 & 0x00ff00ff
	ag = (ag + (ag >> 8 & 0x00ff00ff)) & 0xff00ff00
	return rb | ag
}

// over32 composites premultiplied src over dst, both packed as
// little-endian B, G, R, A words.
func over32(dst, src uint32) uint32 {
	return src + scale32(dst, 255-src>>24)
}

// blendOver composites premultiplied src over d (B, G, R, A bytes).
func blendOver(d []byte, src pixel) {
	switch src.a {
	case 0:
		if src.b|src.g|src.r == 0 {
			return
		}
	case 255:
		d[0], d[1], d[2], d[3] = src.b, src.g, src.r, 255
		return
	}
	inv := 255 - src.a
	d[0] = src.b + mul255(d[0], inv)
	d[1] = src.g + mul255(d[1], inv)
	d[2] = src.r + mul255(d[2], inv)
	d[3] = src.a + mul255(d[3], inv)
}
