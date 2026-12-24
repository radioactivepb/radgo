package outlinetext

import (
	"cmp"
	"math"
	"slices"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// bitmap is a small binary raster. Pixel (i, j) covers
// [x0+i*px, x0+(i+1)*px) × [y0+j*px, y0+(j+1)*px), sampled at its centre.
type bitmap struct {
	w, h   int
	x0, y0 float64
	px     float64
	bits   []bool
}

func newBitmap(x0, y0, x1, y1, px float64) *bitmap {
	b := windowBitmap(x0, y0, x1, y1, px)
	b.bits = make([]bool, b.w*b.h)
	return &b
}

// maxWindow is the largest width or height, in pixels, of a window.
const maxWindow = 512

// windowBitmap is newBitmap's geometry without the pixels. The size is
// clamped to 1..maxWindow pixels a side before it is converted to int, so
// extreme or non-finite input (an overflowed span, a zero or NaN px) gives
// a small window instead of a negative size: converting an out-of-range
// float to int is implementation-defined in Go.
func windowBitmap(x0, y0, x1, y1, px float64) bitmap {
	w := windowSide((x1 - x0) / px)
	h := windowSide((y1 - y0) / px)
	return bitmap{w: w, h: h, x0: x0, y0: y0, px: px}
}

// windowSide returns ceil(n)+1 clamped to 1..maxWindow; NaN gives 1.
func windowSide(n float64) int {
	f := math.Ceil(n) + 1
	if !(f >= 1) {
		return 1
	}
	if f > maxWindow {
		return maxWindow
	}
	return int(f)
}

// fill rasterises closed polygons (each a ring of points). With evenOdd false
// the nonzero winding rule is used. Pixels are OR'ed into the bitmap.
func (b *bitmap) fill(rings [][]drawing.Point, evenOdd bool) {
	var edges []edge
	for _, r := range rings {
		n := len(r)
		for i := 0; i < n; i++ {
			edges = appendEdge(edges, r[i], r[(i+1)%n])
		}
	}
	b.fillEdges(edges, nil, evenOdd)
}

// edge is a non-horizontal polygon edge with y0 < y1; dir is +1 when the
// ring runs upwards along it.
type edge struct {
	x0, y0, x1, y1 float64
	dir            int
}

type cross struct {
	x   float64
	dir int
}

func appendEdge(edges []edge, p, q drawing.Point) []edge {
	if p.Y == q.Y {
		return edges
	}
	d := 1
	if p.Y > q.Y {
		p, q = q, p
		d = -1
	}
	return append(edges, edge{p.X, p.Y, q.X, q.Y, d})
}

// pixBox is the inclusive pixel range a fill set: columns i0..i1, rows
// j0..j1. It is empty when j1 < j0.
type pixBox struct{ i0, j0, i1, j1 int }

func (p pixBox) empty() bool { return p.j1 < p.j0 }

// crossX returns the x at which e crosses the line at height y, which
// lies in [e.y0, e.y1). It is never NaN, so the crossings of a row sort
// and convert to columns the same way everywhere: where the usual
// interpolation overflows (an endpoint far out or infinite) it
// interpolates without the difference, and a crossing that is still
// undefined (a NaN endpoint) counts as lying left of every pixel.
func (e edge) crossX(y float64) float64 {
	t := (y - e.y0) / (e.y1 - e.y0)
	var x float64
	switch d := e.x1 - e.x0; {
	case !math.IsInf(d, 0) && !math.IsNaN(d):
		x = e.x0 + t*d
	case e.x0 == e.x1:
		x = e.x0
	default:
		x = e.x0*(1-t) + e.x1*t
		if math.IsNaN(x) {
			// an infinite endpoint times a zero weight: the crossing is
			// at the nearer endpoint
			x = e.x0
			if t >= 0.5 {
				x = e.x1
			}
		}
	}
	if math.IsNaN(x) {
		return math.Inf(-1)
	}
	return x
}

// col returns the first column whose pixel centre lies at or right of x,
// clamped to 0..b.w (b.w: none). The index is computed and clamped in
// float before it is converted to int: converting a NaN, infinite or
// out-of-range float to int is implementation-defined in Go, and gave
// columns that were wrong or out of range (#86). b must be ok.
func (b *bitmap) col(x float64) int {
	f := math.Ceil((x-b.x0)/b.px - 0.5)
	if !(f > 0) {
		return 0
	}
	if f >= float64(b.w) {
		return b.w
	}
	return int(f)
}

// rowY is the y of the centres of pixel row j.
func (b *bitmap) rowY(j int) float64 { return b.y0 + (float64(j)+0.5)*b.px }

// rows returns the rows j0..j1 whose centre y lies in [e.y0, e.y1), the
// same test a row-by-row scan makes, clamped to the bitmap.
func (b *bitmap) rows(e edge) (int, int) {
	f0 := math.Ceil((e.y0-b.y0)/b.px - 0.5)
	f1 := math.Ceil((e.y1-b.y0)/b.px-0.5) - 1
	if !(f0 <= float64(b.h)) || !(f1 >= -1) || f1 < f0-1 {
		return 0, -1
	}
	j0, j1 := int(max(f0, 0)), int(min(f1, float64(b.h-1)))
	// the estimate can be one row off through rounding; settle it with
	// the exact test
	for j0 > 0 && b.rowY(j0-1) >= e.y0 {
		j0--
	}
	for j0 < b.h && b.rowY(j0) < e.y0 {
		j0++
	}
	for j1 < b.h-1 && b.rowY(j1+1) < e.y1 {
		j1++
	}
	for j1 >= 0 && b.rowY(j1) >= e.y1 {
		j1--
	}
	return j0, j1
}

// fillScratch holds buffers reused between fills.
type fillScratch struct {
	start []int // per row: index of its first crossing in xs; len h+1
	xs    []cross
	span  [][2]int
}

// ok reports whether b's geometry is usable: a finite origin and a
// finite, positive pixel size. Nothing is drawn into a window that is
// not ok (NaN geometry from overflowed sizes, #86).
func (b *bitmap) ok() bool {
	return b.px > 0 && !math.IsInf(b.px, 0) && !math.IsInf(b.x0, 0) && !math.IsNaN(b.x0) &&
		!math.IsInf(b.y0, 0) && !math.IsNaN(b.y0)
}

// fillEdges rasterises edges like fill and returns the box of pixels set.
// Each edge's crossings are put straight into the rows it spans, so the
// cost follows the number of crossings, not rows × edges. sc may be nil.
func (b *bitmap) fillEdges(edges []edge, sc *fillScratch, evenOdd bool) pixBox {
	box := pixBox{b.w, b.h, -1, -1}
	if len(edges) == 0 || !b.ok() {
		return box
	}
	if sc == nil {
		sc = &fillScratch{}
	}
	if cap(sc.start) < b.h+1 {
		sc.start = make([]int, b.h+1)
	}
	start := sc.start[:b.h+1]
	clear(start)
	sc.span = sc.span[:0]
	total := 0
	for _, e := range edges {
		j0, j1 := b.rows(e)
		sc.span = append(sc.span, [2]int{j0, j1})
		for j := j0; j <= j1; j++ {
			start[j+1]++
		}
		total += max(j1-j0+1, 0)
	}
	if total == 0 {
		return box
	}
	for j := 1; j <= b.h; j++ {
		start[j] += start[j-1]
	}
	if cap(sc.xs) < total {
		sc.xs = make([]cross, total)
	}
	xs := sc.xs[:total]
	// start[j] is used as row j's write cursor, then restored
	for k, e := range edges {
		for j := sc.span[k][0]; j <= sc.span[k][1]; j++ {
			xs[start[j]] = cross{e.crossX(b.rowY(j)), e.dir}
			start[j]++
		}
	}
	for j := b.h; j > 0; j-- {
		start[j] = start[j-1]
	}
	start[0] = 0
	for j := 0; j < b.h; j++ {
		row := xs[start[j]:start[j+1]]
		if len(row) < 2 {
			continue
		}
		// insertion sort: a letter's row has few crossings, and the order
		// of equal x values does not matter (the span between them is empty)
		if len(row) > 64 {
			slices.SortFunc(row, func(a, b cross) int { return cmp.Compare(a.x, b.x) })
		}
		for k := 1; k < len(row); k++ {
			for m := k; m > 0 && row[m].x < row[m-1].x; m-- {
				row[m], row[m-1] = row[m-1], row[m]
			}
		}
		wind := 0
		bits := b.bits[j*b.w : (j+1)*b.w]
		for k := 0; k < len(row)-1; k++ {
			if evenOdd {
				wind ^= 1
			} else {
				wind += row[k].dir
			}
			if wind == 0 {
				continue
			}
			// pixels whose centres lie in [row[k].x, row[k+1].x)
			i0, i1 := b.col(row[k].x), b.col(row[k+1].x)
			if i0 >= i1 {
				continue
			}
			for i := i0; i < i1; i++ {
				bits[i] = true
			}
			box.i0, box.i1 = min(box.i0, i0), max(box.i1, i1-1)
			box.j0, box.j1 = min(box.j0, j), max(box.j1, j)
		}
	}
	return box
}

// windRaster holds the nonzero winding number of each pixel in box, row
// by row; pixels outside box have winding 0.
type windRaster struct {
	box  pixBox
	wind []int32
}

// windEdges computes the winding number at every pixel centre for closed
// rings given as edges. A pixel is inside under the nonzero rule exactly
// where fillEdges(edges, nil, false) would set it: a crossing at x adds
// its direction to the pixels from ceil((x-x0)/px-0.5) on, the same
// index fillEdges starts a span at.
func (b *bitmap) windEdges(edges []edge) *windRaster {
	out := &windRaster{box: pixBox{b.w, b.h, -1, -1}}
	if !b.ok() {
		return out
	}
	type hit struct{ j, i, dir int }
	var hits []hit
	for _, e := range edges {
		j0, j1 := b.rows(e)
		for j := j0; j <= j1; j++ {
			i := b.col(e.crossX(b.rowY(j)))
			if i >= b.w {
				// affects no pixel, but the winding left of it runs to the
				// window's edge
				out.box.i1 = b.w - 1
				continue
			}
			hits = append(hits, hit{j, i, e.dir})
			out.box.i0, out.box.i1 = min(out.box.i0, i), max(out.box.i1, i)
			out.box.j0, out.box.j1 = min(out.box.j0, j), max(out.box.j1, j)
		}
	}
	if out.box.empty() {
		return out
	}
	// a row's directions sum to zero, so the winding is 0 again from its
	// last crossing on
	bw := out.box.i1 - out.box.i0 + 1
	out.wind = make([]int32, bw*(out.box.j1-out.box.j0+1))
	for _, h := range hits {
		out.wind[(h.j-out.box.j0)*bw+h.i-out.box.i0] += int32(h.dir)
	}
	for j := 0; j <= out.box.j1-out.box.j0; j++ {
		row := out.wind[j*bw : (j+1)*bw]
		for i := 1; i < bw; i++ {
			row[i] += row[i-1]
		}
	}
	return out
}

func (b *bitmap) count() int {
	n := 0
	for _, v := range b.bits {
		if v {
			n++
		}
	}
	return n
}

// dilate returns the bitmap grown by one pixel (3×3).
func (b *bitmap) dilate() *bitmap {
	d := *b
	d.bits = make([]bool, len(b.bits))
	for j := 0; j < b.h; j++ {
		for i := 0; i < b.w; i++ {
			if !b.bits[j*b.w+i] {
				continue
			}
			for dj := -1; dj <= 1; dj++ {
				for di := -1; di <= 1; di++ {
					x, y := i+di, j+dj
					if x >= 0 && y >= 0 && x < b.w && y < b.h {
						d.bits[y*b.w+x] = true
					}
				}
			}
		}
	}
	return &d
}

// tolerantScore is a symmetric shape similarity that forgives one pixel of
// misalignment: the share of each shape's pixels lying within one pixel of
// the other shape, combined with plain overlap.
func tolerantScore(a, b *bitmap) float64 {
	return tolerantAbove(a, b, math.Inf(-1), false)
}

// tolerantAbove is tolerantScore, except that it returns 0 early when the
// score cannot exceed floor (or reach it, when strict is false). With ra
// and rb at most 1 the score is at most 0.5 + 0.5*overlap, and the overlap
// comes from a first pass that needs no neighbourhood tests.
func tolerantAbove(a, b *bitmap, floor float64, strict bool) float64 {
	na, nb, in, un := 0, 0, 0, 0
	for k, v := range a.bits {
		w := b.bits[k]
		if v {
			na++
		}
		if w {
			nb++
		}
		if v && w {
			in++
		}
		if v || w {
			un++
		}
	}
	if na == 0 || nb == 0 {
		return 0
	}
	ov := 0.0
	if un > 0 {
		ov = float64(in) / float64(un)
	}
	if ub := 0.5 + 0.5*ov; ub < floor || (strict && ub == floor) {
		return 0
	}
	ma, mb := 0, 0
	for k, v := range a.bits {
		if v && nearSet(b, k) {
			ma++
		}
		if b.bits[k] && nearSet(a, k) {
			mb++
		}
	}
	ra, rb := float64(ma)/float64(na), float64(mb)/float64(nb)
	return 0.5*(ra*rb) + 0.5*ov
}

// nearSet reports whether pixel k of b or one of its 8 neighbours is set,
// which is pixel k of b.dilate().
func nearSet(b *bitmap, k int) bool {
	i, j := k%b.w, k/b.w
	for y := max(j-1, 0); y <= min(j+1, b.h-1); y++ {
		for x := max(i-1, 0); x <= min(i+1, b.w-1); x++ {
			if b.bits[y*b.w+x] {
				return true
			}
		}
	}
	return false
}
