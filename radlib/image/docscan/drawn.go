package docscan

import (
	"image"
	"math"
	"slices"
)

// A long line drawn on the paper (a border, a wall, the rule above a title
// block) is as dark a step as the paper's edge, and brightPage, which sees
// only a few pixels beside each side, can end the sheet there. This file
// tells such a side by what lies past it: more paper, with drawing on it.

// lineSide is the longest side, in pixels, of the reduced copy that
// drawnSides works on, whatever the size of the photo.
const lineSide = 640

// In pixels of that copy: levels are compared from lineOff on either side of
// a side, past the widest line that closeInk takes away and its smoothing.
// Strokes are followed from the side to strokeOut, past a gap between two
// sheets that is closed away like a line, and marks are looked for from there
// to markOut. bandWide is how wide a dark band darkBand looks for.
const lineOff, strokeOut, markOut, bandWide = 5, 8, 40, 8

const (
	// strokeStep is how many levels darker than the paper a stroke is at
	// least.
	strokeStep = 12
	// bandSharp is how much of the step on its inner side a drawn line has
	// on its outer one at least: measured were 0.72 to 0.92 on lines and 0
	// to 0.27 on shadows. bandSome is the same for a single place, where
	// there is more noise.
	bandSharp, bandSome = 0.6, 0.4
)

// drawnSides reports whether a side of q, a sheet outline in g, is a line of
// the drawing. All of this must hold for the side:
//
//   - it is not along the photo's edge;
//   - past it, it is as light as inside;
//   - the dark band along it is a line and no shadow (darkBand), and no gap
//     to another sheet, which would end at a true corner of both;
//   - strokes as dark as the ink inside run on past it, or there is such ink
//     farther out and no side has anything darker than paper past it, as in
//     a scan.
//
// A light desk with joints or pens on it fails one of these.
func drawnSides(g *image.Gray, q [4]Point) bool {
	f := max(1, (max(g.Rect.Dx(), g.Rect.Dy())+lineSide-1)/lineSide)
	small := downscale(g, f)
	if min(small.Rect.Dx(), small.Rect.Dy()) < 32 {
		return false
	}
	v := closeInk(small)
	r := q // in the reduced copy
	for i := range r {
		r[i] = Point{r[i].X / float64(f), r[i].Y / float64(f)}
	}
	var sides [4]side
	for i := range sides {
		var ok bool
		if sides[i], ok = sideOf(r, i); !ok {
			return false
		}
	}
	faint := inkInside(small, v, sides)
	cut := nearFrame(g.Rect.Dx(), g.Rect.Dy(), q)

	// light: paper past the side. band: a sharp band along it. gap: one that
	// may lie between two sheets. edge: no line of the drawing by itself.
	var light, stroked, marked, band, gap, edge [4]bool
	scan := true
	for i, sd := range sides {
		if cut[i] {
			continue
		}
		even, seen := evenPast(v, sd)
		if !seen {
			continue
		}
		light[i] = even
		if even {
			stroked[i], marked[i] = inkPast(small, v, sd, faint)
		} else {
			scan = false
		}
		full, _ := sideOf(q, i)
		band[i], gap[i] = darkBand(g, full, f)
		edge[i] = !light[i] || !band[i]
	}
	scan = scan && marked != [4]bool{}
	for i := range 4 {
		if gap[i] && edge[(i+1)%4] && edge[(i+3)%4] {
			continue
		}
		if light[i] && band[i] && (scan || stroked[i]) {
			return true
		}
	}
	return false
}

// nearFrame tells the sides of q that have both ends within 0.5% of the
// longer side of the w×h photo from the same edge of it, or outside it.
func nearFrame(w, h int, q [4]Point) (near [4]bool) {
	m := 0.005 * float64(max(w, h))
	for i := range near {
		a, b := q[i], q[(i+1)%4]
		near[i] = math.Max(a.X, b.X) < m || math.Max(a.Y, b.Y) < m ||
			math.Min(a.X, b.X) > float64(w)-m || math.Min(a.Y, b.Y) > float64(h)-m
	}
	return near
}

// inkAt returns the level of the paper at p, from v, which is small with its
// ink closed away, and how much darker than that small is there. ok is false
// outside the image.
func inkAt(small, v *image.Gray, p Point) (paper, ink float64, ok bool) {
	x, y := int(math.Floor(p.X)), int(math.Floor(p.Y))
	if x < 0 || y < 0 || x >= v.Rect.Dx() || y >= v.Rect.Dy() {
		return 0, 0, false
	}
	k := y*v.Stride + x
	return float64(v.Pix[k]), float64(v.Pix[k]) - float64(small.Pix[y*small.Stride+x]), true
}

// inkInside returns half the usual darkness of the ink within the sides, or
// strokeStep if that is more. Ink past a sheet that is no fainter is drawing;
// the joints of a floor or a table are fainter.
func inkInside(small, v *image.Gray, sides [4]side) float64 {
	var hist [256]int
	n := 0
	for y := range v.Rect.Dy() {
		for x := range v.Rect.Dx() {
			p, in := Point{float64(x), float64(y)}, true
			for _, sd := range sides {
				in = in && (p.X-sd.a.X)*sd.nx+(p.Y-sd.a.Y)*sd.ny > lineOff
			}
			if _, ink, _ := inkAt(small, v, p); in && ink >= strokeStep {
				hist[int(ink)]++
				n++
			}
		}
	}
	half := n / 2
	for ink, c := range hist {
		if half -= c; n > 0 && half < 0 {
			return math.Max(strokeStep, float64(ink)/2)
		}
	}
	return strokeStep
}

// evenPast reports whether it is as light past sd as inside for most of its
// length. seen is false when hardly anything past it is in the image.
func evenPast(v *image.Gray, sd side) (even, seen bool) {
	const samples = 60
	light, n := 0, 0
	for k := range samples {
		p := sd.at(0.03 + 0.94*float64(k)/(samples-1))
		in, out, ok := 0.0, 0.0, false
		for d := range 5 {
			d := float64(lineOff + d)
			if l, _, in2 := inkAt(v, v, sd.in(p, d)); in2 {
				in = math.Max(in, l)
			}
			if l, _, in2 := inkAt(v, v, sd.in(p, -d)); in2 {
				out, ok = math.Max(out, l), true
			}
		}
		if ok {
			n++
			if in-out < edgeMinStep {
				light++
			}
		}
	}
	return 2*light > n, n > samples/4
}

// inkPast looks for ink past sd: strokes is whether three or more run up to
// it from outside, marks whether there is some farther out. faint is how much
// darker than the paper it must be.
func inkPast(small, v *image.Gray, sd side, faint float64) (strokes, marks bool) {
	n, far, last := 0, 0, math.Inf(-1)
	for t := 0.03 * sd.length; t < 0.97*sd.length; t++ {
		p := sd.at(t / sd.length)
		least, sum := math.Inf(1), 0.0
		for d := 2; d <= strokeOut; d++ {
			most := 0.0
			for e := -1.0; e <= 1; e++ {
				o := sd.in(p, -float64(d))
				_, ink, _ := inkAt(small, v, Point{o.X + e*sd.ux, o.Y + e*sd.uy})
				most = math.Max(most, ink)
			}
			least = math.Min(least, most)
			sum += most
		}
		if least >= strokeStep && sum >= faint*(strokeOut-1) {
			if t-last > 3 {
				n++
			}
			last = t
		}
		for d := strokeOut; d < markOut; d++ {
			if _, ink, ok := inkAt(small, v, sd.in(p, -float64(d))); ok && ink >= faint {
				far++
			}
		}
	}
	return n >= 3, far >= 20
}

// darkBand looks at the dark band along sd, a side in the full-size photo g;
// f is the factor of the reduced copy. line is whether the band ends as
// sharply on its outer side as on its inner one, like a drawn line or the
// gap between two sheets; the shadow under a sheet's edge fades away from it.
// whole is whether the band runs along nearly all of the side and the edge
// right up to both corners, as at such a gap; a drawing has a margin.
func darkBand(g *image.Gray, sd side, f int) (line, whole bool) {
	b := newBandProbe(g, sd, f)
	sharp := func(s []float64, least float64) bool { return s != nil && -slices.Min(s) >= least*s[0] }
	const samples = 100
	var all [][]float64
	n := 0
	for k := range samples {
		s := b.steps(sd.length * (0.03 + 0.94*float64(k)/(samples-1)))
		if s != nil {
			all = append(all, s)
		}
		if sharp(s, bandSome) {
			n++
		}
	}
	if len(all) == 0 {
		return false, false
	}
	whole = 4*n > 3*samples
	for _, t := range [2]float64{0, sd.length} { // from each corner
		n, all := 0, 0
		for d := 2 * f; d <= 6*f; d++ {
			if all++; b.steps(math.Abs(t-float64(d))) != nil {
				n++
			}
		}
		whole = whole && 3*n > 2*all
	}
	// The usual steps along the side, without what crosses it.
	mid, col := make([]float64, len(all[0])), make([]float64, len(all))
	for i := range mid {
		for j, s := range all {
			col[j] = s[i]
		}
		slices.Sort(col)
		mid[i] = col[len(col)/2]
	}
	if !sharp(mid, bandSharp) {
		return false, whole
	}
	// A border line can be drawn so near the sheet's edge that the edge and
	// its shadow follow right after it: then the outline is right.
	past := mid[slices.Index(mid, slices.Min(mid)):]
	past = past[slices.Index(past, slices.Max(past)):]
	return past[0] < edgeMinStep || sharp(past, bandSharp), whole
}

// bandProbe measures the steps across a side of the full-size photo.
type bandProbe struct {
	g  *image.Gray
	sd side
	// A step is the difference of the means of m pixels on either side,
	// wide of them along the side: a weak edge drowns in noise otherwise.
	m, wide int
	// The step up to the paper is looked for within near pixels of the side,
	// and others up to far pixels outside that one.
	near, far int
	// sum are running sums of the levels across the side, which is at zero.
	sum  []float64
	zero int
}

func newBandProbe(g *image.Gray, sd side, f int) *bandProbe {
	b := &bandProbe{g: g, sd: sd, m: max(1, (f+2)/4), wide: f + 1, near: f + 2, far: bandWide * f}
	b.zero = b.far + b.near + b.m
	b.sum = make([]float64, b.zero+b.near+b.m+1)
	return b
}

// steps returns the steps t pixels along the side, from the one up to the
// paper outwards, those down to a darker level being less than 0. It returns
// nil where there is no step up to the paper.
func (b *bandProbe) steps(t float64) []float64 {
	g, sd := b.g, b.sd
	w, h := g.Rect.Dx(), g.Rect.Dy()
	out := 0 // the outermost place in the photo
	for k := range len(b.sum) - 1 {
		v := 0.0
		for i := range b.wide {
			p := sd.in(sd.at((t+float64(i-b.wide/2))/sd.length), float64(k-b.zero))
			x, y := int(math.Floor(p.X)), int(math.Floor(p.Y))
			if x < 0 || y < 0 || x >= w || y >= h {
				out = k + 1
				break
			}
			v += float64(g.Pix[y*g.Stride+x])
		}
		b.sum[k+1] = b.sum[k] + v
	}
	if out > b.zero-b.near-b.m {
		return nil
	}
	step := func(k int) float64 {
		if k-b.m < out {
			return 0
		}
		return (b.sum[k+b.m] - 2*b.sum[k] + b.sum[k-b.m]) / float64(b.m*b.wide)
	}
	at := b.zero
	for k := b.zero - b.near; k <= b.zero+b.near; k++ {
		if step(k) > step(at) {
			at = k
		}
	}
	if step(at) < edgeMinStep {
		return nil
	}
	s := make([]float64, b.far)
	for i := range s {
		s[i] = step(at - i)
	}
	return s
}
