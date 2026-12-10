package vectorize

import (
	"errors"
	"fmt"
	"image"
	"math"
)

// DefaultMaxPixels is the largest image Trace accepts by default: 2²⁷
// pixels.
const DefaultMaxPixels = 1 << 27

// DefaultMaxShapes is the most shapes (chains, rings, dots and fitted
// pieces) Trace cleans up by default. Cleanup compares shapes pairwise,
// so its time grows with the square of this count; noise and halftone
// images produce tens of thousands of shapes and would take minutes.
const DefaultMaxShapes = 10000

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
	// MaxPixels limits the image size. Zero means DefaultMaxPixels.
	MaxPixels int
	// MaxShapes limits how many shapes Trace cleans up before it gives up
	// with ErrTooLarge. Zero means DefaultMaxShapes.
	MaxShapes int
	// StrokeWidth is the typical ink line width in pixels. Zero means
	// measure it. Values are clamped to between 1 and the image's larger
	// side.
	StrokeWidth float64
	// Tolerance is how far, in pixels, a fitted shape may stray from the
	// centre line. Zero means a third of the stroke width, at least 1.
	// Values are clamped to between 0.25 and the image's larger side.
	Tolerance float64
	// SnapAngle straightens lines within this many degrees of horizontal
	// or vertical. Zero means 2; set NoSnap to keep every angle.
	SnapAngle float64
	NoSnap    bool
	// MinLength drops free-standing shapes shorter than this many
	// pixels. Zero means twice the stroke width. Values over the image's
	// larger side are clamped to it.
	MinLength float64
}

// Result is a traced drawing.
type Result struct {
	Shapes []Shape
	// StrokeWidth is the stroke width used, in pixels.
	StrokeWidth float64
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
	if o.MaxPixels <= 0 {
		o.MaxPixels = DefaultMaxPixels
	}
	if o.MaxShapes <= 0 {
		o.MaxShapes = DefaultMaxShapes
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
	if ink.Stride < w || len(ink.Pix) < w || h-1 > (len(ink.Pix)-w)/ink.Stride {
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
	// Bitmap with a one-pixel white border so neighbours never go out of
	// range.
	W, H := w+2, h+2
	bm := make([]uint8, W*H)
	for y := 0; y < h; y++ {
		row := ink.Pix[(b.Min.Y-ink.Rect.Min.Y+y)*ink.Stride+(b.Min.X-ink.Rect.Min.X):]
		for x := 0; x < w; x++ {
			if row[x] < 128 {
				bm[(y+1)*W+x+1] = 1
			}
		}
	}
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
	smooth(bm, W, H)
	dt := distance(bm, W, H)
	dots := findDots(bm, dt, W, H, sw)
	rings := findRings(bm, W, H, sw)
	thin(bm, W, H)
	t := &tracer{bm: bm, w: W, h: H, sw: sw, o: o}
	chains := t.chains()
	// Matching chains to rings and cleanup are pairwise: refuse noise
	// before they start.
	if n := len(chains) + len(rings) + len(dots); n > o.MaxShapes {
		return nil, fmt.Errorf("%w: %d shapes (limit %d)", ErrTooLarge, n, o.MaxShapes)
	}
	shapes := rings
	for _, c := range chains {
		if onRing(c, rings, sw/2+o.Tolerance) {
			continue
		}
		shapes = append(shapes, t.fit(c)...)
	}
	if n := len(shapes) + len(dots); n > o.MaxShapes {
		return nil, fmt.Errorf("%w: %d shapes (limit %d)", ErrTooLarge, n, o.MaxShapes)
	}
	shapes = cleanup(shapes, dots, sw, o)
	// back to image coordinates (remove the border, pixel centres)
	off := Point{float64(b.Min.X) - 1 + 0.5, float64(b.Min.Y) - 1 + 0.5}
	for i := range shapes {
		s := &shapes[i]
		s.P0 = add(s.P0, off)
		s.P1 = add(s.P1, off)
		s.Center = add(s.Center, off)
		s.Width = sw
	}
	return &Result{Shapes: shapes, StrokeWidth: sw}, nil
}

func add(a, b Point) Point { return Point{a.X + b.X, a.Y + b.Y} }

func strokeWidth(bm []uint8, w, h int) float64 {
	var runs [64]int
	for y := 0; y < h; y++ {
		n := 0
		for x := 0; x < w; x++ {
			if bm[y*w+x] != 0 {
				n++
				continue
			}
			if n > 0 && n < 64 {
				runs[n]++
			}
			n = 0
		}
	}
	for x := 0; x < w; x++ {
		n := 0
		for y := 0; y < h; y++ {
			if bm[y*w+x] != 0 {
				n++
				continue
			}
			if n > 0 && n < 64 {
				runs[n]++
			}
			n = 0
		}
	}
	best := 1
	for i := 1; i < 64; i++ {
		if runs[i] > runs[best] {
			best = i
		}
	}
	return float64(best)
}

// smooth applies one pass of a 3x3 majority filter, which removes the
// single-pixel bumps that would become spurs after thinning.
func smooth(bm []uint8, w, h int) {
	out := make([]uint8, len(bm))
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			n := bm[i-w-1] + bm[i-w] + bm[i-w+1] + bm[i-1] + bm[i] + bm[i+1] + bm[i+w-1] + bm[i+w] + bm[i+w+1]
			if n >= 5 {
				out[i] = 1
			}
		}
	}
	copy(bm, out)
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
// they are round.
func findDots(bm []uint8, dt []int32, w, h int, sw float64) []Shape {
	lim := int32(math.Ceil(3 * math.Max(1.6, 1.25*sw)))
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
// (Zhang and Suen, 1984).
func thin(bm []uint8, w, h int) {
	var pts []int
	for i, v := range bm {
		if v != 0 {
			pts = append(pts, i)
		}
	}
	var del []int
	for changed := true; changed; {
		changed = false
		for step := 0; step < 2; step++ {
			del = del[:0]
			keep := pts[:0]
			for _, i := range pts {
				if bm[i] == 0 {
					continue
				}
				keep = append(keep, i)
				p2, p3, p4 := bm[i-w], bm[i-w+1], bm[i+1]
				p5, p6, p7 := bm[i+w+1], bm[i+w], bm[i+w-1]
				p8, p9 := bm[i-1], bm[i-w-1]
				b := p2 + p3 + p4 + p5 + p6 + p7 + p8 + p9
				if b < 2 || b > 6 {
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
			pts = keep
			for _, i := range del {
				bm[i] = 0
			}
			if len(del) > 0 {
				changed = true
			}
		}
	}
	// Remove staircase corners so every interior pixel has exactly two
	// neighbours: a pixel whose two 4-neighbours at a right angle are
	// both set is redundant if removing it keeps them connected.
	for _, i := range pts {
		if bm[i] == 0 {
			continue
		}
		n, e, s, wv := bm[i-w], bm[i+1], bm[i+w], bm[i-1]
		ne, se, sw2, nw := bm[i-w+1], bm[i+w+1], bm[i+w-1], bm[i-w-1]
		if (n == 1 && e == 1 && sw2 == 0 && s == 0 && wv == 0 && nw+se == 0) ||
			(e == 1 && s == 1 && nw == 0 && n == 0 && wv == 0 && ne+sw2 == 0) ||
			(s == 1 && wv == 1 && ne == 0 && n == 0 && e == 0 && nw+se == 0) ||
			(wv == 1 && n == 1 && se == 0 && s == 0 && e == 0 && ne+sw2 == 0) {
			bm[i] = 0
		}
	}
}

// findRings finds circles drawn with a stroke: round holes in the ink
// whose rim is inked all the way round. Small circles are found this
// way because thinning turns them into a few pixels on either side of
// a junction, too few to fit.
func findRings(bm []uint8, w, h int, sw float64) []Shape {
	seen := make([]bool, len(bm))
	var rings []Shape
	var stack []int
	maxArea := w * h / 4
	for i, v := range bm {
		if v != 0 || seen[i] {
			continue
		}
		stack = append(stack[:0], i)
		seen[i] = true
		var sx, sy, n float64
		border := false
		minX, minY, maxX, maxY := w, h, 0, 0
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := p%w, p/w
			if x == 0 || y == 0 || x == w-1 || y == h-1 {
				border = true
				continue
			}
			sx += float64(x)
			sy += float64(y)
			n++
			minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
			for _, q := range [4]int{p - 1, p + 1, p - w, p + w} {
				if !seen[q] && bm[q] == 0 {
					seen[q] = true
					stack = append(stack, q)
				}
			}
		}
		if border || n < 3 || int(n) > maxArea {
			continue
		}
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
