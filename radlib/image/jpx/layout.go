package jpx

import "math"

// How a tile is divided, T.800 B.3 to B.7: into components, resolutions,
// sub-bands, precincts and code-blocks.

type tileComp struct {
	*coding
	x0, y0, x1, y1 int
	res            []resolution
}

type resolution struct {
	x0, y0, x1, y1 int
	bands          []subBand
	own            [3]subBand // what bands is made of
	px, py         int        // the sides of a precinct are 1<<px and 1<<py
	i0, j0, cols   int        // the first precinct, and how many are in a row
	precincts      []precinct
}

type subBand struct {
	orient         int // 0 LL, 1 HL, 2 LH, 3 HH
	x0, y0, x1, y1 int
	planes         int     // bit-planes
	step           float32 // the size of a step; 1 for the reversible filter
}

type precinct struct {
	x, y  int64          // where it starts on the reference grid
	bands []bandPrecinct // nil until a packet has data for it
	layer int32          // the next one
}

type bandPrecinct struct {
	cols, rows int
	blocks     []codeBlock
	inclusion  tagTree
	zeros      tagTree
}

// codeBlock is a code-block, B.7, in the coordinates of its sub-band.
type codeBlock struct {
	x0, y0, x1, y1 int32
	passes         int32
	zeroPlanes     uint8
	lblock         uint8
	included       bool
	segments       []segment
}

// segment is a piece of data that is terminated by itself.
type segment struct {
	data         []byte
	passes, room int32 // so many it has, and so many more it takes
	cut          bool  // a part of its data is missing
}

// About how many bytes the parts of a tile take, and how many steps it takes
// to lay them out.
const (
	resolutionBytes = 144 + 3*64
	precinctBytes   = 48
	bandBytes       = 192
	blockBytes      = 88
	segmentBytes    = 48
	resolutionSteps = 128
	precinctSteps   = 4
	bandPartSteps   = 32
	blockSteps      = 16
	packetSteps     = 8 // also for each block that a packet may have
	packetBytes     = 24
	sampleBytes     = 4 // while a tile-component is decoded
	sampleSteps     = 6
	maxPasses       = 3*maxPlanes - 2
	maxPlanes       = 31
)

func ceilDiv(a, b int) int   { return -floorDiv(-a, b) }
func floorDiv(a, b int) int  { q := a / b; return q - b2i(a%b != 0 && (a < 0) != (b < 0)) }
func ceilShift(a, n int) int { return -(-a >> n) }

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// scratch is memory for the parts of a tile, which the next one takes over: a
// short file can have tens of thousands of tiles.
type scratch[T any] struct{ buf []T }

// take returns n zero values.
func (s *scratch[T]) take(n int) []T {
	if cap(s.buf)-len(s.buf) < n {
		s.buf = make([]T, 0, max(n, min(2*cap(s.buf), keep)))
	}
	k := len(s.buf)
	s.buf = s.buf[:k+n]
	return s.buf[k : k+n : k+n]
}

// release ends the use of what was taken.
func (s *scratch[T]) release() { s.buf = reuse(s.buf) }

// reuse empties s for the next tile, or gives nil if it is large.
func reuse[T any](s []T) []T {
	if cap(s) > keep {
		return nil
	}
	clear(s[:cap(s)]) // what it points to can go
	return s[:0]
}

// keep is how many values stay for the next tile at most.
const keep = 1 << 13

// foresee refuses a picture whose tiles take more steps only to lay them out
// than there may be, before any is.
func (d *decoder) foresee() {
	steps := d.work
	for _, t := range d.tiles {
		for i := range t.codings {
			c := &t.codings[i]
			if len(c.steps) == 0 || c.ppx == nil {
				break // layOut ends there
			}
			steps += resolutionSteps * int64(c.levels+1)
			if !c.fits() {
				break
			}
		}
	}
	if steps > d.workMax {
		tooLarge("it takes too long to decode")
	}
}

// fits reports whether layOut comes to the end of a component with c.
func (c *coding) fits() bool {
	for r := 1; r <= c.levels; r++ {
		if c.ppx[r] == 0 || c.ppy[r] == 0 {
			return false
		}
	}
	return c.quant == 1 || len(c.steps) > 3*c.levels
}

// layOut works out the resolutions, sub-bands and precincts of a tile.
func (d *decoder) layOut(t *tile) {
	t.comps = d.tileComps.take(len(d.comps))
	for i := range t.comps {
		c := &t.comps[i]
		c.coding = &t.codings[i]
		co := d.comps[i]
		if len(c.steps) == 0 || c.ppx == nil {
			fail("the header is not whole")
		}
		c.x0, c.y0, c.x1, c.y1 = ceilDiv(t.x0, co.dx), ceilDiv(t.y0, co.dy), ceilDiv(t.x1, co.dx), ceilDiv(t.y1, co.dy)
		d.spend(resolutionSteps * int64(c.levels+1))
		d.hold(resolutionBytes * int64(c.levels+1))
		c.res = d.resolutions.take(c.levels + 1)
		for r := range c.res {
			n := c.levels - r
			res := &c.res[r]
			*res = resolution{x0: ceilShift(c.x0, n), y0: ceilShift(c.y0, n), x1: ceilShift(c.x1, n), y1: ceilShift(c.y1, n), px: c.ppx[r], py: c.ppy[r]}
			if r == 0 {
				res.own[0] = band(c, co, 0, n, r)
				res.bands = res.own[:1]
			} else {
				if res.px == 0 || res.py == 0 {
					fail("a precinct is too small")
				}
				res.own = [3]subBand{band(c, co, 1, n+1, r), band(c, co, 2, n+1, r), band(c, co, 3, n+1, r)}
				res.bands = res.own[:]
			}
			if res.x1 == res.x0 || res.y1 == res.y0 {
				continue // it has no precincts
			}
			i0, i1 := res.x0>>res.px, ceilShift(res.x1, res.px)
			j0, j1 := res.y0>>res.py, ceilShift(res.y1, res.py)
			res.i0, res.j0, res.cols = i0, j0, i1-i0
			all := int64(i1-i0) * int64(j1-j0)
			d.spend(precinctSteps * all)
			d.hold(precinctBytes * all)
			res.precincts = d.precincts.take(int(all))[:0]
			for j := j0; j < j1; j++ {
				y := max(int64(t.y0), int64(j)<<(res.py+n)*int64(co.dy))
				for i := i0; i < i1; i++ {
					res.precincts = append(res.precincts, precinct{x: max(int64(t.x0), int64(i)<<(res.px+n)*int64(co.dx)), y: y})
				}
			}
		}
	}
}

// band works out a sub-band, B.5, and its steps, E.1. nb is its level.
func band(c *tileComp, co component, orient, nb, r int) subBand {
	b := subBand{orient: orient, step: 1}
	at := func(v, high int) int {
		if nb == 0 {
			return v
		}
		return int(-(-(int64(v) - int64(high)<<(nb-1)) >> nb))
	}
	hx, hy := orient&1, orient>>1
	b.x0, b.x1, b.y0, b.y1 = at(c.x0, hx), at(c.x1, hx), at(c.y0, hy), at(c.y1, hy)
	k := 0
	if r > 0 {
		k = 3*(r-1) + orient
	}
	var exp, mant int
	if c.quant == 1 { // derived from the first
		exp, mant = c.steps[0]>>11, c.steps[0]&2047
		if r > 0 {
			exp -= r - 1
		}
	} else {
		if k >= len(c.steps) {
			fail("steps are missing")
		}
		exp, mant = c.steps[k]>>11, c.steps[k]&2047
	}
	b.planes = c.guard + exp - 1
	if !c.reversible {
		b.step = float32(math.Ldexp(1+float64(mant)/2048, co.depth+hx+hy-exp))
	}
	return b
}

// blocks makes the code-blocks of precinct k of res, once they are needed.
func (d *decoder) blocks(c *tileComp, res *resolution, k int) {
	p := &res.precincts[k]
	i, j := res.i0+k%res.cols, res.j0+k/res.cols
	d.spend(bandPartSteps * int64(len(res.bands)))
	d.hold(bandBytes * int64(len(res.bands)))
	p.bands = make([]bandPrecinct, len(res.bands))
	high := b2i(len(res.bands) > 1) // these are half as large in their bands
	px, py := res.px-high, res.py-high
	for n := range res.bands {
		b, out := &res.bands[n], &p.bands[n]
		x0, x1 := max(b.x0, i<<px), min(b.x1, (i+1)<<px)
		y0, y1 := max(b.y0, j<<py), min(b.y1, (j+1)<<py)
		if x0 >= x1 || y0 >= y1 {
			continue
		}
		cw, ch := min(c.cbw, px), min(c.cbh, py)
		u0, u1 := x0>>cw, ceilShift(x1, cw)
		v0, v1 := y0>>ch, ceilShift(y1, ch)
		out.cols, out.rows = u1-u0, v1-v0
		all := int64(out.cols) * int64(out.rows)
		d.spend(blockSteps * all)
		d.hold(blockBytes * all)
		out.blocks = make([]codeBlock, 0, all)
		for v := v0; v < v1; v++ {
			for u := u0; u < u1; u++ {
				out.blocks = append(out.blocks, codeBlock{
					x0: int32(max(x0, u<<cw)), y0: int32(max(y0, v<<ch)),
					x1: int32(min(x1, (u+1)<<cw)), y1: int32(min(y1, (v+1)<<ch)),
				})
			}
		}
		out.inclusion, out.zeros = newTagTree(out.cols, out.rows), newTagTree(out.cols, out.rows)
	}
}
