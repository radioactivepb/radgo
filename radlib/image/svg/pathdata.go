package svg

import (
	"math"
	"strconv"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// ParsePathData parses SVG path data (the d attribute). As SVG
// requires, a path with an error renders up to the error: the
// returned path holds the commands before it, and ok is false.
func ParsePathData(d string) (p *gfx.Path, ok bool) {
	p, _, ok = parsePath(d, false)
	return p, ok
}

// A segment is one path command, for placing markers: a moveto, a
// closepath, or a curve from P0 to P3 whose tangents at the ends point
// toward P1 and away from P2 (lines have P1 = P3 and P2 = P0).
type segment struct {
	kind           byte // 'M', 'C' or 'Z'
	p0, p1, p2, p3 gfx.Point
}

// parsePath parses path data, and also lists its segments when segs is
// set.
func parsePath(d string, wantSegs bool) (p *gfx.Path, segs []segment, ok bool) {
	p = gfx.NewPath()
	seg := func(kind byte, p0, p1, p2, p3 gfx.Point) {
		if wantSegs {
			segs = append(segs, segment{kind, p0, p1, p2, p3})
		}
	}
	s := &numScanner{s: d}
	var (
		cmd                byte
		cur, start, ctrl   gfx.Point
		lastCmd            byte
		haveCurrent, first = false, true
		closed             bool
	)
	for {
		s.skipSpace()
		if s.done() {
			return p, segs, true
		}
		c := s.s[s.i]
		if isCommand(c) {
			cmd = c
			s.i++
		} else if cmd == 0 || (!isNumStart(c)) {
			return p, segs, false
		} else if cmd == 'M' {
			cmd = 'L' // extra coordinates after a moveto are lineto
		} else if cmd == 'm' {
			cmd = 'l'
		} else if cmd == 'Z' || cmd == 'z' {
			return p, segs, false
		}
		if first && cmd != 'M' && cmd != 'm' {
			return p, segs, false
		}
		first = false
		if closed && cmd != 'M' && cmd != 'm' && cmd != 'Z' && cmd != 'z' {
			p.MoveTo(start.X, start.Y)
			seg('M', start, start, start, start)
		}
		closed = false
		rel := cmd >= 'a'
		var base gfx.Point
		if rel {
			base = cur
		}
		// A comma may follow any number, also the last before the numbers
		// of the same command again ("c1,1 2,2 3,3,1,1 2,2 3,3"). As in
		// browsers it may stand before the next command too.
		num := func() (float64, bool) {
			s.skipSpace()
			f, ok := s.number()
			s.skipSep()
			return f, ok
		}
		flag := func() (bool, bool) {
			s.skipSpace()
			f, ok := s.flag()
			s.skipSep()
			return f, ok
		}
		pt := func() (gfx.Point, bool) {
			x, ok1 := num()
			y, ok2 := num()
			return gfx.Point{X: base.X + x, Y: base.Y + y}, ok1 && ok2
		}
		switch cmd {
		case 'M', 'm':
			q, ok := pt()
			if !ok {
				return p, segs, false
			}
			p.MoveTo(q.X, q.Y)
			seg('M', q, q, q, q)
			cur, start, haveCurrent = q, q, true
			ctrl = cur
		case 'L', 'l':
			q, ok := pt()
			if !ok {
				return p, segs, false
			}
			p.LineTo(q.X, q.Y)
			seg('C', cur, q, cur, q)
			cur, ctrl = q, q
		case 'H', 'h':
			x, ok := num()
			if !ok {
				return p, segs, false
			}
			q := gfx.Point{X: base.X + x, Y: cur.Y}
			seg('C', cur, q, cur, q)
			cur = q
			p.LineTo(cur.X, cur.Y)
			ctrl = cur
		case 'V', 'v':
			y, ok := num()
			if !ok {
				return p, segs, false
			}
			q := gfx.Point{X: cur.X, Y: base.Y + y}
			seg('C', cur, q, cur, q)
			cur = q
			p.LineTo(cur.X, cur.Y)
			ctrl = cur
		case 'C', 'c':
			c1, ok1 := pt()
			c2, ok2 := pt()
			q, ok3 := pt()
			if !(ok1 && ok2 && ok3) {
				return p, segs, false
			}
			p.CubicTo(c1.X, c1.Y, c2.X, c2.Y, q.X, q.Y)
			seg('C', cur, c1, c2, q)
			cur, ctrl = q, c2
		case 'S', 's':
			c1 := cur
			if lastCmd == 'C' || lastCmd == 'c' || lastCmd == 'S' || lastCmd == 's' {
				c1 = gfx.Point{X: 2*cur.X - ctrl.X, Y: 2*cur.Y - ctrl.Y}
			}
			c2, ok1 := pt()
			q, ok2 := pt()
			if !(ok1 && ok2) {
				return p, segs, false
			}
			p.CubicTo(c1.X, c1.Y, c2.X, c2.Y, q.X, q.Y)
			seg('C', cur, c1, c2, q)
			cur, ctrl = q, c2
		case 'Q', 'q':
			c1, ok1 := pt()
			q, ok2 := pt()
			if !(ok1 && ok2) {
				return p, segs, false
			}
			p.QuadTo(c1.X, c1.Y, q.X, q.Y)
			seg('C', cur, c1, c1, q)
			cur, ctrl = q, c1
		case 'T', 't':
			c1 := cur
			if lastCmd == 'Q' || lastCmd == 'q' || lastCmd == 'T' || lastCmd == 't' {
				c1 = gfx.Point{X: 2*cur.X - ctrl.X, Y: 2*cur.Y - ctrl.Y}
			}
			q, ok := pt()
			if !ok {
				return p, segs, false
			}
			p.QuadTo(c1.X, c1.Y, q.X, q.Y)
			seg('C', cur, c1, c1, q)
			cur, ctrl = q, c1
		case 'A', 'a':
			rx, ok1 := num()
			ry, ok2 := num()
			rot, ok3 := num()
			large, ok4 := flag()
			sweep, ok5 := flag()
			q, ok6 := pt()
			if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6) {
				return p, segs, false
			}
			if t0, t1, drawn := arcTo(p, cur, q, rx, ry, rot, large, sweep); drawn {
				seg('C', cur, t0, t1, q)
			}
			cur, ctrl = q, q
		case 'Z', 'z':
			if haveCurrent {
				p.Close()
				seg('Z', cur, start, cur, start)
				closed = true
			}
			cur, ctrl = start, start
		}
		lastCmd = cmd
	}
}

func isCommand(c byte) bool {
	switch c {
	case 'M', 'm', 'L', 'l', 'H', 'h', 'V', 'v', 'C', 'c', 'S', 's', 'Q', 'q', 'T', 't', 'A', 'a', 'Z', 'z':
		return true
	}
	return false
}

func isNumStart(c byte) bool {
	return c == '+' || c == '-' || c == '.' || (c >= '0' && c <= '9')
}

// arcTo appends an SVG elliptical arc as cubic Béziers (SVG 2
// appendix B.2.4 conversion to center parameterization).
//
// It returns the first and last control points, which give the arc's
// tangents at its ends, and false when it adds nothing (the end points
// are the same).
func arcTo(p *gfx.Path, from, to gfx.Point, rx, ry, rotDeg float64, large, sweep bool) (c0, c1 gfx.Point, drawn bool) {
	if from == to {
		return
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		p.LineTo(to.X, to.Y)
		return to, from, true
	}
	phi := rotDeg * math.Pi / 180
	sin, cos := math.Sincos(phi)
	dx, dy := (from.X-to.X)/2, (from.Y-to.Y)/2
	x1 := cos*dx + sin*dy
	y1 := -sin*dx + cos*dy
	lambda := x1*x1/(rx*rx) + y1*y1/(ry*ry)
	if lambda > 1 {
		s := math.Sqrt(lambda)
		rx, ry = rx*s, ry*s
	}
	num := rx*rx*ry*ry - rx*rx*y1*y1 - ry*ry*x1*x1
	den := rx*rx*y1*y1 + ry*ry*x1*x1
	co := 0.0
	if den != 0 && num > 0 {
		co = math.Sqrt(num / den)
	}
	if large == sweep {
		co = -co
	}
	cx1 := co * rx * y1 / ry
	cy1 := -co * ry * x1 / rx
	cx := cos*cx1 - sin*cy1 + (from.X+to.X)/2
	cy := sin*cx1 + cos*cy1 + (from.Y+to.Y)/2
	angle := func(ux, uy, vx, vy float64) float64 {
		return math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
	}
	t1 := angle(1, 0, (x1-cx1)/rx, (y1-cy1)/ry)
	dt := angle((x1-cx1)/rx, (y1-cy1)/ry, (-x1-cx1)/rx, (-y1-cy1)/ry)
	if !sweep && dt > 0 {
		dt -= 2 * math.Pi
	} else if sweep && dt < 0 {
		dt += 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(dt) / (math.Pi / 2) * (1 - 1e-9)))
	if n < 1 {
		n = 1
	}
	step := dt / float64(n)
	k := 4.0 / 3 * math.Tan(step/4)
	ellipse := func(t float64) (x, y, ex, ey float64) {
		st, ct := math.Sincos(t)
		x = cx + rx*ct*cos - ry*st*sin
		y = cy + rx*ct*sin + ry*st*cos
		ex = -rx*st*cos - ry*ct*sin
		ey = -rx*st*sin + ry*ct*cos
		return
	}
	t := t1
	var c1last gfx.Point
	x0, y0, dx0, dy0 := ellipse(t)
	_ = x0
	_ = y0
	for i := 0; i < n; i++ {
		t2 := t + step
		x3, y3, dx3, dy3 := ellipse(t2)
		if i == n-1 {
			x3, y3 = to.X, to.Y
		}
		c1 := gfx.Point{X: x0 + k*dx0, Y: y0 + k*dy0}
		c2 := gfx.Point{X: x3 - k*dx3, Y: y3 - k*dy3}
		p.CubicTo(c1.X, c1.Y, c2.X, c2.Y, x3, y3)
		if i == 0 {
			c0 = c1
		}
		c1last = c2
		x0, y0, dx0, dy0 = x3, y3, dx3, dy3
		t = t2
	}
	return c0, c1last, true
}

// numScanner reads SVG number lists.
type numScanner struct {
	s string
	i int
}

func (s *numScanner) done() bool { return s.i >= len(s.s) }

func (s *numScanner) skipSpace() {
	for s.i < len(s.s) && isSpace(s.s[s.i]) {
		s.i++
	}
}

// skipSep skips whitespace and at most one comma.
func (s *numScanner) skipSep() {
	s.skipSpace()
	if s.i < len(s.s) && s.s[s.i] == ',' {
		s.i++
		s.skipSpace()
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

// number reads an SVG number.
func (s *numScanner) number() (float64, bool) {
	start := s.i
	i := s.i
	if i < len(s.s) && (s.s[i] == '+' || s.s[i] == '-') {
		i++
	}
	digits := 0
	for i < len(s.s) && s.s[i] >= '0' && s.s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s.s) && s.s[i] == '.' {
		i++
		for i < len(s.s) && s.s[i] >= '0' && s.s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0, false
	}
	if i < len(s.s) && (s.s[i] == 'e' || s.s[i] == 'E') {
		j := i + 1
		if j < len(s.s) && (s.s[j] == '+' || s.s[j] == '-') {
			j++
		}
		if j < len(s.s) && s.s[j] >= '0' && s.s[j] <= '9' {
			for j < len(s.s) && s.s[j] >= '0' && s.s[j] <= '9' {
				j++
			}
			i = j
		}
	}
	f, err := strconv.ParseFloat(s.s[start:i], 64)
	if err != nil && !isRangeErr(err) {
		return 0, false
	}
	s.i = i
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

func isRangeErr(err error) bool {
	ne, ok := err.(*strconv.NumError)
	return ok && ne.Err == strconv.ErrRange
}

// flag reads an arc flag, a single 0 or 1.
func (s *numScanner) flag() (bool, bool) {
	if s.i < len(s.s) && (s.s[s.i] == '0' || s.s[s.i] == '1') {
		s.i++
		return s.s[s.i-1] == '1', true
	}
	return false, false
}

// parseNumbers parses a list of numbers separated by whitespace and/or
// commas, stopping at the first error.
func parseNumbers(v string) ([]float64, bool) { return parseNumbersN(v, math.MaxInt) }

// parseNumbersN is parseNumbers reading at most limit numbers.
func parseNumbersN(v string, limit int) ([]float64, bool) {
	s := &numScanner{s: v}
	var out []float64
	s.skipSpace()
	for !s.done() && len(out) < limit {
		f, ok := s.number()
		if !ok {
			return out, false
		}
		out = append(out, f)
		s.skipSep()
	}
	return out, true
}
