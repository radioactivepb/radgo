package outlinetext

import (
	"math"
	"math/bits"
	"slices"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Letters in pieces. A printer driver may cut every filled letter into
// several polygons (bands between two heights, and the pieces left and
// right of a counter), each rounded to its own coordinate grid. No piece
// has the letter's counter as a ring, the edges two pieces share need not
// have the same end points, and the pieces can overlap or leave a hairline
// between them. So nothing about the letter's shape can be told from the
// rings: "D" has no counter and "O" none, and they were read as "U" and
// "C". The shape of a cluster of several polygons is therefore taken from
// a fine raster of all of them together, with the hairlines closed.

// asmGrid is the raster size, along the longer side, of an assembled
// shape. Closing by one pixel fills gaps of up to two, 1/36 of the longer
// side; the openings of "C", "S", "G", "e" and "a" are 3 times as wide or
// more.
const asmGrid = 72

// maxClosing is the most pixels hairlines are closed by, for letters so
// small that a step of the driver's grid (Options.TouchEps) is wider than
// two pixels: it fills 1/12 of the longer side.
const maxClosing = 3

// shape is what a cluster of several polygons looks like put together.
type shape struct {
	holes    int     // counters
	solidity float64 // area over convex hull area
	fill     float64 // share of the bounding box covered
	circle   bool    // a ring of even width, round outside and inside
}

// pieces returns the number of polygons in the cluster, not counting those
// that only cut a hole in another.
func (c *framed) pieces() int { return max(len(c.ends), 1) }

// fillInto draws the cluster: each polygon, with those that cut holes in
// it, by the even-odd rule, and what any of them covers is ink, so pieces
// that overlap leave no gap.
func (c *framed) fillInto(b *bitmap) {
	var edges []edge
	var sc fillScratch
	if c.pieces() == 1 {
		b.fillEdges(appendEdges(edges, c.rings), &sc, true)
		return
	}
	i := 0
	for _, e := range c.ends {
		edges = appendEdges(edges[:0], c.rings[i:e])
		b.fillEdges(edges, &sc, true)
		i = e
	}
}

// assembled returns the cluster's shape, computing it once.
func (c *framed) assembled() shape {
	if !c.asmDone {
		c.asm = assemble(c)
		c.asmDone = true
	}
	return c.asm
}

func assemble(c *framed) shape {
	w, h := c.w(), c.h()
	px := math.Max(w, h) / asmGrid
	if !(px > 0) || math.IsInf(px, 0) || !(w > 0 && h > 0) {
		return shape{solidity: 1, fill: 1}
	}
	closing := 1
	if n := math.Ceil(c.seam / (2 * px)); n > 1 {
		closing = int(min(n, maxClosing))
	}
	const pad = maxClosing + 2 // paper all round, wider than the closing's reach
	b := newBitmap(c.x0-pad*px, c.y0-pad*px, c.x1+pad*px, c.y1+pad*px, px)
	c.fillInto(b)
	ink := b
	for range closing {
		ink = ink.dilate()
	}
	for range closing {
		ink = ink.erode()
	}
	n := ink.count()
	s := shape{fill: min(1, float64(n)*px*px/(w*h)), solidity: 1}
	if hull := inkHull(ink); hull > 0 {
		s.solidity = min(1, float64(n)/hull)
	}
	short := math.Min(w, h) / px
	holes := ink.counters(max(3, int(minSeamHole*short*short)))
	s.holes = len(holes)
	if s.holes == 1 {
		// "O" is taller than wide in every typeface tried, and its counter
		// more so, since the sides are the heavier strokes.
		in := holes[0]
		iw, ih := float64(in.i1-in.i0+1), float64(in.j1-in.j0+1)
		s.circle = math.Abs(w/h-1) < 0.03 && math.Abs(iw-ih) <= max(1, 0.04*ih)
	}
	return s
}

// circular reports whether a template is itself a circle inside and out,
// as the "O" of some geometric typefaces is. In such a face a circle is a
// letter.
func circular(t *template) bool {
	return assemble(&framed{rings: t.rings, x0: t.minX, y0: t.minY, x1: t.maxX, y1: t.maxY}).circle
}

// erode returns the bitmap with every pixel cleared that has a clear
// pixel, or the bitmap's edge, among its 8 neighbours.
func (b *bitmap) erode() *bitmap {
	d := *b
	d.blank()
	for j := 1; j < b.h-1; j++ {
		row := d.row(j)
		for k := range row {
			all := ^uint64(0)
			for y := j - 1; y <= j+1; y++ {
				r := b.row(y)
				left, right := beside(r, k)
				all &= left & r[k] & right
			}
			row[k] = all
		}
	}
	return &d
}

// counters returns the extents of the patches of paper of at least minArea
// pixels that the ink encloses. Paper joins along pixel sides only, so ink
// that meets at a corner encloses.
func (b *bitmap) counters(minArea int) []pixBox {
	seen := b.outer()
	var stack []int
	var out []pixBox
	free := func(i, j int) bool { return !b.has(i, j) && !seen.has(i, j) }
	see := func(i, j int) { seen.row(j)[i/64] |= 1 << (i % 64) }
	inside := ^uint64(0) >> (-b.w & 63) // of the last word of a row
	for j0 := range b.h {
		for k := range words(b.w) {
			for {
				paper := ^(b.row(j0)[k] | seen.row(j0)[k])
				if k == words(b.w)-1 {
					paper &= inside
				}
				if paper == 0 {
					break
				}
				i0 := k*64 + bits.TrailingZeros64(paper)
				area := 0
				box := pixBox{b.w, b.h, -1, -1}
				see(i0, j0)
				stack = append(stack[:0], j0*b.w+i0)
				for len(stack) > 0 {
					k := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					area++
					i, j := k%b.w, k/b.w
					box = pixBox{min(box.i0, i), min(box.j0, j), max(box.i1, i), max(box.j1, j)}
					for _, q := range [4][2]int{{i - 1, j}, {i + 1, j}, {i, j - 1}, {i, j + 1}} {
						// never outside the bitmap: what is at its edge is outer
						if free(q[0], q[1]) {
							see(q[0], q[1])
							stack = append(stack, q[1]*b.w+q[0])
						}
					}
				}
				if area >= minArea {
					out = append(out, box)
				}
			}
		}
	}
	return out
}

// outer returns the paper that is joined to the bitmap's edge.
func (b *bitmap) outer() *bitmap {
	d := *b
	d.blank()
	n := words(b.w)
	last := uint64(1) << ((b.w - 1) % 64)
	inside := last | (last - 1) // of the last word
	paper := func(j, k int) uint64 {
		p := ^b.row(j)[k]
		if k == n-1 {
			p &= inside
		}
		return p
	}
	// spread takes row j on along the paper, from the rows above and below
	// and to both sides, and reports whether that was anything new.
	spread := func(j int) (more bool) {
		row := d.row(j)
		for again := true; again; {
			again = false
			for k := range row {
				left, right := beside(row, k)
				v := left | right
				if j > 0 {
					v |= d.row(j - 1)[k]
				}
				if j < b.h-1 {
					v |= d.row(j + 1)[k]
				}
				if v = v&paper(j, k) | row[k]; v != row[k] {
					row[k], again, more = v, true, true
				}
			}
		}
		return more
	}
	for j := range b.h {
		row := d.row(j)
		if j == 0 || j == b.h-1 {
			for k := range row {
				row[k] = paper(j, k)
			}
			continue
		}
		row[0] |= paper(j, 0) & 1
		row[n-1] |= paper(j, n-1) & last
	}
	for more := true; more; {
		more = false
		for j := range b.h {
			more = spread(j) || more
		}
		for j := b.h - 1; j >= 0; j-- {
			more = spread(j) || more
		}
	}
	return &d
}

// inkHull returns the area, in pixels, of the convex hull of the ink.
func inkHull(b *bitmap) float64 {
	var pts []drawing.Point
	for j := 0; j < b.h; j++ {
		i0, i1 := -1, -1
		for k, v := range b.row(j) {
			if v == 0 {
				continue
			}
			if i0 < 0 {
				i0 = k*64 + bits.TrailingZeros64(v)
			}
			i1 = k*64 + bits.Len64(v) - 1
		}
		if i0 < 0 {
			continue
		}
		for _, x := range []float64{float64(i0), float64(i1 + 1)} {
			pts = append(pts, drawing.Point{X: x, Y: float64(j)}, drawing.Point{X: x, Y: float64(j + 1)})
		}
	}
	return hullArea(pts)
}

// maxTouchWork is the most edge pairs a toucher compares for two polygons,
// and maxTouchTotal the most work, in edges visited and pairs compared, for
// a call of Recognize: a few seconds, or more for shapes made to be slow.
// Past either, two polygons whose boxes touch are ringsUnsure.
const (
	maxTouchWork  = 1 << 16
	maxTouchTotal = 1 << 27
)

// touchPairs is the most pairs of polygons, one beside the other from left
// to right, whose boxes are compared for a call of Recognize: some ten
// seconds. Tests lower it.
var touchPairs int64 = 1 << 33

// touchStep is the work after which a toucher looks at the context again,
// some hundredths of a second. It finishes the two polygons it is at first.
const touchStep = 1 << 20

// toucher finds which polygons touch, within a limit of work for them all.
type toucher struct {
	rec  *rec
	work int // edges visited and pairs compared
	step int // work since the context was last looked at
}

// spend counts n units toward the next look at the context, and reports
// false when that finds it done.
func (t *toucher) spend(n int) bool {
	if t.step += n; t.step < touchStep {
		return true
	}
	t.step = 0
	return !t.rec.stopped()
}

// contact is how two polygons lie to each other.
type contact uint8

const (
	ringsApart  contact = iota
	ringsTouch          // edges cross or come within reach
	ringsInside         // one in the ink of the other, clear of its edges
	ringsUnsure         // boxes touch; the edges are too much work to compare
)

// rounding is how far apart edges in box b that were meant to coincide can
// be, since each polygon's coordinates were rounded by themselves.
func rounding(b [4]float64) float64 {
	return 1e-12 * max(math.Abs(b[0]), math.Abs(b[1]), math.Abs(b[2]), math.Abs(b[3]))
}

// boxInside reports whether box a lies inside box b clear of its sides.
func boxInside(a, b [4]float64) bool {
	return a[0] > b[0] && a[1] > b[1] && a[2] < b[2] && a[3] < b[3]
}

// rings tells how two polygons lie, whose boxes a and b come within eps of
// each other. Boxes alone would join letters that only lean over each
// other, such as "AV" or "7.", into one shape.
func (t *toucher) rings(p, q [][]drawing.Point, a, b [4]float64, eps float64) contact {
	if t.work >= maxTouchTotal {
		return ringsUnsure
	}
	from := t.work
	defer func() { t.step += t.work - from }()
	// only edges near both boxes can be near each other
	x0, y0 := math.Max(a[0], b[0])-eps, math.Max(a[1], b[1])-eps
	x1, y1 := math.Min(a[2], b[2])+eps, math.Min(a[3], b[3])+eps
	near := func(rings [][]drawing.Point) (es [][2]drawing.Point) {
		for _, r := range rings {
			t.work += len(r) + 1 // an empty ring takes time too
			for i, s := range r {
				e := r[(i+1)%len(r)]
				if math.Max(s.X, e.X) >= x0 && math.Min(s.X, e.X) <= x1 &&
					math.Max(s.Y, e.Y) >= y0 && math.Min(s.Y, e.Y) <= y1 {
					es = append(es, [2]drawing.Point{s, e})
				}
			}
		}
		return es
	}
	ep, eq := near(p), near(q)
	if tooManyPairs(len(ep), len(eq)) {
		return ringsUnsure
	}
	t.work += len(ep) * len(eq)
	for _, e := range ep {
		for _, f := range eq {
			if segsWithin(e, f, eps) {
				return ringsTouch
			}
		}
	}
	inside := func(p, q [][]drawing.Point) bool {
		k := slices.IndexFunc(p, func(r []drawing.Point) bool { return len(r) > 0 })
		if k < 0 {
			return false
		}
		in := false
		for _, r := range q {
			t.work += len(r) + 1
			if inRing(p[k][0], r) {
				in = !in
			}
		}
		return in
	}
	if inside(p, q) || inside(q, p) {
		return ringsInside
	}
	return ringsApart
}

// tooManyPairs reports whether n times m is more than maxTouchWork. It
// divides: the product of two large polygons overflows a 32-bit int.
func tooManyPairs(n, m int) bool { return m > 0 && n > maxTouchWork/m }

// segsWithin reports whether two segments cross or come within eps.
func segsWithin(e, f [2]drawing.Point, eps float64) bool {
	if math.Max(e[0].X, e[1].X)+eps < math.Min(f[0].X, f[1].X) || math.Max(f[0].X, f[1].X)+eps < math.Min(e[0].X, e[1].X) ||
		math.Max(e[0].Y, e[1].Y)+eps < math.Min(f[0].Y, f[1].Y) || math.Max(f[0].Y, f[1].Y)+eps < math.Min(e[0].Y, e[1].Y) {
		return false
	}
	side := func(a, b, c drawing.Point) float64 { return (b.X-a.X)*(c.Y-a.Y) - (b.Y-a.Y)*(c.X-a.X) }
	if side(e[0], e[1], f[0])*side(e[0], e[1], f[1]) < 0 && side(f[0], f[1], e[0])*side(f[0], f[1], e[1]) < 0 {
		return true
	}
	dist := func(p, a, b drawing.Point) float64 {
		dx, dy := b.X-a.X, b.Y-a.Y
		t := 0.0
		if l := dx*dx + dy*dy; l > 0 {
			t = math.Max(0, math.Min(1, ((p.X-a.X)*dx+(p.Y-a.Y)*dy)/l))
		}
		return math.Hypot(p.X-a.X-t*dx, p.Y-a.Y-t*dy)
	}
	return dist(e[0], f[0], f[1]) <= eps || dist(e[1], f[0], f[1]) <= eps ||
		dist(f[0], e[0], e[1]) <= eps || dist(f[1], e[0], e[1]) <= eps
}
