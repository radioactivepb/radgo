package gfx

import (
	"encoding/binary"
	"image"
	"math"
)

// rasterizer accumulates the signed area that edges contribute to each
// pixel of a bounding box. After all edges are added, a running sum along
// each row gives the winding coverage of every pixel, exact up to float
// precision. This is the signed-area accumulation approach used by modern
// font rasterizers; it anti-aliases analytically without supersampling.
type rasterizer struct {
	box  image.Rectangle // device pixels covered by acc
	w, h int
	acc  []float32 // h rows of w+2 cells
	cov  []uint8   // one row of coverage, reused
}

func (r *rasterizer) reset(box image.Rectangle) {
	r.box = box
	r.w, r.h = box.Dx(), box.Dy()
	n := (r.w + 2) * r.h
	if cap(r.acc) < n {
		r.acc = make([]float32, n)
	} else {
		r.acc = r.acc[:n] // always left zeroed by the previous fill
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
	if y0 == y1 || (y0 >= float64(r.h) && y1 >= float64(r.h)) || (y0 <= 0 && y1 <= 0) {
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
	if y0 >= float64(r.h) || y1 <= 0 {
		return
	}
	ystart := int(math.Max(0, math.Floor(y0)))
	yend := int(math.Min(float64(r.h), math.Ceil(y1)))
	stride := r.w + 2
	maxX := float64(r.w)
	for y := ystart; y < yend; y++ {
		top := math.Max(float64(y), y0)
		bot := math.Min(float64(y+1), y1)
		d := (bot - top) * dir
		xa := clamp(x0+(top-y0)*dxdy, 0, maxX)
		xb := clamp(x0+(bot-y0)*dxdy, 0, maxX)
		lo, hi := xa, xb
		if lo > hi {
			lo, hi = hi, lo
		}
		row := r.acc[y*stride : (y+1)*stride]
		lof := math.Floor(lo)
		loi := int(lof)
		hic := math.Ceil(hi)
		hii := int(hic)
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

// render resolves coverage row by row, hands each non-empty run to paint,
// and leaves the accumulator zeroed for the next fill.
func (r *rasterizer) render(s *Surface, rule FillRule, pt painter) {
	stride := r.w + 2
	for y := 0; y < r.h; y++ {
		row := r.acc[y*stride : (y+1)*stride]
		var a float32
		first, last := -1, -1
		for x := 0; x < r.w; x++ {
			a += row[x]
			row[x] = 0
			c := a
			if c < 0 {
				c = -c
			}
			if rule == EvenOdd {
				c = float32(math.Mod(float64(c), 2))
				if c > 1 {
					c = 2 - c
				}
			} else if c > 1 {
				c = 1
			}
			v := uint8(c*255 + 0.5)
			if s != nil && s.st.aliased {
				v = 0
				if c >= 0.5 {
					v = 255
				}
			}
			r.cov[x] = v
			if v != 0 {
				if first < 0 {
					first = x
				}
				last = x
			}
		}
		row[r.w], row[r.w+1] = 0, 0
		if first >= 0 {
			pt.span(s, r.box.Min.X+first, r.box.Min.Y+y, r.cov[first:last+1])
		}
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
	for j, k := range cov {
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
