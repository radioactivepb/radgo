package vectorize

import (
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
)

// DefaultMaxPixels is the largest image Trace accepts by default: 2²⁷
// pixels.
const DefaultMaxPixels = 1 << 27

// DefaultMaxShapes is the most shapes (chains, rings, dots and fitted
// pieces) Trace cleans up by default. Cleanup compares shapes pairwise,
// so its time grows with the square of this count; noise and halftone
// images produce tens of thousands of shapes and would take minutes.
const DefaultMaxShapes = 10000

// noLimitPixels is the image size limit for a negative MaxPixels: the
// junction labels are int32, and the int32 distance map (4 bytes a pixel)
// must stay countable by an int on 32-bit platforms.
const noLimitPixels = min(math.MaxInt32, math.MaxInt/4)

// minTolerance is the smallest Options.Tolerance used, in pixels.
const minTolerance = 0.25

// ErrTooLarge is returned for images over Options.MaxPixels, and for
// images that trace to more than Options.MaxShapes shapes.
var ErrTooLarge = errors.New("vectorize: image too large")

// Point is a position in pixels.
type Point struct{ X, Y float64 }

// Kind says what a Shape is.
type Kind int

// Shape kinds.
const (
	Line   Kind = iota // straight segment P0-P1
	Arc                // part of a circle, from Start to End increasing
	Circle             // full circle
	Dot                // filled disc (a junction dot)
)

// String returns the lower-case name of k ("line", "arc", "circle", "dot"),
// or "Kind(n)" for a value that is not one of the kinds.
func (k Kind) String() string {
	switch k {
	case Line:
		return "line"
	case Arc:
		return "arc"
	case Circle:
		return "circle"
	case Dot:
		return "dot"
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// Shape is one traced element.
type Shape struct {
	Kind Kind
	// P0 and P1 are a Line's ends, and an Arc's start and end points.
	P0, P1 Point
	// Center and Radius describe an Arc, Circle or Dot.
	Center Point
	Radius float64
	// Start and End are an Arc's angles in radians; the arc runs from
	// Start to End with increasing angle (clockwise on screen). End is
	// greater than Start.
	Start, End float64
	// Width is the stroke width in pixels.
	Width float64
}

// Length is the shape's length in pixels (circumference for circles).
func (s Shape) Length() float64 {
	switch s.Kind {
	case Line:
		return math.Hypot(s.P1.X-s.P0.X, s.P1.Y-s.P0.Y)
	case Arc:
		return s.Radius * (s.End - s.Start)
	}
	return 2 * math.Pi * s.Radius
}

// Options adjusts Trace. The zero value (or nil) gives the defaults.
type Options struct {
	// MaxPixels limits the image size. Zero means DefaultMaxPixels. A
	// negative value means no limit (beyond 2^31-1 pixels, the range of
	// the int32 junction labels; 2^29-1 on 32-bit platforms), for trusted
	// input only: Trace keeps several working copies of the image, some
	// at 4 bytes a pixel, so a huge image can then exhaust memory.
	MaxPixels int
	// MaxShapes limits how many shapes Trace cleans up before it gives up
	// with ErrTooLarge. Zero means DefaultMaxShapes. A negative value
	// means no limit, and the joining passes then stop only when nothing
	// changes, for trusted input only: cleanup compares shapes pairwise,
	// so noise, halftones or photos can then take hours.
	MaxShapes int
	// StrokeWidth is the typical ink line width in pixels. Zero or negative
	// means measure it (from the horizontal and vertical ink runs through
	// each pixel, which gives the width across a stroke at any angle).
	// Values are clamped to between 1 and the image's larger side.
	StrokeWidth float64
	// Tolerance is how far, in pixels, a fitted shape may stray from the
	// centre line. Zero or negative means a third of the stroke width, at
	// least 1. Values are clamped to between 0.25 and the image's larger
	// side.
	Tolerance float64
	// SnapAngle straightens lines within this many degrees of horizontal
	// or vertical. Zero or negative means 2; set NoSnap to keep every
	// angle.
	SnapAngle float64
	NoSnap    bool
	// MinLength drops free-standing shapes shorter than this many
	// pixels. Zero or negative means twice the stroke width. Values over
	// the image's larger side are clamped to it.
	MinLength float64
}

// Result is a traced drawing.
type Result struct {
	Shapes []Shape
	// StrokeWidth is the stroke width used, in pixels. When measured it
	// is fractional: a mean width across the strokes, not a whole pixel
	// count.
	StrokeWidth float64
}

// StrokeWidth measures the typical stroke width of ink (pixels darker than
// 128 are ink) in pixels, as Trace does when Options.StrokeWidth is not set:
// for an image within its limits, Result.StrokeWidth has the same value. It
// is for setting options that go with the width, such as
// Options.MinLength, and works on images that Trace refuses with
// ErrTooLarge. Its time and memory grow with the image's size only. It
// returns 1 for an image with no stroke to measure, and 0 for a nil, empty
// or malformed one.
func StrokeWidth(ink *image.Gray) float64 {
	if ink == nil || ink.Rect.Empty() || !wellFormed(ink) {
		return 0
	}
	bm, W, H := bitmap(ink)
	return strokeWidth(bm, W, H)
}

// wellFormed reports whether Pix holds all of the rows of ink, which is not
// empty, as Rect and Stride say.
func wellFormed(ink *image.Gray) bool {
	w, h := ink.Rect.Dx(), ink.Rect.Dy()
	// Dx and Dy wrap for bounds wider than an int.
	return w > 0 && h > 0 && ink.Stride >= w && len(ink.Pix) >= w && h-1 <= (len(ink.Pix)-w)/ink.Stride
}

// bitmap returns ink, which is well formed, as one byte per pixel, 1 for
// ink, with a one-pixel white border so neighbours never go out of range,
// and the size with the border.
func bitmap(ink *image.Gray) (bm []uint8, W, H int) {
	b := ink.Rect
	w, h := b.Dx(), b.Dy()
	W, H = w+2, h+2
	bm = make([]uint8, W*H)
	for y := 0; y < h; y++ {
		row := ink.Pix[y*ink.Stride:]
		for x := 0; x < w; x++ {
			if row[x] < 128 {
				bm[(y+1)*W+x+1] = 1
			}
		}
	}
	return bm, W, H
}

// Trace vectorizes ink (pixels darker than 128 are ink). It returns
// ErrTooLarge for images over Options.MaxPixels or that trace to more
// than Options.MaxShapes shapes, and an error for a nil
// or malformed image. A SubImage is traced in its parent's coordinates.
func Trace(ink *image.Gray, opt *Options) (*Result, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	switch {
	case o.MaxPixels == 0:
		o.MaxPixels = DefaultMaxPixels
	case o.MaxPixels < 0:
		o.MaxPixels = noLimitPixels
	}
	switch {
	case o.MaxShapes == 0:
		o.MaxShapes = DefaultMaxShapes
	case o.MaxShapes < 0:
		o.MaxShapes = math.MaxInt
	}
	// NaN and infinite settings mean the default.
	for _, v := range []*float64{&o.StrokeWidth, &o.Tolerance, &o.SnapAngle, &o.MinLength} {
		if math.IsNaN(*v) || math.IsInf(*v, 0) {
			*v = 0
		}
	}
	if ink == nil {
		return nil, errors.New("vectorize: nil image")
	}
	b := ink.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return &Result{}, nil
	}
	// Check each side before multiplying, so huge bounds cannot wrap.
	if w > o.MaxPixels || h > o.MaxPixels || h > o.MaxPixels/w {
		return nil, fmt.Errorf("%w: %dx%d", ErrTooLarge, w, h)
	}
	if !wellFormed(ink) {
		return nil, errors.New("vectorize: malformed *image.Gray (Pix shorter than Rect and Stride need)")
	}
	// Clamp lengths to the image: nothing is wider or longer than the
	// image's larger side, and a huge finite setting would overflow the
	// integer distance limits used below.
	side := float64(max(w, h))
	if o.StrokeWidth > 0 {
		o.StrokeWidth = min(max(o.StrokeWidth, 1), side)
	}
	if o.Tolerance > 0 {
		o.Tolerance = min(max(o.Tolerance, minTolerance), side)
	}
	if o.MinLength > 0 {
		o.MinLength = min(o.MinLength, side)
	}
	bm, W, H := bitmap(ink)
	sw := o.StrokeWidth
	if sw <= 0 {
		sw = strokeWidth(bm, W, H)
	}
	if o.Tolerance <= 0 {
		o.Tolerance = math.Max(1, sw/3)
	}
	if o.SnapAngle <= 0 {
		o.SnapAngle = 2
	}
	if o.MinLength <= 0 {
		o.MinLength = 2 * sw
	}
	ink0 := append([]uint8(nil), bm...)
	hairs := smooth(bm, W, H, sw, o.MaxShapes/hairShare)
	shapes, dots, err := shapesIn(bm, W, H, sw, o)
	if err != nil && hairs {
		// The strokes 1 px wide that smooth keeps cut others in pieces:
		// not at the price of the whole drawing.
		copy(bm, ink0)
		smooth(bm, W, H, sw, 0)
		shapes, dots, err = shapesIn(bm, W, H, sw, o)
	}
	if err != nil {
		return nil, err
	}
	shapes = cleanup(shapes, dots, sw, o)
	for i := range shapes {
		if shapes[i].Kind == Arc {
			shapes[i] = refineArc(shapes[i], ink0, W, H, sw)
		}
	}
	extendEnds(shapes, ink0, W, H, sw, o.Tolerance)
	// back to image coordinates (remove the border, pixel centres)
	off := Point{float64(b.Min.X) - 1 + 0.5, float64(b.Min.Y) - 1 + 0.5}
	for i := range shapes {
		s := &shapes[i]
		if s.Kind == Arc && (s.Start < -math.Pi || s.Start >= math.Pi) {
			k := 2 * math.Pi * math.Floor((s.Start+math.Pi)/(2*math.Pi))
			s.Start -= k
			s.End -= k
		}
		s.P0 = add(s.P0, off)
		s.P1 = add(s.P1, off)
		s.Center = add(s.Center, off)
		s.Width = sw
	}
	return &Result{Shapes: shapes, StrokeWidth: sw}, nil
}

// shapesIn fits shapes to the ink bm, which it thins. The dots are apart.
func shapesIn(bm []uint8, w, h int, sw float64, o Options) (shapes, dots []Shape, err error) {
	dt := distance(bm, w, h)
	dots = findDots(bm, dt, w, h, sw)
	rings := findRings(bm, w, h, sw)
	thin(bm, w, h)
	t := &tracer{bm: bm, w: w, h: h, sw: sw, o: o}
	chains := t.chains()
	// Matching chains to rings and cleanup are pairwise: refuse noise
	// before they start.
	if n := len(chains) + len(rings) + len(dots); n > o.MaxShapes {
		return nil, nil, fmt.Errorf("%w: %d shapes (limit %d)", ErrTooLarge, n, o.MaxShapes)
	}
	shapes = rings
	for _, c := range chains {
		if onRing(c, rings, sw/2+o.Tolerance) {
			continue
		}
		shapes = append(shapes, t.fit(c)...)
	}
	if n := len(shapes) + len(dots); n > o.MaxShapes {
		return nil, nil, fmt.Errorf("%w: %d shapes (limit %d)", ErrTooLarge, n, o.MaxShapes)
	}
	return shapes, dots, nil
}

// refineArc refits an arc's circle to the ink pixels of its stroke
// rather than to its centre line. Thinning bends the centre line of a
// short thick arc, and a circle fitted to it can be off by a tenth of
// its radius; the stroke's pixels lie evenly on both sides of the drawn
// circle, so a fit to them lands on it. The fit is repeated with the
// pixels near the new circle until it settles, and kept only if it moves
// the circle (centre plus radius) by less than two stroke widths plus a
// quarter of the radius.
func refineArc(s Shape, ink []uint8, w, h int, sw float64) Shape {
	orig := s
	band := sw/2 + 1.5
	for it := 0; it < 6; it++ {
		r := s.Radius
		seen := map[int]bool{}
		var pts []Point
		da := 0.5 / (r + band)
		for a := s.Start; a <= s.End; a += da {
			ca, sa := math.Cos(a), math.Sin(a)
			for d := -band; d <= band; d += 0.5 {
				x := int(math.Round(s.Center.X + (r+d)*ca))
				y := int(math.Round(s.Center.Y + (r+d)*sa))
				if x < 0 || y < 0 || x >= w || y >= h {
					continue
				}
				i := y*w + x
				if ink[i] == 0 || seen[i] {
					continue
				}
				seen[i] = true
				pts = append(pts, Point{float64(x), float64(y)})
			}
		}
		if len(pts) < 16 {
			break
		}
		cx, cy, nr, _ := fitCircle(pts, math.Inf(1))
		c := Point{cx, cy}
		// A NaN centre would pass the distance test (comparisons with
		// NaN are false), so check finiteness first.
		if !(nr > 0) || math.IsNaN(cx) || math.IsNaN(cy) || math.IsInf(cx, 0) || math.IsInf(cy, 0) || math.IsInf(nr, 0) ||
			dist(c, orig.Center)+math.Abs(nr-orig.Radius) > 2*sw+0.25*orig.Radius {
			return orig
		}
		moved := dist(c, s.Center) + math.Abs(nr-s.Radius)
		n := Shape{Kind: Arc, Center: c, Radius: nr, Start: s.Start, End: s.End}
		n.P0 = Point{cx + nr*math.Cos(s.Start), cy + nr*math.Sin(s.Start)}
		n.P1 = Point{cx + nr*math.Cos(s.End), cy + nr*math.Sin(s.End)}
		s = arcThrough(n, orig.P0, orig.P1)
		if moved < 0.05 {
			break
		}
	}
	return s
}

// extendEnds moves each free line or arc end (one that touches no other
// shape) out along the line or circle to the edge of the ink. Thinning
// and fitting stop a centre line about half a stroke short of the end of
// the ink, more on diagonals; a stroke drawn with butt ends ends at the
// edge of its ink, and one with round ends half a stroke inside it.
func extendEnds(shapes []Shape, ink []uint8, w, h int, sw, tol float64) {
	inkAt := func(p Point) bool {
		x, y := int(math.Round(p.X)), int(math.Round(p.Y))
		return x >= 0 && y >= 0 && x < w && y < h && ink[y*w+x] != 0
	}
	reach := sw + tol
	maxExt := 2*sw + 2
	const step = 0.25
	// Ends move by at most maxExt plus half a step, so the index stays
	// good for the shapes already extended.
	ix := newTouchIndex(shapes, reach+maxExt+step)
	// extend returns how far, up to maxExt, the ink goes on from the end
	// e, at(d) being the point d further on.
	extend := func(e Point, at func(d float64) Point) float64 {
		if !inkAt(e) {
			return 0
		}
		d := 0.0
		for d+step <= maxExt && inkAt(at(d+step)) {
			d += step
		}
		return d + step/2 // to the edge of the last ink pixel
	}
	for i := range shapes {
		s := &shapes[i]
		switch s.Kind {
		case Line:
			l := dist(s.P0, s.P1)
			if l == 0 {
				continue
			}
			ux, uy := (s.P1.X-s.P0.X)/l, (s.P1.Y-s.P0.Y)/l
			if !ix.touches(s.P0, shapes, i, reach) {
				e := s.P0
				d := extend(e, func(d float64) Point { return Point{e.X - d*ux, e.Y - d*uy} })
				s.P0 = Point{e.X - d*ux, e.Y - d*uy}
			}
			if !ix.touches(s.P1, shapes, i, reach) {
				e := s.P1
				d := extend(e, func(d float64) Point { return Point{e.X + d*ux, e.Y + d*uy} })
				s.P1 = Point{e.X + d*ux, e.Y + d*uy}
			}
		case Arc:
			c, r := s.Center, s.Radius
			at := func(a float64) Point { return Point{c.X + r*math.Cos(a), c.Y + r*math.Sin(a)} }
			p0IsStart := dist(s.P0, at(s.Start)) <= dist(s.P0, at(s.End))
			start, end := at(s.Start), at(s.End)
			if !ix.touches(start, shapes, i, reach) {
				a := s.Start
				d := extend(start, func(d float64) Point { return at(a - d/r) })
				s.Start -= d / r
			}
			if !ix.touches(end, shapes, i, reach) {
				a := s.End
				d := extend(end, func(d float64) Point { return at(a + d/r) })
				s.End += d / r
			}
			if s.End-s.Start >= 2*math.Pi {
				s.End = s.Start + 2*math.Pi - 1e-9
			}
			if p0IsStart {
				s.P0, s.P1 = at(s.Start), at(s.End)
			} else {
				s.P0, s.P1 = at(s.End), at(s.Start)
			}
		}
	}
}

func add(a, b Point) Point { return Point{a.X + b.X, a.Y + b.Y} }

// strokeWidth measures the typical stroke width. For each ink pixel it
// takes the horizontal run h and vertical run v through it: a straight
// stroke of width w at any angle crosses rows in runs of w/|sin θ| and
// columns in runs of w/|cos θ|, so w = h·v/√(h²+v²). The result is the
// mean of these estimates near their median, each pixel weighted by
// 1/estimate so that a stroke counts by its length rather than its area. Runs of 255 pixels
// or more count as endless.
func strokeWidth(bm []uint8, w, h int) float64 {
	const endless = 255
	hr := make([]uint8, len(bm))
	for y := 0; y < h; y++ {
		for x := 0; x < w; {
			if bm[y*w+x] == 0 {
				x++
				continue
			}
			x0 := x
			for x < w && bm[y*w+x] != 0 {
				x++
			}
			n := uint8(min(x-x0, endless))
			for i := x0; i < x; i++ {
				hr[y*w+i] = n
			}
		}
	}
	const binsPerPx = 8
	var hist [endless * binsPerPx]float64
	total := 0.0
	for x := 0; x < w; x++ {
		for y := 0; y < h; {
			if bm[y*w+x] == 0 {
				y++
				continue
			}
			y0 := y
			for y < h && bm[y*w+x] != 0 {
				y++
			}
			v := float64(min(y-y0, endless))
			for i := y0; i < y; i++ {
				hh := float64(hr[i*w+x])
				var e float64
				switch {
				case hh == endless && v == endless:
					continue // inside a solid area
				case hh == endless:
					e = v
				case v == endless:
					e = hh
				default:
					e = hh * v / math.Hypot(hh, v)
				}
				k := min(int(e*binsPerPx), len(hist)-1)
				hist[k] += 1 / e
				total += 1 / e
			}
		}
	}
	if total == 0 {
		return 1
	}
	// The estimates of one stroke spread over a few values (runs are
	// whole pixels), so average those near the median: within a quarter
	// of it either way.
	med, acc := 0.0, 0.0
	for k, c := range hist {
		acc += c
		if acc >= total/2 {
			med = (float64(k) + 0.5) / binsPerPx
			break
		}
	}
	var sum, n float64
	for k := int(0.75 * med * binsPerPx); k < len(hist) && float64(k) <= 1.25*med*binsPerPx; k++ {
		sum += hist[k] * (float64(k) + 0.5) / binsPerPx
		n += hist[k]
	}
	if n > 0 {
		med = sum / n
	}
	return max(1, med)
}

// thinStroke is the stroke width under which smooth keeps the pixels
// that bridge two runs of ink (see smooth).
const thinStroke = 1.5

// smooth applies one pass of a 3x3 majority filter, which removes the
// single-pixel bumps, hairs and salt that would become spurs after
// thinning. Where the drawing's stroke width sw is under thinStroke it also
// keeps an ink pixel whose ink neighbours fall into two or more separate
// runs around it: removing that pixel could cut the ink in two. Every pixel
// of a stroke 1 px wide is such a pixel (it has only two ink neighbours, so
// the plain filter erased 1 px strokes entirely, issue #100). On wider
// strokes the exemption stays off, because the middle pixels of a 1 px
// noise hair bridge too: kept, the hair becomes a spur whose junction cuts
// the stroke, and salt touching a stroke becomes short lines (review of
// #100). There only long ones are kept, no more than most (see keepHairs):
// the 1 px strokes of a drawing that has wider ones too. A 1 px stroke's
// end pixels still go, one per end; extendEnds carries the traced ends back
// to the ink. smooth reports whether it kept any in a drawing of wider
// ones.
func smooth(bm []uint8, w, h int, sw float64, most int) (hairs bool) {
	out := make([]uint8, len(bm))
	keepBridges := sw < thinStroke
	var gone []int
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			n := bm[i-w-1] + bm[i-w] + bm[i-w+1] + bm[i-1] + bm[i] + bm[i+1] + bm[i+w-1] + bm[i+w] + bm[i+w+1]
			if n >= 5 || keepBridges && bm[i] != 0 && bridges(bm, w, i) {
				out[i] = 1
			} else if !keepBridges && bm[i] != 0 {
				gone = append(gone, i)
			}
		}
	}
	if len(gone) > 0 {
		hairs = keepHairs(bm, out, w, gone, max(hairLeast, hairSW*sw), most)
	}
	copy(bm, out)
	return hairs
}

// Limits for keepHairs: a stroke 1 px wide is at least hairSW stroke widths
// and hairLeast pixels long, and noise is shorter. Dust bends, so a stroke is
// straight to a pixel, has no end in the open, as a small circle, or has
// hairBent times that many pixels. A shorter one counts where it joins wider
// ink at both ends: the stroke of a scan can be 1 px wide in places only. No
// more than one in hairShare of the shapes that Trace accepts may be such
// strokes.
const (
	hairSW    = 2.5
	hairLeast = 7.0
	hairBent  = 4
	hairShare = 4
)

// keepHairs puts the strokes 1 px wide back into out, which smooth took out
// of the drawing bm: of the pixels hairs, those that hang together over at
// least least pixels, or join wider ink, each where it bridges two runs of
// ink. Of more than most strokes, as in a tint of fine lines, it takes the
// longest. It reports whether there are any.
func keepHairs(bm, out []uint8, w int, hairs []int, least float64, most int) bool {
	const hair = 2
	for _, i := range hairs {
		out[i] = hair
	}
	type stroke struct{ from, to, long int } // of px
	var strokes []stroke
	var px []int
	for _, i := range hairs {
		if out[i] != hair {
			continue
		}
		from := len(px)
		px = append(px, i)
		out[i] = 0
		for k := from; k < len(px); k++ {
			p := px[k]
			for _, q := range [8]int{p - w - 1, p - w, p - w + 1, p - 1, p + 1, p + w - 1, p + w, p + w + 1} {
				if out[q] == hair {
					out[q] = 0
					px = append(px, q)
				}
			}
		}
		long, bent := extent(px[from:], w)
		if float64(long) < least {
			if !joins(out, px[from:], w) {
				px = px[:from]
				continue
			}
		} else if bent && float64(len(px)-from) < hairBent*least && freeEnd(bm, px[from:], w) {
			px = px[:from]
			continue
		}
		strokes = append(strokes, stroke{from, len(px), long})
	}
	if len(strokes) > most {
		longs := make([]int, len(strokes))
		for i, s := range strokes {
			longs[i] = s.long
		}
		slices.Sort(longs)
		over := longs[len(longs)-most-1] // all of one length stay or go
		strokes = slices.DeleteFunc(strokes, func(s stroke) bool { return s.long <= over })
	}
	for _, s := range strokes {
		for _, p := range px[s.from:s.to] {
			if bridges(bm, w, p) {
				bm[p] |= 2
			}
		}
	}
	for _, i := range hairs {
		if bm[i]&2 != 0 {
			out[i] = 1
		}
	}
	return len(strokes) > 0
}

// joins reports whether the pixels px touch ink that smooth keeps, 1 in out,
// at two places or more that do not touch each other. It leaves out as it is.
func joins(out []uint8, px []int, w int) bool {
	const touched, reached = 3, 4 // in out, for now
	var on []int
	for _, p := range px {
		for _, q := range [8]int{p - w - 1, p - w, p - w + 1, p - 1, p + 1, p + w - 1, p + w, p + w + 1} {
			if out[q] == 1 {
				out[q] = touched
				on = append(on, q)
			}
		}
	}
	if len(on) == 0 {
		return false
	}
	first := []int{on[0]} // and what touches it, and what touches that
	out[on[0]] = reached
	for k := 0; k < len(first); k++ {
		p := first[k]
		for _, q := range [8]int{p - w - 1, p - w, p - w + 1, p - 1, p + 1, p + w - 1, p + w, p + w + 1} {
			if out[q] == touched {
				out[q] = reached
				first = append(first, q)
			}
		}
	}
	for _, q := range on {
		out[q] = 1
	}
	return len(first) < len(on)
}

// freeEnd reports whether a stroke 1 px wide, the pixels px of the drawing
// bm, ends in the open: one of them has fewer than two ink neighbours. The
// others are closed, or run from ink to ink.
func freeEnd(bm []uint8, px []int, w int) bool {
	for _, p := range px {
		n := 0
		for _, q := range [8]int{p - w - 1, p - w, p - w + 1, p - 1, p + 1, p + w - 1, p + w, p + w + 1} {
			n += int(bm[q])
		}
		if n < 2 {
			return true
		}
	}
	return false
}

// extent returns how far the pixels px reach across or down, and whether one
// of them lies more than a pixel off the line between the outermost two.
func extent(px []int, w int) (long int, bent bool) {
	left, right, top, bottom := px[0], px[0], px[0], px[0]
	for _, p := range px {
		if p%w < left%w {
			left = p
		}
		if p%w > right%w {
			right = p
		}
		top, bottom = min(top, p), max(bottom, p)
	}
	a, b, long := left, right, right%w-left%w
	if t := bottom/w - top/w; t > long {
		a, b, long = top, bottom, t
	}
	at := func(p int) Point { return Point{float64(p % w), float64(p / w)} }
	for _, p := range px {
		if segDist(at(p), at(a), at(b)) > 1 {
			return long, true
		}
	}
	return long, false
}

// bridges reports whether the ink 8-neighbours of pixel i form two or
// more separate runs going round it (Zhang and Suen's crossing number
// A(P) ≥ 2). Runs that touch only at a corner count as separate: the
// two pixels of a 4-connected step in a 1 px line each see their
// neighbours that way, and both must stay, since this filter removes
// pixels in parallel and dropping both would cut the line.
func bridges(bm []uint8, w, i int) bool {
	nb := [8]uint8{bm[i-w], bm[i-w+1], bm[i+1], bm[i+w+1], bm[i+w], bm[i+w-1], bm[i-1], bm[i-w-1]}
	runs := 0
	for k := 0; k < 8; k++ {
		if nb[k] != 0 && nb[(k+7)%8] == 0 {
			runs++
		}
	}
	return runs >= 2
}

// distance is a 3-4 chamfer distance transform (divide by 3 for
// pixels): distance from each ink pixel to the nearest paper pixel.
func distance(bm []uint8, w, h int) []int32 {
	d := make([]int32, len(bm))
	const inf = 1 << 30
	for i, v := range bm {
		if v != 0 {
			d[i] = inf
		}
	}
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			if d[i] == 0 {
				continue
			}
			d[i] = min(d[i], d[i-1]+3, d[i-w]+3, d[i-w-1]+4, d[i-w+1]+4)
		}
	}
	for y := h - 2; y >= 1; y-- {
		for x := w - 2; x >= 1; x-- {
			i := y*w + x
			if d[i] == 0 {
				continue
			}
			d[i] = min(d[i], d[i+1]+3, d[i+w]+3, d[i+w+1]+4, d[i+w-1]+4)
		}
	}
	return d
}

// findDots finds filled discs clearly thicker than the strokes: the
// regions where the distance to paper exceeds the stroke width, when
// they are round. The core must be more than 7 chamfer units (2⅓ px)
// from paper whatever the stroke width: where two 1 px strokes cross,
// smooth fills the corners of the crossing into a 3x3 block whose
// centre is 7 units from paper, and that is a crossing, not a dot.
func findDots(bm []uint8, dt []int32, w, h int, sw float64) []Shape {
	lim := max(7, int32(math.Ceil(3*1.25*sw)))
	seen := make([]bool, len(bm))
	var dots []Shape
	var stack []int
	for i := range bm {
		if dt[i] <= lim || seen[i] {
			continue
		}
		stack = append(stack[:0], i)
		seen[i] = true
		var sx, sy, n float64
		var maxD int32
		minX, minY, maxX, maxY := w, h, 0, 0
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := p%w, p/w
			sx += float64(x)
			sy += float64(y)
			n++
			maxD = max(maxD, dt[p])
			minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
			for _, q := range [4]int{p - 1, p + 1, p - w, p + w} {
				if !seen[q] && dt[q] > lim {
					seen[q] = true
					stack = append(stack, q)
				}
			}
		}
		bw, bh := float64(maxX-minX+1), float64(maxY-minY+1)
		// round: the core is compact, and the disc is not a thick bar
		if bw > 3*bh || bh > 3*bw || math.Max(bw, bh) > 4*float64(maxD)/3 {
			continue
		}
		dots = append(dots, Shape{Kind: Dot, Center: Point{sx / n, sy / n}, Radius: float64(maxD)/3 + 0.5})
	}
	return dots
}

// thin reduces ink to one-pixel-wide 8-connected centre lines
// (Zhang and Suen, 1984, with the 3 ≤ B condition of Lü and Wang, 1986:
// the original 2 ≤ B erases two-pixel diagonal strokes entirely, so a
// 45° line 3 px wide traced to nothing).
//
// A pixel's test in one of the two sub-iterations depends only on its
// eight neighbours, so after the first pass a pixel is tested again in a
// sub-iteration only if a neighbour went since its last test there (a
// worklist per sub-iteration). Testing every remaining ink pixel on every
// pass cost the ink area times half its thickness: 12.6 s for a filled
// 2000x2000 image (#423). Each pixel goes at most once and queues at most
// sixteen tests, so the work is linear in the ink, and the pixels removed
// in each sub-iteration are the same as with whole passes.
func thin(bm []uint8, w, h int) {
	var pts []int
	for i, v := range bm {
		if v != 0 {
			pts = append(pts, i)
		}
	}
	// cand[step] holds the pixels to test in that sub-iteration; bit
	// step of queued[i] is set while i is in cand[step].
	cand := [2][]int{append([]int(nil), pts...), append([]int(nil), pts...)}
	queued := make([]uint8, len(bm))
	for _, i := range pts {
		queued[i] = 3
	}
	var del []int
	for changed := true; changed; {
		changed = false
		for step := 0; step < 2; step++ {
			del = del[:0]
			bit := uint8(1) << step
			for _, i := range cand[step] {
				queued[i] &^= bit
				if bm[i] == 0 {
					continue
				}
				p2, p3, p4 := bm[i-w], bm[i-w+1], bm[i+1]
				p5, p6, p7 := bm[i+w+1], bm[i+w], bm[i+w-1]
				p8, p9 := bm[i-1], bm[i-w-1]
				b := p2 + p3 + p4 + p5 + p6 + p7 + p8 + p9
				if b < 3 || b > 6 {
					continue
				}
				a := 0
				seq := [9]uint8{p2, p3, p4, p5, p6, p7, p8, p9, p2}
				for k := 0; k < 8; k++ {
					if seq[k] == 0 && seq[k+1] == 1 {
						a++
					}
				}
				if a != 1 {
					continue
				}
				if step == 0 {
					if p2*p4*p6 != 0 || p4*p6*p8 != 0 {
						continue
					}
				} else {
					if p2*p4*p8 != 0 || p2*p6*p8 != 0 {
						continue
					}
				}
				del = append(del, i)
			}
			cand[step] = cand[step][:0]
			// The pixels go together, after all were tested against the
			// same picture.
			for _, i := range del {
				bm[i] = 0
			}
			for _, i := range del {
				for _, q := range [8]int{i - w - 1, i - w, i - w + 1, i - 1, i + 1, i + w - 1, i + w, i + w + 1} {
					if bm[q] == 0 {
						continue
					}
					for s := range cand {
						if queued[q]&(1<<s) == 0 {
							queued[q] |= 1 << s
							cand[s] = append(cand[s], q)
						}
					}
				}
			}
			if len(del) > 0 {
				changed = true
			}
		}
	}
	// What is left, in pixel order as before.
	keep := pts[:0]
	for _, i := range pts {
		if bm[i] != 0 {
			keep = append(keep, i)
		}
	}
	pts = keep
	// Remove staircase corners so every interior pixel has exactly two
	// neighbours. A pixel with two 4-neighbours at a right angle (say
	// north and east) and nothing on the opposite side (south, west and
	// south-west) is redundant: its other neighbours (north-west,
	// north-east, south-east) all touch north or east, which touch each
	// other, so removing it keeps them connected and does not shorten an
	// end. Thinning with the 3 ≤ B rule leaves diagonals as 4-connected
	// staircases full of such pixels; left in, they make every step a
	// junction and cut diagonal lines and arcs into short pieces.
	unstair(bm, w, pts)
}

// unstair removes the staircase corners described in thin. Whether a
// pixel is a corner depends only on its eight neighbours, so after one
// pass over pts only the neighbours of removed pixels are checked again
// (a worklist): repeating whole passes until nothing changed took a
// number of passes that grew with the image on dense noise (issue #89).
// Each pixel is removed at most once and queues at most eight checks,
// so the work is linear. Where either pixel of a pair could go, it may
// remove the other one than the repeated passes did (seen on noise, not
// on drawings); either way no corner is left and the ink stays connected.
func unstair(bm []uint8, w int, pts []int) {
	corner := func(i int) bool {
		n, e, s, wv := bm[i-w], bm[i+1], bm[i+w], bm[i-1]
		ne, se, sw2, nw := bm[i-w+1], bm[i+w+1], bm[i+w-1], bm[i-w-1]
		return (n == 1 && e == 1 && s+wv+sw2 == 0) ||
			(e == 1 && s == 1 && n+wv+nw == 0) ||
			(s == 1 && wv == 1 && n+e+ne == 0) ||
			(wv == 1 && n == 1 && s+e+se == 0)
	}
	var queue []int
	for _, i := range pts {
		if bm[i] != 0 && corner(i) {
			bm[i] = 0
			queue = append(queue, i)
		}
	}
	for q := 0; q < len(queue); q++ {
		i := queue[q]
		for _, j := range [8]int{i - w - 1, i - w, i - w + 1, i - 1, i + 1, i + w - 1, i + w, i + w + 1} {
			if bm[j] != 0 && corner(j) {
				bm[j] = 0
				queue = append(queue, j)
			}
		}
	}
}

// findRings finds circles drawn with a stroke: round holes in the ink
// whose rim is inked all the way round. Small circles are found this
// way because thinning turns them into a few pixels on either side of
// a junction, too few to fit.
func findRings(bm []uint8, w, h int, sw float64) []Shape {
	var rings []Shape
	maxArea := w * h / 4
	for _, p := range pieces(bm, w, h) {
		n := float64(p.n)
		if p.border || p.n < 3 || p.n > maxArea {
			continue
		}
		sx, sy := float64(p.sx), float64(p.sy)
		minX, minY, maxX, maxY := p.minX, p.minY, p.maxX, p.maxY
		bw, bh := float64(maxX-minX+1), float64(maxY-minY+1)
		if bw > 1.3*bh || bh > 1.3*bw {
			continue
		}
		r := (bw + bh) / 4
		fill := n / (math.Pi * r * r)
		if fill < 0.7 || fill > 1.15 {
			continue
		}
		cx, cy := sx/n, sy/n
		R := r + sw/2 - 0.5
		// the rim must be ink all round, and paper just outside it
		inked, outside := 0, 0
		const K = 48
		for k := 0; k < K; k++ {
			a := 2 * math.Pi * float64(k) / K
			x := int(math.Round(cx + R*math.Cos(a)))
			y := int(math.Round(cy + R*math.Sin(a)))
			if x >= 0 && y >= 0 && x < w && y < h && bm[y*w+x] != 0 {
				inked++
			}
			Ro := R + sw/2 + 1.5
			x = int(math.Round(cx + Ro*math.Cos(a)))
			y = int(math.Round(cy + Ro*math.Sin(a)))
			if x < 0 || y < 0 || x >= w || y >= h || bm[y*w+x] == 0 {
				outside++
			}
		}
		// Lines leave the circle, so allow a quarter of the outside ring
		// to be ink.
		if inked < K*9/10 || outside < K*3/5 {
			continue
		}
		rings = append(rings, Shape{Kind: Circle, Center: Point{cx, cy}, Radius: R})
	}
	return rings
}

// piece is a connected piece of paper, but for the pixels at the image's edge.
type piece struct {
	n, sx, sy              int // pixels, and the sums of their places
	minX, minY, maxX, maxY int
	border                 bool // it goes on at the edge
}

// pieces returns the 4-connected pieces of paper inside bm, from the top and
// in each row from the left. It goes by runs of pixels, as most of a sheet is
// one piece of paper.
func pieces(bm []uint8, w, h int) []piece {
	type run struct {
		x0, x1 int32 // from x0 to before x1
		up     int32 // a run before it of the same piece, or itself
	}
	var runs []run
	first := func(i int32) int32 {
		for runs[i].up != i {
			runs[i].up = runs[runs[i].up].up
			i = runs[i].up
		}
		return i
	}
	rows := make([]int, 1, h) // where the runs of each inner row begin
	for y := 1; y < h-1; y++ {
		row := bm[y*w:][:w]
		now := len(runs)
		k := 0 // the runs above
		if y > 1 {
			k = rows[y-2]
		}
		for x := 1; x < w-1; x++ {
			if row[x] != 0 {
				continue
			}
			x0 := x
			for x < w-1 && row[x] == 0 {
				x++
			}
			i := int32(len(runs))
			runs = append(runs, run{int32(x0), int32(x), i})
			for ; k < now && int(runs[k].x0) < x; k++ {
				if int(runs[k].x1) <= x0 {
					continue
				}
				a, b := first(int32(k)), first(i)
				runs[max(a, b)].up = min(a, b)
				if int(runs[k].x1) > x {
					break // it may touch the next one too
				}
			}
		}
		rows = append(rows, len(runs))
	}
	var out []piece
	at := make([]int32, len(runs)) // the piece of each run
	for y := 1; y < h-1; y++ {
		for i := rows[y-1]; i < rows[y]; i++ {
			r := &runs[i]
			x0, x1 := int(r.x0), int(r.x1)
			if f := first(int32(i)); int(f) != i {
				at[i] = at[f]
			} else {
				at[i] = int32(len(out))
				out = append(out, piece{minX: x0, maxX: x1 - 1, minY: y, maxY: y})
			}
			p := &out[at[i]]
			p.n += x1 - x0
			p.sx += (x0 + x1 - 1) * (x1 - x0) / 2
			p.sy += y * (x1 - x0)
			p.minX, p.maxX, p.maxY = min(p.minX, x0), max(p.maxX, x1-1), y
			// The edges above it and to the left of its first row have been
			// passed before it is found.
			if x1 == w-1 && bm[y*w+w-1] == 0 || x0 == 1 && y > p.minY && bm[y*w] == 0 || y == h-2 && !allInk(bm[(h-1)*w+x0:(h-1)*w+x1]) {
				p.border = true
			}
		}
	}
	return out
}

func allInk(row []uint8) bool {
	for _, v := range row {
		if v == 0 {
			return false
		}
	}
	return true
}

// onRing reports whether every point of c lies on one of the rings.
func onRing(c chain, rings []Shape, tol float64) bool {
	if len(rings) == 0 {
		return false
	}
	for _, r := range rings {
		ok := true
		for _, p := range c.pts[1 : len(c.pts)-1] {
			if math.Abs(dist(p, r.Center)-r.Radius) > tol {
				ok = false
				break
			}
		}
		if ok && len(c.pts) > 2 {
			return true
		}
	}
	return false
}
