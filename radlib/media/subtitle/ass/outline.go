package ass

import (
	"math"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// This file follows libass' ass_outline.c and ass_drawing.c (ISC licence, see
// NOTICE).

// Outlines are in 26.6 fixed point. A segment is a spline of order 1 to 3
// that owns as many points as its order and ends at the next segment's first
// point, or at the contour's first when it carries segEnd.
type vec struct{ x, y int32 }

type dvec struct{ x, y float64 }

const (
	segLine  = 1
	segQuad  = 2
	segCubic = 3
	segMask  = 3
	segEnd   = 4

	// outlineMax bounds every coordinate. Splitting a cubic needs
	// 8*outlineMax+4 to fit an int32.
	outlineMax = 1<<28 - 1
)

type outline struct {
	pts  []vec
	segs []uint8
}

type rect struct{ x0, y0, x1, y1 int32 }

func emptyRect() rect {
	return rect{math.MaxInt32, math.MaxInt32, math.MinInt32, math.MinInt32}
}

func (r *rect) add(p vec) {
	r.x0, r.y0 = min(r.x0, p.x), min(r.y0, p.y)
	r.x1, r.y1 = max(r.x1, p.x), max(r.y1, p.y)
}

func (r *rect) union(o rect) {
	r.x0, r.y0 = min(r.x0, o.x0), min(r.y0, o.y0)
	r.x1, r.y1 = max(r.x1, o.x1), max(r.y1, o.y1)
}

func (r rect) empty() bool { return r.x0 > r.x1 || r.y0 > r.y1 }

func inRange(p vec) bool {
	return p.x >= -outlineMax && p.x <= outlineMax && p.y >= -outlineMax && p.y <= outlineMax
}

// add appends a point, and a segment if seg isn't 0.
func (o *outline) add(p vec, seg uint8) bool {
	if !inRange(p) {
		return false
	}
	o.pts = append(o.pts, p)
	if seg != 0 {
		o.segs = append(o.segs, seg)
	}
	return true
}

func (o *outline) closeContour() {
	if n := len(o.segs); n > 0 {
		o.segs[n-1] |= segEnd
	}
}

func (o *outline) addRect(x0, y0, x1, y1 int32) {
	o.pts = append(o.pts, vec{x0, y0}, vec{x1, y0}, vec{x1, y1}, vec{x0, y1})
	o.segs = append(o.segs, segLine, segLine, segLine, segLine|segEnd)
}

func (o *outline) empty() bool { return o == nil || len(o.pts) == 0 }

func (o *outline) bounds() rect {
	r := emptyRect()
	for _, p := range o.pts {
		r.add(p)
	}
	return r
}

// scalePow2 scales by powers of two.
func (o *outline) scalePow2(sx, sy int) (*outline, bool) {
	fx, fy := math.Ldexp(1, sx), math.Ldexp(1, sy)
	r := &outline{pts: make([]vec, len(o.pts)), segs: o.segs}
	for i, p := range o.pts {
		x, y := math.Floor(float64(p.x)*fx), math.Floor(float64(p.y)*fy)
		if !(math.Abs(x) <= outlineMax && math.Abs(y) <= outlineMax) {
			return nil, false
		}
		r.pts[i] = vec{int32(x), int32(y)}
	}
	return r, true
}

type mat3 [3][3]float64

// transform applies a perspective transform.
func (o *outline) transform(m *mat3) (*outline, bool) {
	r := &outline{pts: make([]vec, len(o.pts)), segs: o.segs}
	for i, p := range o.pts {
		px, py := float64(p.x), float64(p.y)
		w := 1 / max(m[2][0]*px+m[2][1]*py+m[2][2], 0.1)
		x := (m[0][0]*px + m[0][1]*py + m[0][2]) * w
		y := (m[1][0]*px + m[1][1]*py + m[1][2]) * w
		if !(math.Abs(x) < outlineMax && math.Abs(y) < outlineMax) {
			return nil, false
		}
		r.pts[i] = vec{int32(math.RoundToEven(x)), int32(math.RoundToEven(y))}
	}
	return r, true
}

// minX lowers x to the smallest transformed X coordinate of the points.
func (o *outline) minX(m *mat3, x int32) int32 {
	for _, p := range o.pts {
		px, py := float64(p.x), float64(p.y)
		v := (m[0][0]*px + m[0][1]*py + m[0][2]) / max(m[2][0]*px+m[2][1]*py+m[2][2], 0.1)
		if v != v {
			continue
		}
		x = min(x, int32(math.RoundToEven(min(max(v, -outlineMax), outlineMax))))
	}
	return x
}

// path converts to a path in pixels.
func (o *outline) path(p *gfx.Path) {
	x := func(v int32) float64 { return float64(v) / 64 }
	start, cur := 0, 0
	for _, seg := range o.segs {
		if start == cur {
			p.MoveTo(x(o.pts[start].x), x(o.pts[start].y))
		}
		n := int(seg & segMask)
		cur += n
		end := cur
		if seg&segEnd != 0 {
			end, start = start, cur
		}
		e := o.pts[end]
		switch n {
		case segLine:
			p.LineTo(x(e.x), x(e.y))
		case segQuad:
			a := o.pts[cur-1]
			p.QuadTo(x(a.x), x(a.y), x(e.x), x(e.y))
		case segCubic:
			a, b := o.pts[cur-2], o.pts[cur-1]
			p.CubicTo(x(a.x), x(a.y), x(b.x), x(b.y), x(e.x), x(e.y))
		}
		if seg&segEnd != 0 {
			p.Close()
		}
	}
}

// Drawing commands.
const (
	drawNone = iota
	drawMove
	drawMoveNC
	drawLine
	drawCubic
	drawConic
	drawSpline
)

type drawToken struct {
	kind uint8
	p    vec
}

// drawTokens reads a drawing's commands, at most limit points of it, and
// repeats the first points of a spline that is closed.
func drawTokens(s string, limit int) []drawToken {
	var toks []drawToken
	kind := uint8(drawNone)
	set := 0
	var p vec
	spline := -2 // index of the token before the open spline; -1 is none before it
	for i := 0; i < len(s) && len(toks) < limit; i++ {
		got := false
		c := s[i]
		if c == 'c' && spline >= 0 {
			if n := len(toks); spline+2 < n && toks[spline+1].kind == drawSpline && toks[spline+2].kind == drawSpline {
				for k := range 3 {
					toks = append(toks, drawToken{drawSpline, toks[spline+k].p})
				}
				spline = -2
			}
		} else if v, n := number(s[i:]); n > 0 {
			if set == 0 {
				p.x = d6(v)
			} else {
				p.y = d6(v)
			}
			set++
			got = true
			i += n - 1
		} else {
			switch c {
			case 'm':
				kind = drawMove
			case 'n':
				kind = drawMoveNC
			case 'l':
				kind = drawLine
			case 'b':
				kind = drawCubic
			case 'q':
				kind = drawConic
			case 's':
				kind = drawSpline
			}
		}
		if !got {
			set = 0
		}
		if set == 2 {
			if kind != drawNone {
				toks = append(toks, drawToken{kind, p})
				if kind == drawSpline && spline < 0 {
					spline = len(toks) - 2
				}
			}
			set = 0
		}
	}
	return toks
}

// parseDrawing makes an outline of a drawing. box covers every point that was
// named, drawn or not.
func parseDrawing(s string, limit int) (o *outline, box rect, ok bool) {
	toks := drawTokens(s, limit)
	o, box = &outline{}, emptyRect()
	same := func(i, n int, kind uint8) bool {
		if i < 1 || i+n > len(toks) {
			return false
		}
		for _, t := range toks[i : i+n] {
			if t.kind != kind {
				return false
			}
		}
		return true
	}
	var pen vec
	started := false
	curve := func(i int, spline bool) bool {
		var p [4]vec
		for k := range p {
			p[k] = toks[i-1+k].p
			box.add(p[k])
		}
		if spline {
			x01, y01 := (p[1].x-p[0].x)/3, (p[1].y-p[0].y)/3
			x12, y12 := (p[2].x-p[1].x)/3, (p[2].y-p[1].y)/3
			x23, y23 := (p[3].x-p[2].x)/3, (p[3].y-p[2].y)/3
			p[0] = vec{p[1].x + (x12-x01)>>1, p[1].y + (y12-y01)>>1}
			p[3] = vec{p[2].x + (x23-x12)>>1, p[2].y + (y23-y12)>>1}
			p[1] = vec{p[1].x + x12, p[1].y + y12}
			p[2] = vec{p[2].x - x12, p[2].y - y12}
		}
		if !started && !o.add(p[0], 0) {
			return false
		}
		started = true
		return o.add(p[1], 0) && o.add(p[2], 0) && o.add(p[3], segCubic)
	}
	for i := 0; i < len(toks); {
		t := toks[i]
		switch t.kind {
		case drawMoveNC, drawMove:
			pen = t.p
			box.add(pen)
			if t.kind == drawMove && started {
				o.segs = append(o.segs, segLine|segEnd)
				started = false
			}
		case drawLine:
			box.add(t.p)
			if !started && !o.add(pen, 0) || !o.add(t.p, segLine) {
				return nil, box, false
			}
			started = true
		case drawCubic:
			if same(i, 3, drawCubic) {
				if !curve(i, false) {
					return nil, box, false
				}
				i += 2
			}
		case drawSpline:
			if same(i, 3, drawSpline) && !curve(i, true) {
				return nil, box, false
			}
		}
		i++
	}
	if started {
		o.segs = append(o.segs, segLine|segEnd)
	}
	return o, box, true
}
