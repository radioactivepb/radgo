package sfnt

import "fmt"

// xform is an affine transform for composite glyph components:
// (x, y) -> (a*x + c*y + e, b*x + d*y + f).
type xform struct{ a, b, c, d, e, f float32 }

var identityXform = xform{a: 1, d: 1}

func (t xform) apply(x, y float32) Point {
	return Point{t.a*x + t.c*y + t.e, t.b*x + t.d*y + t.f}
}

// then returns the transform that applies t first and u second.
func (t xform) then(u xform) xform {
	return xform{
		a: u.a*t.a + u.c*t.b, b: u.b*t.a + u.d*t.b,
		c: u.a*t.c + u.c*t.d, d: u.b*t.c + u.d*t.d,
		e: u.a*t.e + u.c*t.f + u.e, f: u.b*t.e + u.d*t.f + u.f,
	}
}

func (f *Font) glyfData(g int) data {
	var start, end int
	if f.locaLong {
		start, end = int(f.loca.u32(4*g)), int(f.loca.u32(4*g+4))
	} else {
		start, end = 2*int(f.loca.u16(2*g)), 2*int(f.loca.u16(2*g+2))
	}
	if end <= start {
		return nil // empty glyph, such as space
	}
	return f.glyf.slice(start, end-start)
}

const (
	// maxComponentDepth is HarfBuzz's nesting limit for composite glyphs.
	maxComponentDepth = 64
	// Nesting alone does not bound the work: a few hundred bytes of
	// composites that each repeat the one below a hundred times expand
	// to 100^8 component loads. Real glyphs use a handful of components
	// and at most a few thousand points.
	maxComponents   = 1 << 12
	maxGlyfSegments = 1 << 18
)

// glyfScratch holds buffers reused across glyph loads.
type glyfScratch struct {
	ends  []int
	flags []uint8
	pts   []glyfPoint
	vpts  []Point // a simple glyph's points and phantom points, varied
	comp  []Point // composite offsets and phantom points, a stack
	v     varScratch
}

// glyfLoader loads one TrueType glyph and its components.
type glyfLoader struct {
	f     *Font
	o     *Outline
	s     *glyfScratch
	vary  bool // apply gvar deltas
	work  int  // deltas applied, against maxGvarWork
	loads int  // glyphs visited so far
	// points is how many points and contours the simple glyphs had.
	points int
	// pts holds every point loaded so far, transformed, in glyf order:
	// point-matched components index into it.
	pts []Point
	// stack holds the glyphs being loaded, outermost first, so that a
	// component referring back to one of them is skipped as HarfBuzz
	// does.
	stack [maxComponentDepth + 1]int
}

// load appends glyph g, transformed by t, and returns its left and right
// phantom points' x: xMin minus the hmtx left side bearing, and that plus
// the hmtx advance, with their gvar deltas at an instance. For a
// composite with a USE_MY_METRICS component they are that component's,
// as HarfBuzz and FreeType take them. A glyph outside the font loads as
// empty, as in HarfBuzz.
func (l *glyfLoader) load(g, depth int, t xform) ([2]float32, error) {
	var ph [2]float32
	if depth > maxComponentDepth {
		return ph, fmt.Errorf("%w: composite glyphs nested too deeply", ErrMalformed)
	}
	if l.loads++; l.loads > maxComponents || len(l.o.Segments) > maxGlyfSegments {
		return ph, fmt.Errorf("%w: composite glyph too large", ErrMalformed)
	}
	l.stack[depth] = g
	lsb, _ := l.f.leftSideBearing(g)
	adv, _ := l.f.hmtxMetrics(GlyphID(g))
	var d data
	if g < l.f.numGlyphs {
		d = l.f.glyfData(g)
	}
	if d == nil {
		// An empty glyph, such as space, has only phantom points.
		ph = [2]float32{float32(-lsb), float32(adv - lsb)}
		if l.vary && g < l.f.numGlyphs {
			pp := [4]Point{{X: ph[0]}, {X: ph[1]}}
			if err := l.f.applyGvar(g, pp[:], nil, &l.s.v, &l.work); err != nil {
				return ph, err
			}
			ph = [2]float32{pp[0].X, pp[1].X}
		}
		return ph, nil
	}
	if len(d) < 10 {
		return ph, fmt.Errorf("%w: glyph %d header", ErrMalformed, g)
	}
	left := int(d.i16(2)) - lsb
	ph = [2]float32{float32(left), float32(left + adv)}
	n := int(d.i16(0))
	if n >= 0 {
		return simpleGlyph(d, g, n, l, t, ph)
	}
	return l.compositeGlyph(d, g, ph, depth, t)
}

const (
	flagOnCurve = 1 << 0
	flagXShort  = 1 << 1
	flagYShort  = 1 << 2
	flagRepeat  = 1 << 3
	flagXSame   = 1 << 4 // or positive short x
	flagYSame   = 1 << 5 // or positive short y
)

type glyfPoint struct {
	x, y float32
	on   bool
}

func simpleGlyph(d data, g, nContours int, l *glyfLoader, t xform, ph [2]float32) ([2]float32, error) {
	o, sc := l.o, l.s
	if 10+2*nContours+2 > len(d) {
		return ph, fmt.Errorf("%w: glyph contours", ErrMalformed)
	}
	ends := grow(sc.ends, nContours)
	sc.ends = ends
	nPoints := 0
	for i := range ends {
		ends[i] = int(d.u16(10 + 2*i))
		if ends[i] < nPoints-1 {
			return ph, fmt.Errorf("%w: contour end points out of order", ErrMalformed)
		}
		nPoints = ends[i] + 1
	}
	off := 10 + 2*nContours
	insLen := int(d.u16(off))
	off += 2 + insLen
	if nPoints > len(d) { // every point needs at least one flag byte
		return ph, fmt.Errorf("%w: too many points", ErrMalformed)
	}
	l.points += nPoints + nContours
	flags := grow(sc.flags, nPoints)
	sc.flags = flags
	for i := 0; i < nPoints; {
		if off >= len(d) {
			return ph, fmt.Errorf("%w: glyph flags", ErrMalformed)
		}
		fl := d[off]
		off++
		flags[i] = fl
		i++
		if fl&flagRepeat != 0 {
			if off >= len(d) {
				return ph, fmt.Errorf("%w: glyph flags", ErrMalformed)
			}
			r := int(d[off])
			off++
			for ; r > 0 && i < nPoints; r-- {
				flags[i] = fl
				i++
			}
		}
	}
	pts := grow(sc.pts, nPoints)
	sc.pts = pts
	var v int
	for i, fl := range flags {
		switch {
		case fl&flagXShort != 0:
			dx := int(d.u8(off))
			off++
			if fl&flagXSame == 0 {
				dx = -dx
			}
			v += dx
		case fl&flagXSame == 0:
			v += int(d.i16(off))
			off += 2
		}
		pts[i].x = float32(v)
		pts[i].on = fl&flagOnCurve != 0
	}
	v = 0
	for i, fl := range flags {
		switch {
		case fl&flagYShort != 0:
			dy := int(d.u8(off))
			off++
			if fl&flagYSame == 0 {
				dy = -dy
			}
			v += dy
		case fl&flagYSame == 0:
			v += int(d.i16(off))
			off += 2
		}
		pts[i].y = float32(v)
	}
	if nPoints > 0 && off > len(d) {
		return ph, fmt.Errorf("%w: glyph coordinates", ErrMalformed)
	}
	if l.vary {
		vp := grow(sc.vpts, nPoints+4)
		sc.vpts = vp
		for i, p := range pts {
			vp[i] = Point{p.x, p.y}
		}
		vp[nPoints].X, vp[nPoints+1].X = ph[0], ph[1]
		if err := l.f.applyGvar(g, vp, ends, &sc.v, &l.work); err != nil {
			return ph, err
		}
		for i := range pts {
			pts[i].x, pts[i].y = vp[i].X, vp[i].Y
		}
		ph = [2]float32{vp[nPoints].X, vp[nPoints+1].X}
	}
	if nPoints == 0 {
		return ph, nil
	}
	if l.pts != nil {
		for _, p := range pts {
			l.pts = append(l.pts, t.apply(p.x, p.y))
		}
	}
	start := 0
	for _, end := range ends {
		contour(pts[start:end+1], o, t)
		start = end + 1
	}
	return ph, nil
}

// contour converts one TrueType contour, with its implied on-curve
// midpoints between consecutive off-curve points, to segments.
func contour(pts []glyfPoint, o *Outline, t xform) {
	n := len(pts)
	if n == 0 {
		return
	}
	at := func(i int) glyfPoint { return pts[(i%n+n)%n] }
	tp := func(p glyfPoint) Point { return t.apply(p.x, p.y) }
	mid := func(a, b glyfPoint) glyfPoint { return glyfPoint{(a.x + b.x) / 2, (a.y + b.y) / 2, true} }

	// Start at an on-curve point, or at the midpoint of the first two
	// off-curve points when the contour has none.
	first := -1
	for i, p := range pts {
		if p.on {
			first = i
			break
		}
	}
	var startPt glyfPoint
	if first < 0 {
		startPt = mid(pts[0], at(1))
		first = 0
		o.moveTo(tp(startPt))
		// Every point is a control point, and each curve ends halfway to
		// the next one. The last curve's control is pts[0] again, which
		// brings the contour back to where it started.
		for i := 1; i <= n; i++ {
			c := at(i)
			end := mid(c, at(i+1))
			if i == n {
				end = startPt
			}
			o.quadTo(tp(c), tp(end))
		}
		return
	}
	startPt = pts[first]
	o.moveTo(tp(startPt))
	var ctrl glyfPoint
	haveCtrl := false
	// k == n revisits the start point, closing the contour.
	for k := 1; k <= n; k++ {
		p := at(first + k)
		switch {
		case !p.on:
			if haveCtrl {
				o.quadTo(tp(ctrl), tp(mid(ctrl, p)))
			}
			ctrl, haveCtrl = p, true
		case haveCtrl:
			o.quadTo(tp(ctrl), tp(p))
			haveCtrl = false
		case k < n:
			o.lineTo(tp(p)) // the closing line back to the start is implicit
		}
	}
}

const (
	compArgWords    = 0x0001
	compArgsXY      = 0x0002
	compScale       = 0x0008
	compMore        = 0x0020
	compXYScale     = 0x0040
	compTwoByTwo    = 0x0080
	compUseMetrics  = 0x0200
	compScaledOff   = 0x0800
	compUnscaledOff = 0x1000
)

// compRecord is one component record of a composite glyph.
type compRecord struct {
	flags  uint16
	gid    int
	a1, a2 int
	ct     xform // the scale or 2x2 part only
}

// nextComponent parses the component record at off, returning the offset
// of the next one, or false when the record does not fit, which ends the
// glyph, as in HarfBuzz.
func nextComponent(d data, off int) (compRecord, int, bool) {
	var c compRecord
	if off+4 > len(d) {
		return c, off, false
	}
	c.flags = d.u16(off)
	c.gid = int(d.u16(off + 2))
	size := 4 + 2
	if c.flags&compArgWords != 0 {
		size = 4 + 4
	}
	switch {
	case c.flags&compScale != 0:
		size += 2
	case c.flags&compXYScale != 0:
		size += 4
	case c.flags&compTwoByTwo != 0:
		size += 8
	}
	if off+size > len(d) {
		return c, off, false
	}
	rec := d[off : off+size]
	switch {
	case c.flags&compArgWords != 0 && c.flags&compArgsXY != 0:
		c.a1, c.a2 = int(rec.i16(4)), int(rec.i16(6))
	case c.flags&compArgWords != 0:
		c.a1, c.a2 = int(rec.u16(4)), int(rec.u16(6))
	case c.flags&compArgsXY != 0:
		c.a1, c.a2 = int(int8(rec[4])), int(int8(rec[5]))
	default:
		c.a1, c.a2 = int(rec[4]), int(rec[5])
	}
	c.ct = identityXform
	f2d14 := func(o int) float32 { return float32(rec.i16(o)) / 16384 }
	m := 6
	if c.flags&compArgWords != 0 {
		m = 8
	}
	switch {
	case c.flags&compScale != 0:
		s := f2d14(m)
		c.ct.a, c.ct.d = s, s
	case c.flags&compXYScale != 0:
		c.ct.a, c.ct.d = f2d14(m), f2d14(m+2)
	case c.flags&compTwoByTwo != 0:
		c.ct.a, c.ct.b, c.ct.c, c.ct.d = f2d14(m), f2d14(m+2), f2d14(m+4), f2d14(m+6)
	}
	return c, off + size, true
}

// compositeGlyph loads the components of composite glyph g whose own
// phantom points are ph, and returns the glyph's phantom points.
func (l *glyfLoader) compositeGlyph(d data, g int, ph [2]float32, depth int, t xform) ([2]float32, error) {
	start := len(l.pts) // this glyph's points begin here
	// At an instance, gvar moves each component's offset (one point per
	// component record) and the phantom points.
	base := len(l.s.comp)
	defer func() { l.s.comp = l.s.comp[:base] }()
	if l.vary {
		n := 0
		for off, ok := 10, true; ; n++ {
			var c compRecord
			if c, off, ok = nextComponent(d, off); !ok {
				break
			}
			if c.flags&compMore == 0 {
				n++
				break
			}
		}
		for range n + 4 {
			l.s.comp = append(l.s.comp, Point{})
		}
		pp := l.s.comp[base:]
		pp[n].X, pp[n+1].X = ph[0], ph[1]
		if err := l.f.applyGvar(g, pp, nil, &l.s.v, &l.work); err != nil {
			return ph, err
		}
		ph = [2]float32{pp[n].X, pp[n+1].X}
	}
	for off, k := 10, 0; ; k++ {
		c, next, ok := nextComponent(d, off)
		if !ok {
			return ph, nil
		}
		off = next
		ct := c.ct
		if c.flags&compArgsXY != 0 {
			dx, dy := float32(c.a1), float32(c.a2)
			if l.vary {
				p := l.s.comp[base+k]
				dx, dy = dx+p.X, dy+p.Y
			}
			if c.flags&compScaledOff != 0 && c.flags&compUnscaledOff == 0 {
				p := Point{ct.a*dx + ct.c*dy, ct.b*dx + ct.d*dy}
				dx, dy = p.X, p.Y
			}
			ct.e, ct.f = dx, dy
		}
		if !l.onStack(c.gid, depth) {
			segs, pts := len(l.o.Segments), len(l.pts)
			p, err := l.load(c.gid, depth+1, ct.then(t))
			if err != nil {
				return ph, err
			}
			if c.flags&compUseMetrics != 0 {
				ph = p
			}
			// Point matching: move the component so that its point a2
			// lands on point a1 of the glyph so far. The points are
			// already transformed, and so is the difference.
			a1, a2 := c.a1, c.a2
			if c.flags&compArgsXY == 0 && a1 < len(l.pts)-start && a2 < len(l.pts)-pts {
				p1, p2 := l.pts[start+a1], l.pts[pts+a2]
				l.translate(segs, pts, p1.X-p2.X, p1.Y-p2.Y)
			}
		}
		if c.flags&compMore == 0 {
			return ph, nil
		}
	}
}

// onStack reports whether glyph g is a component being loaded at a depth
// up to depth. Like HarfBuzz's decycler, it leaves out the glyph asked
// for, so a glyph that contains itself is drawn once more, inside itself,
// before the reference is skipped.
func (l *glyfLoader) onStack(g, depth int) bool {
	for _, s := range l.stack[1 : depth+1] {
		if s == g {
			return true
		}
	}
	return false
}

// translate moves the segments and points loaded since segs and pts.
func (l *glyfLoader) translate(segs, pts int, dx, dy float32) {
	if dx == 0 && dy == 0 {
		return
	}
	for i := range l.o.Segments[segs:] {
		a := &l.o.Segments[segs+i].Args
		for j := range a {
			a[j].X += dx
			a[j].Y += dy
		}
	}
	for i := range l.pts[pts:] {
		l.pts[pts+i].X += dx
		l.pts[pts+i].Y += dy
	}
}
