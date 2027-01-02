package ass

import "math"

// This file is a Go version of the stroker in libass' ass_outline.c (ISC
// licence, see NOTICE), whose comments explain the error estimates in full.
//
// It makes two outlines, the source moved outwards and inwards by the border,
// whose union (each filled by the nonzero rule) is every point nearer than
// the border to the source's contour. Distances are measured in a "normal
// space" scaled by the inverse border sizes, so the border may be wider in
// one direction. Lines move exactly. Splines move their control points and
// are split until the error is small enough.

type normal struct {
	v   dvec
	len float64
}

type stroker struct {
	out            [2]outline
	first          [2]int // where the last contours start
	xbord, ybord   float64
	xscale, yscale float64
	eps            int32

	start               bool // no point in this contour yet
	firstSkip, lastSkip int
	firstNormal         dvec
	lastNormal          dvec
	firstPoint          vec
	lastPoint           vec

	mergeCos, splitCos, minLen, errQ, errC, errA float64

	limit int // points left to make
}

// maxStrokeDepth bounds how often a spline is halved. Halving 2^30 units 31
// times leaves none; the bound is for numbers that aren't.
const maxStrokeDepth = 32

func dot(a, b dvec) float64   { return a.x*b.x + a.y*b.y }
func cross(a, b dvec) float64 { return a.x*b.y - a.y*b.x }
func length(a dvec) float64   { return math.Sqrt(a.x*a.x + a.y*a.y) }

func (s *stroker) emit(p vec, offs dvec, seg uint8, dir int) bool {
	dx, dy := int32(s.xbord*offs.x), int32(s.ybord*offs.y)
	if s.limit--; s.limit < 0 {
		return false
	}
	if dir&1 != 0 && !s.out[0].add(vec{p.x + dx, p.y + dy}, seg) {
		return false
	}
	return dir&2 == 0 || s.out[1].add(vec{p.x - dx, p.y - dy}, seg)
}

func (s *stroker) fixFirst(p vec, offs dvec, dir int) {
	dx, dy := int32(s.xbord*offs.x), int32(s.ybord*offs.y)
	if dir&1 != 0 && s.first[0] < len(s.out[0].pts) {
		s.out[0].pts[s.first[0]] = vec{p.x + dx, p.y + dy}
	}
	if dir&2 != 0 && s.first[1] < len(s.out[1].pts) {
		s.out[1].pts[s.first[1]] = vec{p.x - dx, p.y - dy}
	}
}

func (s *stroker) arcPart(p vec, n0, n1 dvec, mul []float64, dir int) bool {
	c := dvec{(n0.x + n1.x) * mul[len(mul)-1], (n0.y + n1.y) * mul[len(mul)-1]}
	if len(mul) > 1 {
		mul = mul[:len(mul)-1]
		return s.arcPart(p, n0, c, mul, dir) && s.arcPart(p, c, n1, mul, dir)
	}
	return s.emit(p, n0, segQuad, dir) && s.emit(p, c, 0, dir)
}

const maxSubdiv = 15

// arcMuls fills buf with the factors of arcPart's levels, the finest first.
func (s *stroker) arcMuls(buf *[maxSubdiv + 1]float64, c float64) []float64 {
	pos := maxSubdiv
	for c < s.splitCos && pos > 0 {
		buf[pos] = math.Sqrt(0.5) / math.Sqrt(1+c)
		c = (1 + c) * buf[pos]
		pos--
	}
	buf[pos] = 1 / (1 + c)
	return buf[pos:]
}

func (s *stroker) arc(p vec, n0, n1 dvec, c float64, dir int) bool {
	var buf [maxSubdiv + 1]float64
	if c >= 0 {
		return s.arcPart(p, n0, n1, s.arcMuls(&buf, c), dir)
	}
	mul := math.Sqrt(0.5) / math.Sqrt(1-c)
	if dir&2 != 0 {
		mul = -mul
	}
	mid := dvec{(n1.y - n0.y) * mul, (n0.x - n1.x) * mul}
	m := s.arcMuls(&buf, math.Sqrt(max(0, 0.5+0.5*c)))
	return s.arcPart(p, n0, mid, m, dir) && s.arcPart(p, mid, n1, m, dir)
}

func (s *stroker) circle(p vec, dir int) bool {
	var buf [maxSubdiv + 1]float64
	m := s.arcMuls(&buf, 0)
	n := [5]dvec{{1, 0}, {0, 1}, {-1, 0}, {0, -1}, {1, 0}}
	for i := range 4 {
		if !s.arcPart(p, n[i], n[i+1], m, dir) {
			return false
		}
	}
	return true
}

// startSegment begins a segment, with a round cap where the direction turns.
func (s *stroker) startSegment(p vec, n dvec, dir int) bool {
	if s.start {
		s.start = false
		s.firstSkip, s.lastSkip = 0, 0
		s.firstNormal, s.lastNormal = n, n
		s.firstPoint = p
		return true
	}
	prev := s.lastNormal
	c := dot(prev, n)
	if c > s.mergeCos {
		mul := 1 / (1 + c)
		s.lastNormal = dvec{(prev.x + n.x) * mul, (prev.y + n.y) * mul}
		return true
	}
	s.lastNormal = n
	skip := 2
	if cross(prev, n) < 0 {
		skip = 1
	}
	if dir&skip != 0 {
		if !s.emit(p, prev, segLine, ^s.lastSkip&skip) || !s.emit(p, dvec{}, segLine, skip) {
			return false
		}
	}
	s.lastSkip = skip
	dir &^= skip
	return dir == 0 || s.arc(p, prev, n, c, dir)
}

func (s *stroker) emitFirst(p vec, seg uint8, dir int) bool {
	s.lastSkip &^= dir
	return s.emit(p, s.lastNormal, seg, dir)
}

func (s *stroker) skip(p vec, dir int, first bool) bool {
	if first {
		s.firstSkip |= dir
	} else if !s.emit(p, s.lastNormal, segLine, ^s.lastSkip&dir) {
		return false
	}
	s.lastSkip |= dir
	return true
}

func (s *stroker) near(a, b vec) bool {
	dx, dy := a.x-b.x, a.y-b.y
	return dx > -s.eps && dx < s.eps && dy > -s.eps && dy < s.eps
}

func (s *stroker) deriv(a, b vec) dvec {
	return dvec{float64(b.y-a.y) * s.yscale, -float64(b.x-a.x) * s.xscale}
}

func unit(d dvec) normal {
	l := length(d)
	k := 1 / l
	return normal{dvec{d.x * k, d.y * k}, l}
}

func (s *stroker) line(p vec, dir int) bool {
	if s.near(p, s.lastPoint) {
		return true
	}
	n := unit(s.deriv(s.lastPoint, p)).v
	if !s.startSegment(s.lastPoint, n, dir) || !s.emitFirst(s.lastPoint, segLine, dir) {
		return false
	}
	s.lastNormal, s.lastPoint = n, p
	return true
}

func (s *stroker) quadError(c, sn float64, n *[2]normal) (dvec, bool) {
	if !((3+c)*(3+c) < s.errQ*(1+c)) {
		return dvec{}, false
	}
	mul := 1 / (1 + c)
	l0, l1 := 2*n[0].len, 2*n[1].len
	dot0, crs0 := l0+n[1].len*c, (l0*mul-n[1].len)*sn
	dot1, crs1 := l1+n[0].len*c, (l1*mul-n[0].len)*sn
	if !(math.Abs(crs0) < s.errA*dot0 && math.Abs(crs1) < s.errA*dot1) {
		return dvec{}, false
	}
	return dvec{(n[0].v.x + n[1].v.x) * mul, (n[0].v.y + n[1].v.y) * mul}, true
}

func mid(a, b dvec) dvec  { return dvec{(a.x + b.x) / 2, (a.y + b.y) / 2} }
func half(a dvec) dvec    { return dvec{a.x / 2, a.y / 2} }
func plus(a, b dvec) dvec { return dvec{a.x + b.x, a.y + b.y} }

func (s *stroker) quadPart(p *[3]vec, d *[2]dvec, n *[2]normal, dir int, first bool, depth int) bool {
	if depth > maxStrokeDepth {
		return false
	}
	c, sn := dot(n[0].v, n[1].v), cross(n[0].v, n[1].v)
	check, skip := dir, 2
	if sn < 0 {
		skip = 1
	}
	if dir&skip != 0 {
		abs := math.Abs(sn)
		f0, f1 := n[0].len*c+n[1].len, n[1].len*c+n[0].len
		g0, g1 := n[0].len*abs, n[1].len*abs
		if f0 < abs && f1 < abs {
			if d2 := (f0*n[1].len + f1*n[0].len) / 2; d2 < g0 && d2 < g1 {
				if !s.skip(p[0], skip, first) || !s.skipCurve(p[0], p[2], n[0].v, f0, f1, abs, skip) {
					return false
				}
				if dir &^= skip; dir == 0 {
					s.lastNormal = n[1].v
					return true
				}
			}
			check ^= skip
		} else if c+g0 < 1 && c+g1 < 1 {
			check ^= skip
		}
	}
	if check != 0 {
		if r, ok := s.quadError(c, sn, n); ok {
			if !s.emitFirst(p[0], segQuad, check) || !s.emit(p[1], r, 0, check) {
				return false
			}
			if dir &^= check; dir == 0 {
				s.lastNormal = n[1].v
				return true
			}
		}
	}

	a := vec{p[0].x + p[1].x, p[0].y + p[1].y}
	b := vec{p[1].x + p[2].x, p[1].y + p[2].y}
	m := vec{(a.x + b.x + 2) >> 2, (a.y + b.y + 2) >> 2}
	d0, d2 := half(d[0]), half(d[1])
	d1 := mid(d0, d2)
	if length(d1) < s.minLen {
		if !s.emitFirst(p[0], segLine, dir) || !s.startSegment(m, n[1].v, dir) {
			return false
		}
		s.lastSkip &^= dir
		return s.emit(m, n[1].v, segLine, dir)
	}
	nm := unit(d1)
	return s.quadPart(&[3]vec{p[0], {a.x >> 1, a.y >> 1}, m}, &[2]dvec{d0, d1},
		&[2]normal{{n[0].v, n[0].len / 2}, nm}, dir, first, depth+1) &&
		s.quadPart(&[3]vec{m, {b.x >> 1, b.y >> 1}, p[2]}, &[2]dvec{d1, d2},
			&[2]normal{nm, {n[1].v, n[1].len / 2}}, dir, false, depth+1)
}

// skipCurve replaces a curve whose offset would cross itself by lines.
func (s *stroker) skipCurve(p0, p1 vec, n dvec, f0, f1, abs float64, skip int) bool {
	if f0 < 0 || f1 < 0 {
		return s.emit(p0, dvec{}, segLine, skip) && s.emit(p1, dvec{}, segLine, skip)
	}
	mul := f0 / abs
	return s.emit(p0, dvec{n.x * mul, n.y * mul}, segLine, skip)
}

func (s *stroker) quad(p1, p2 vec, dir int) bool {
	if s.near(p1, s.lastPoint) || s.near(p2, p1) {
		return s.line(p2, dir)
	}
	p := [3]vec{s.lastPoint, p1, p2}
	s.lastPoint = p2
	d := [2]dvec{s.deriv(p[0], p1), s.deriv(p1, p2)}
	n := [2]normal{unit(d[0]), unit(d[1])}
	first := s.start
	return s.startSegment(p[0], n[0].v, dir) && s.quadPart(&p, &d, &n, dir, first, 0)
}

const (
	flagIntersection = 1 << iota
	flagZero0
	flagZero1
	flagClip0
	flagClip1
	flagDir2

	flagCount        = 6
	maskIntersection = flagIntersection << flagCount
	maskZero0        = flagZero0 << flagCount
	maskZero1        = flagZero1 << flagCount
	maskClip0        = flagClip0 << flagCount
	maskClip1        = flagClip1 << flagCount
)

// cubicError finds the best offsets of the middle control points. It returns
// the outlines for which they are good enough.
func (s *stroker) cubicError(c, sn float64, dc, ds *[2]float64, n *[2]normal, flags, dir int) (res [2]dvec, good int) {
	t := (ds[0] + ds[1]) / (dc[0] + dc[1])
	c1, ss := 1+c, sn*sn
	ts, tt := t*sn, t*t
	ttc := tt * c1
	ttcc := ttc * c1

	const w = 0.4
	f0 := [3]float64{
		10*w*(c-1) + 9*w*tt*c,
		2*(c-1) + 3*tt + 2*ts,
		2*(c-1) + 3*tt - 2*ts,
	}
	f1 := [3]float64{
		18 * w * (ss - ttc*c),
		2*ss - 6*ttc - 2*ts*(c+4),
		2*ss - 6*ttc + 2*ts*(c+4),
	}
	f2 := [3]float64{
		9 * w * (ttcc - ss) * c,
		3*ss + 3*ttcc + 6*ts*c1,
		3*ss + 3*ttcc - 6*ts*c1,
	}
	var aa, ab float64
	ch := math.Sqrt(c1 / 2)
	inv := 1.5 * ch * (ch + 1)
	for i := range 3 {
		a := 2*f2[i] + f1[i]*inv
		b := f2[i] - f0[i]*inv*inv
		aa += a * a
		ab += a * b
	}
	ro := ab / (aa*inv + 1e-9)
	var err2 float64
	for i := range 3 {
		e := f0[i] + ro*(f1[i]+ro*f2[i])
		err2 += e * e
	}
	if !(err2 < s.errC) {
		return res, 0
	}
	r := ro*c1 - 1
	ro0, ro1 := t*r-ro*sn, t*r+ro*sn

	check := 1
	if flags&flagDir2 != 0 {
		check = 2
	}
	if dir&check != 0 {
		ts, t0, t1 := sn, ro0, ro1
		if flags&flagDir2 != 0 {
			ts, t0, t1 = -ts, -t0, -t1
		}
		f := 0
		if 2*ts*r < dc[0]+dc[1] {
			f |= flagIntersection
		}
		if n[0].len-t0 < 0 {
			f |= flagZero0
		}
		if n[1].len+t1 < 0 {
			f |= flagZero1
		}
		if n[0].len+dc[0]+ts-t1*c < 0 {
			f |= flagClip0
		}
		if n[1].len+dc[1]+ts+t0*c < 0 {
			f |= flagClip1
		}
		if (f^flags)&(flags>>flagCount) != 0 {
			if dir &^= check; dir == 0 {
				return res, 0
			}
		}
	}

	d0c, d0s, d1c, d1s := 2*dc[0], 2*ds[0], 2*dc[1], 2*ds[1]
	dot0, crs0 := d0c+3*n[0].len, d0s+3*ro0*n[0].len
	dot1, crs1 := d1c+3*n[1].len, d1s+3*ro1*n[1].len
	if !(math.Abs(crs0) < s.errA*dot0 && math.Abs(crs1) < s.errA*dot1) {
		return res, 0
	}
	cl0, sl0 := c*n[0].len, sn*n[0].len
	cl1, sl1 := c*n[1].len, -sn*n[1].len
	dot0 = d0c - ro0*d0s + cl0 + ro1*sl0 + cl1/3
	dot1 = d1c - ro1*d1s + cl1 + ro0*sl1 + cl0/3
	crs0 = d0s + ro0*d0c - sl0 + ro1*cl0 - sl1/3
	crs1 = d1s + ro1*d1c - sl1 + ro0*cl1 - sl0/3
	if !(math.Abs(crs0) < s.errA*dot0 && math.Abs(crs1) < s.errA*dot1) {
		return res, 0
	}
	res[0] = dvec{n[0].v.x + n[0].v.y*ro0, n[0].v.y - n[0].v.x*ro0}
	res[1] = dvec{n[1].v.x + n[1].v.y*ro1, n[1].v.y - n[1].v.x*ro1}
	return res, dir
}

func (s *stroker) cubicPart(p *[4]vec, d *[3]dvec, n *[2]normal, dir int, first bool, depth int) bool {
	if depth > maxStrokeDepth {
		return false
	}
	c, sn := dot(n[0].v, n[1].v), cross(n[0].v, n[1].v)
	dc := [2]float64{dot(n[0].v, d[1]), dot(n[1].v, d[1])}
	ds := [2]float64{cross(n[0].v, d[1]), cross(n[1].v, d[1])}
	f0, f1 := n[0].len*c+n[1].len+dc[1], n[1].len*c+n[0].len+dc[0]
	g0, g1 := n[0].len*sn-ds[1], n[1].len*sn+ds[0]
	abs := sn
	check, skip := dir, 2
	flags := flagIntersection | flagDir2
	if sn < 0 {
		abs, skip, flags = -sn, 1, 0
		g0, g1 = -g0, -g1
	}

	if !(dc[0]+dc[1] > 0) {
		check = 0
	} else if dir&skip != 0 {
		if f0 < abs && f1 < abs {
			d2 := (f0+dc[1])*n[1].len + (f1+dc[0])*n[0].len
			d2 = (d2 + dot(d[1], d[1])) / 2
			if d2 < g0 && d2 < g1 {
				q := math.Sqrt(d2 / (2 - d2))
				h0, h1 := (f0*q+g0)*n[1].len, (f1*q+g1)*n[0].len
				q *= (4.0 / 3) * d2
				if h0 > q && h1 > q {
					if !s.skip(p[0], skip, first) || !s.skipCurve(p[0], p[3], n[0].v, f0, f1, abs, skip) {
						return false
					}
					if dir &^= skip; dir == 0 {
						s.lastNormal = n[1].v
						return true
					}
				}
			}
			check ^= skip
		} else {
			if ds[0] < 0 {
				flags ^= maskIntersection
			}
			if ds[1] < 0 {
				flags ^= maskIntersection | flagIntersection
			}
			parallel := flags&maskIntersection != 0
			bad := 1
			if parallel {
				bad = 0
			}
			if c+g0 < 1 {
				if parallel {
					flags ^= maskZero0 | flagZero0
					if c < 0 {
						flags ^= maskClip0
					}
					if f0 > abs {
						flags ^= flagZero0 | flagClip0
					}
				}
				bad++
			} else {
				flags ^= maskIntersection | flagIntersection
				if !parallel {
					flags ^= maskZero0
					if c > 0 {
						flags ^= maskClip0
					}
				}
			}
			if c+g1 < 1 {
				if parallel {
					flags ^= maskZero1 | flagZero1
					if c < 0 {
						flags ^= maskClip1
					}
					if f1 > abs {
						flags ^= flagZero1 | flagClip1
					}
				}
				bad++
			} else {
				flags ^= maskIntersection
				if !parallel {
					flags ^= maskZero1
					if c > 0 {
						flags ^= maskClip1
					}
				}
			}
			if bad > 2 {
				check ^= skip
			}
		}
	}

	if check != 0 {
		r, good := s.cubicError(c, sn, &dc, &ds, n, flags, check)
		if good != 0 {
			if !s.emitFirst(p[0], segCubic, good) || !s.emit(p[1], r[0], 0, good) || !s.emit(p[2], r[1], 0, good) {
				return false
			}
			if dir &^= good; dir == 0 {
				s.lastNormal = n[1].v
				return true
			}
		}
	}

	split := func(a, b, c, d int32) (n1, n2, n3, n4, n5 int32) {
		n1, n5 = a+b, c+d
		m := b + c + 2
		n2, n4 = n1+m, m+n5
		n3 = (n2 + n4 - 1) >> 3
		return n1 >> 1, n2 >> 2, n3, n4 >> 2, n5 >> 1
	}
	var q [7]vec
	q[0], q[6] = p[0], p[3]
	q[1].x, q[2].x, q[3].x, q[4].x, q[5].x = split(p[0].x, p[1].x, p[2].x, p[3].x)
	q[1].y, q[2].y, q[3].y, q[4].y, q[5].y = split(p[0].y, p[1].y, p[2].y, p[3].y)

	var e [5]dvec
	e[0], e[4] = half(d[0]), half(d[2])
	m := half(d[1])
	e[1], e[3] = mid(e[0], m), mid(m, e[4])
	e[2] = mid(e[1], e[3])
	n0, n3 := normal{n[0].v, n[0].len / 2}, normal{n[1].v, n[1].len / 2}

	if length(e[2]) < s.minLen {
		e[1], e[3] = plus(e[1], e[2]), plus(e[3], e[2])
		e[2] = dvec{}
		n1, n2 := n[0], n[1]
		len1, len2 := length(e[1]), length(e[3])
		if !(len1 < s.minLen) {
			n1 = unit(e[1])
		}
		if !(len2 < s.minLen) {
			n2 = unit(e[3])
		}
		if len1 < s.minLen {
			if !s.emitFirst(q[0], segLine, dir) {
				return false
			}
		} else if !s.cubicPart((*[4]vec)(q[0:4]), (*[3]dvec)(e[0:3]), &[2]normal{n0, n1}, dir, first, depth+1) {
			return false
		}
		if !s.startSegment(q[2], n2.v, dir) {
			return false
		}
		if len2 < s.minLen {
			return s.emitFirst(q[3], segLine, dir)
		}
		return s.cubicPart((*[4]vec)(q[3:7]), (*[3]dvec)(e[2:5]), &[2]normal{n2, n3}, dir, false, depth+1)
	}
	nm := unit(e[2])
	return s.cubicPart((*[4]vec)(q[0:4]), (*[3]dvec)(e[0:3]), &[2]normal{n0, nm}, dir, first, depth+1) &&
		s.cubicPart((*[4]vec)(q[3:7]), (*[3]dvec)(e[2:5]), &[2]normal{nm, n3}, dir, false, depth+1)
}

func (s *stroker) cubic(p1, p2, p3 vec, dir int) bool {
	p := [4]vec{s.lastPoint, p1, p2, p3}
	// from and to are the ends of the first and last control leg that
	// aren't too short to have a direction.
	from, to := 1, 2
	if s.near(p1, p[0]) {
		if s.near(p2, p[0]) {
			return s.line(p3, dir)
		}
		from = 0
	}
	a := p[1]
	if from == 0 {
		a = p2
	}
	b := p[2]
	if s.near(p3, p2) {
		if s.near(p3, p1) {
			return s.line(p3, dir)
		}
		b = p1
		to = 3
	}
	if from == 0 && to == 3 {
		return s.line(p3, dir)
	}
	s.lastPoint = p3
	d := [3]dvec{s.deriv(p[0], a), s.deriv(p[from], p[to]), s.deriv(b, p3)}
	n := [2]normal{unit(d[0]), unit(d[2])}
	first := s.start
	return s.startSegment(p[0], n[0].v, dir) && s.cubicPart(&p, &d, &n, dir, first, 0)
}

func (s *stroker) closeContour(dir int) bool {
	if s.start {
		if dir == 3 {
			dir = 1
		}
		if !s.circle(s.lastPoint, dir) {
			return false
		}
	} else {
		if !s.line(s.firstPoint, dir) || !s.startSegment(s.firstPoint, s.firstNormal, dir) ||
			!s.emit(s.firstPoint, s.firstNormal, segLine, ^s.lastSkip&dir&s.firstSkip) {
			return false
		}
		if s.lastNormal != s.firstNormal {
			s.fixFirst(s.firstPoint, s.lastNormal, ^s.lastSkip&dir&^s.firstSkip)
		}
		s.start = true
	}
	for i := range s.out {
		if dir&(1<<i) != 0 {
			s.out[i].closeContour()
		}
		s.first[i] = len(s.out[i].pts)
	}
	return true
}

// stroke makes the two border outlines of o, whose contours must be closed,
// with an error of about eps and at most limit points, and returns how many it
// has made.
func (o *outline) stroke(xbord, ybord, eps int32, limit int) (a, b *outline, made int, ok bool) {
	rad := max(xbord, ybord)
	if rad < eps || rad > outlineMax {
		return nil, nil, 0, false
	}
	rel := float64(eps) / float64(rad)
	e := math.Sqrt(2 * rel)
	s := &stroker{
		xbord: float64(xbord), ybord: float64(ybord),
		xscale: 1 / float64(max(eps, xbord)), yscale: 1 / float64(max(eps, ybord)),
		eps:      eps,
		start:    true,
		mergeCos: 1 - rel,
		splitCos: 1 + 8*rel - 4*(1+rel)*e,
		minLen:   rel / 4,
		errQ:     8 * (1 + rel) * (1 + rel),
		errC:     390 * rel * rel,
		errA:     e,
		limit:    limit,
	}
	start, cur := 0, 0
	for _, seg := range o.segs {
		if start == cur {
			s.lastPoint = o.pts[start]
		}
		n := int(seg & segMask)
		cur += n
		end := cur
		if seg&segEnd != 0 {
			end, start = start, cur
		}
		switch n {
		case segLine:
			ok = s.line(o.pts[end], 3)
		case segQuad:
			ok = s.quad(o.pts[cur-1], o.pts[end], 3)
		case segCubic:
			ok = s.cubic(o.pts[cur-2], o.pts[cur-1], o.pts[end], 3)
		}
		if !ok || start == cur && !s.closeContour(3) {
			return nil, nil, limit - max(s.limit, 0), false
		}
	}
	return &s.out[0], &s.out[1], limit - s.limit, true
}
