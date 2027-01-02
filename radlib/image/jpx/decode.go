package jpx

import (
	"math"
	"math/bits"
	"sync"
)

// From the packets of the tiles to the samples of the picture.

// decodes reports whether component c of t is decoded: if it is shown, or if
// one that is shown is mixed with it.
func (d *decoder) decodes(t *tile, c int) bool {
	return d.needed[c] || t.mixes() && c < 3 && (d.needed[0] || d.needed[1] || d.needed[2])
}

// mixes tells whether the first three components have a colour transform.
func (t *tile) mixes() bool { return t.mct && len(t.codings) >= 3 }

// allocate makes room for the picture, and makes it smaller if it has to be.
func (d *decoder) allocate() {
	w, h := int64(min(d.tw, d.Width)), int64(min(d.th, d.Height))
	mixes, levels := false, maxLevels
	for _, t := range d.tiles {
		mixes = mixes || t.mixes()
		for c := range t.codings {
			if t.codings[c].ppx != nil && d.decodes(t, c) {
				levels = min(levels, t.codings[c].levels)
			}
		}
	}
	// need is how many bytes the picture and the largest tile take.
	need := func(shift int) int64 {
		area := func(w, h int64, k component) int64 {
			return (w/int64(k.dx)>>shift + 2) * (h/int64(k.dy)>>shift + 2)
		}
		one, three, lines := int64(0), int64(0), int64(0)
		for i, k := range d.comps {
			a := sampleBytes * area(w, h, k)
			if d.needed[i] || mixes && i < 3 { // what join takes
				high := h/int64(k.dy)>>shift + 2
				lines = max(lines, a/joinPart, sampleBytes*joinSome*(high+2*pad))
			}
			if d.needed[i] || mixes && i < 3 {
				one = max(one, a)
			}
			if mixes && i < 3 {
				three += a
			}
		}
		x, y := d.corner(d.x1, d.y1, shift)
		x0, y0 := d.corner(d.x0, d.y0, shift)
		return int64(x-x0)*int64(y-y0)*int64(len(d.channels)*d.SampleBytes()) + max(one, three) + lines
	}
	for need(d.reduce) > min(d.room, math.MaxInt/2) {
		if d.reduce >= min(d.opt.MaxShrink, levels) {
			tooLarge("it takes too much memory")
		}
		d.reduce++
	}
	d.hold(need(d.reduce))
	d.left, d.top = d.corner(d.x0, d.y0, d.reduce)
	x, y := d.corner(d.x1, d.y1, d.reduce)
	d.Width, d.Height = x-d.left, y-d.top
	if d.Width < 1 || d.Height < 1 {
		tooLarge("it takes too much memory") // too small to be made smaller
	}

	// What no tile covers stays grey, and is opaque.
	pixel := make([]byte, 0, len(d.channels)*2)
	for _, c := range d.channels {
		v := uint32(1) << (d.Depth - 1)
		if c.opacity {
			v = 1<<d.Depth - 1
		}
		if d.Depth > 8 {
			pixel = append(pixel, byte(v>>8))
		}
		pixel = append(pixel, byte(v))
	}
	d.pix = make([]byte, d.Width*d.Height*len(pixel))
	n := copy(d.pix, pixel)
	for n < len(d.pix) {
		n += copy(d.pix[n:], d.pix[:n])
	}
}

// corner gives x, y of the reference grid in the picture made smaller.
func (d *decoder) corner(x, y, reduce int) (int, int) {
	return ceilShift(x, reduce), ceilShift(y, reduce)
}

func (d *decoder) decodeTile(t *tile) {
	defer func() {
		t.comps, t.data = nil, nil
		d.tileComps.release()
		d.resolutions.release()
		d.precincts.release()
		d.order, d.parts = reuse(d.order), reuse(d.parts)
	}()
	d.layOut(t)
	d.note(damage(func() { d.readPackets(t) })) // what was read is shown
	if t.mixes() && d.decodes(t, 0) {
		whole := 0
		for c := range 3 {
			whole += b2i(t.comps[c].reversible)
		}
		for _, k := range d.comps[1:3] {
			if first := d.comps[0]; k.dx != first.dx || k.dy != first.dy || whole%3 != 0 {
				fail("the components do not fit each other")
			}
		}
		if whole == 3 {
			mix(d, t, reversible, unmixRCT)
		} else {
			mix(d, t, irreversible, unmixICT)
		}
	}
	for c := range t.comps {
		switch {
		case !d.needed[c] || t.mixes() && c < 3:
		case t.comps[c].reversible:
			store(d, c, synthesize(d, &t.comps[c], reversible))
		default:
			store(d, c, synthesize(d, &t.comps[c], irreversible))
		}
	}
}

// path is one of the two ways to decode a tile-component.
type path[T number] struct {
	lift func(v []T, n, first int)
	// value makes a coefficient of its magnitude, of which the last missing
	// bits are not known.
	value func(v uint32, missing int, step float32) T
}

var reversible = path[int32]{lift53, func(v uint32, missing int, _ float32) int32 {
	if missing > 0 {
		v |= 1 << (missing - 1)
	}
	return int32(v)
}}

var irreversible = path[float32]{lift97, func(v uint32, missing int, step float32) float32 {
	return (float32(v) + float32(uint32(1)<<missing)/2) * step
}}

// mix decodes the first three components and undoes their transform.
func mix[T number](d *decoder, t *tile, how path[T], undo func(a, b, c []T)) {
	var p [3]*plane[T]
	for c := range p {
		p[c] = synthesize(d, &t.comps[c], how)
	}
	const some = 1 << 14
	n := len(p[0].v)
	d.each((n+some-1)/some, func(i int) {
		from, to := i*some, min(n, (i+1)*some)
		undo(p[0].v[from:to], p[1].v[from:to], p[2].v[from:to])
	})
	for c := range p {
		if d.needed[c] {
			store(d, c, p[c])
		}
	}
}

// unmixRCT undoes the reversible colour transform, G.2.
func unmixRCT(a, b, c []int32) {
	for i := range a {
		g := a[i] - (b[i]+c[i])>>2
		a[i], b[i], c[i] = c[i]+g, g, b[i]+g
	}
}

// unmixICT undoes the irreversible one, G.3.
func unmixICT(a, b, c []float32) {
	for i := range a {
		y, cb, cr := a[i], b[i], c[i]
		a[i], b[i], c[i] = y+1.402*cr, y-0.344136*cb-0.714136*cr, y+1.772*cb
	}
}

// synthesize decodes the code-blocks of a tile-component and puts its
// resolutions together.
func synthesize[T number](d *decoder, c *tileComp, how path[T]) *plane[T] {
	type job struct {
		band *subBand
		cb   *codeBlock
		at   int // where it goes in the plane
	}
	top := len(c.res) - 1 - d.reduce
	whole := &c.res[top]
	p := &plane[T]{x0: whole.x0, y0: whole.y0, w: whole.x1 - whole.x0, h: whole.y1 - whole.y0}
	d.spend(sampleSteps * int64(p.w) * int64(p.h))
	p.v = make([]T, p.w*p.h)
	if len(p.v) == 0 {
		return p
	}
	var jobs []job
	for r := range top + 1 {
		res := &c.res[r]
		for i := range res.bands {
			b := &res.bands[i]
			x, y := 0, 0 // the corner of the band
			if b.orient&1 != 0 {
				x = c.res[r-1].x1 - c.res[r-1].x0
			}
			if b.orient&2 != 0 {
				y = c.res[r-1].y1 - c.res[r-1].y0
			}
			for j := range res.precincts {
				if res.precincts[j].bands == nil {
					continue
				}
				blocks := res.precincts[j].bands[i].blocks
				for k := range blocks {
					if cb := &blocks[k]; cb.passes > 0 {
						jobs = append(jobs, job{b, cb, (y+int(cb.y0)-b.y0)*p.w + x + int(cb.x0) - b.x0})
					}
				}
			}
		}
	}
	pool := sync.Pool{New: func() any { return new(blockDecoder) }}
	const some = 8
	d.each((len(jobs)+some-1)/some, func(i int) {
		bd := pool.Get().(*blockDecoder)
		defer pool.Put(bd)
		for _, j := range jobs[i*some : min(len(jobs), (i+1)*some)] {
			bd.decode(j.cb, j.band.orient, c.style, j.band.planes+c.shift)
			for y := range bd.h {
				out := p.v[j.at+y*p.w:][:bd.w]
				k := (y+1)*bd.stride + 1
				for x, v := range bd.val[k:][:bd.w] {
					if v == 0 {
						continue
					}
					missing := int(bd.low[k+x])
					if c.shift > 0 && v>>min(c.shift, 31) != 0 { // in a region of interest, H.1
						v >>= c.shift
						missing = max(0, missing-c.shift)
					}
					t := how.value(v, missing, j.band.step)
					if bd.flags[k+x]&neg != 0 {
						t = -t
					}
					out[x] = t
				}
			}
			j.cb.segments = nil
		}
	})
	for r := 1; r <= top; r++ {
		q, low := &c.res[r], &c.res[r-1]
		join(d, p, q.x0, q.y0, q.x1-q.x0, q.y1-q.y0, low.x1-low.x0, low.y1-low.y0, how.lift)
	}
	return p
}

// target is where a component goes in a pixel, and how.
type target struct {
	at      int // the byte of the pixel
	palette []uint32
	from    uint32 // the highest value of the palette's or component's samples
}

// store writes a tile-component into the picture.
func store[T number](d *decoder, c int, p *plane[T]) {
	if len(p.v) == 0 {
		return // made smaller, the tile covers no pixel
	}
	k := d.comps[c]
	size, wide := d.SampleBytes(), d.Depth > 8
	top := uint32(1)<<d.Depth - 1
	var to []target
	for i, ch := range d.channels {
		if ch.comp == c {
			to = append(to, target{i * size, ch.palette, 1<<ch.depth - 1})
		}
	}
	// The component's own first and last places. A pixel takes the sample
	// at or before it, or the first.
	x0, y0 := ceilShift(ceilDiv(d.x0, k.dx), d.reduce), ceilShift(ceilDiv(d.y0, k.dy), d.reduce)
	x1, y1 := ceilShift(ceilDiv(d.x1, k.dx), d.reduce), ceilShift(ceilDiv(d.y1, k.dy), d.reduce)
	pixels := func(s, lo, hi, step, first, n int) (from, to int) {
		if from = 0; s > lo {
			from = int(min(int64(s)*int64(step)-int64(first), int64(n)))
		}
		if to = n; s < hi-1 {
			to = int(min(int64(s+1)*int64(step)-int64(first), int64(n)))
		}
		return max(from, 0), max(to, 0)
	}
	bytes := len(d.channels) * size
	half, most := float32(uint32(1)<<(k.depth-1)), int64(1)<<k.depth-1
	const some = 8
	d.each((p.h+some-1)/some, func(i int) {
		row := make([]uint32, p.w)
		for y := i * some; y < min(p.h, (i+1)*some); y++ {
			// Signed samples are moved too: no colour has negative ones.
			switch line := any(p.v[y*p.w:][:p.w]).(type) {
			case []int32:
				for x, v := range line {
					row[x] = uint32(max(0, min(int64(v)+(most+1)/2, most)))
				}
			case []float32:
				for x, v := range line {
					// Not a number, which only damaged steps give, is 0.
					if f := v + half + 0.5; f > 0 {
						row[x] = uint32(min(int64(min(f, 1<<30)), most))
					} else {
						row[x] = 0
					}
				}
			}
			for _, t := range to {
				values := row
				if t.palette != nil || t.from != top {
					values = make([]uint32, len(row))
					for x, v := range row {
						if t.palette != nil {
							v = t.palette[min(int(v), len(t.palette)-1)]
						}
						values[x] = rescale(v, t.from, top)
					}
				}
				from, end := pixels(p.y0+y, y0, y1, k.dy, d.top, d.Height)
				for py := from; py < end; py++ {
					out := d.pix[py*d.Width*bytes:][:d.Width*bytes]
					if k.dx == 1 {
						put(out[(p.x0-x0)*bytes+t.at:], values, bytes, wide)
						continue
					}
					for x, v := range values {
						a, b := pixels(p.x0+x, x0, x1, k.dx, d.left, d.Width)
						for ; a < b; a++ {
							put(out[a*bytes+t.at:], []uint32{v}, bytes, wide)
						}
					}
				}
			}
		}
	})
}

// put writes values into out, one in so many bytes.
func put(out []byte, values []uint32, bytes int, wide bool) {
	if !wide {
		for x, v := range values {
			out[x*bytes] = byte(v)
		}
		return
	}
	for x, v := range values {
		out[x*bytes], out[x*bytes+1] = byte(v>>8), byte(v)
	}
}

// rescale takes v from the range up to from to that up to to, both at most
// 2^24-1.
func rescale(v, from, to uint32) uint32 {
	if from == to {
		return v
	}
	hi, lo := bits.Mul64(uint64(v), uint64(to))
	q, _ := bits.Div64(hi, lo+uint64(from)/2, uint64(from))
	return uint32(q)
}

// finish turns the YCbCr of the sYCC space into RGB.
func (d *decoder) finish() {
	if !d.file.ycc {
		return
	}
	bytes, wide := len(d.channels)*d.SampleBytes(), d.Depth > 8
	top, half := float32(uint32(1)<<d.Depth-1), float32(uint32(1)<<(d.Depth-1))
	d.each(d.Height, func(y int) {
		row := d.pix[y*d.Width*bytes:][:d.Width*bytes]
		for ; len(row) > 0; row = row[bytes:] {
			var v [3]float32
			for i := range v {
				if wide {
					v[i] = float32(uint32(row[2*i])<<8 | uint32(row[2*i+1]))
				} else {
					v[i] = float32(row[i])
				}
			}
			cb, cr := v[1]-half, v[2]-half
			v = [3]float32{v[0] + 1.402*cr, v[0] - 0.344136*cb - 0.714136*cr, v[0] + 1.772*cb}
			for i, f := range v {
				u := uint32(max(0, min(f+0.5, top)))
				if wide {
					row[2*i], row[2*i+1] = byte(u>>8), byte(u)
				} else {
					row[i] = byte(u)
				}
			}
		}
	})
}
