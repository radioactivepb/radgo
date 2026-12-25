package svg

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/css"
)

// ParseTransform parses an SVG transform attribute ("translate(10 20)
// rotate(45)"). An invalid list gives the identity and false, as SVG
// treats it as if the attribute were absent.
func ParseTransform(v string) (gfx.Affine, bool) {
	m := gfx.Identity
	s := &numScanner{s: v}
	s.skipSpace()
	for !s.done() {
		j := s.i
		for j < len(s.s) && s.s[j] >= 'a' && s.s[j] <= 'z' || j < len(s.s) && (s.s[j] == 'X' || s.s[j] == 'Y') {
			j++
		}
		name := s.s[s.i:j]
		s.i = j
		s.skipSpace()
		if s.done() || s.s[s.i] != '(' {
			return gfx.Identity, false
		}
		s.i++
		var args []float64
		for {
			s.skipSpace()
			if !s.done() && s.s[s.i] == ')' {
				s.i++
				break
			}
			if len(args) > 0 {
				s.skipSep()
			}
			f, ok := s.number()
			if !ok {
				return gfx.Identity, false
			}
			args = append(args, f)
		}
		t, ok := transformFunc(name, args)
		if !ok {
			return gfx.Identity, false
		}
		m = t.Then(m)
		s.skipSep()
	}
	return m, true
}

// transformFunc builds one transform function.
func transformFunc(name string, a []float64) (gfx.Affine, bool) {
	switch name {
	case "matrix":
		if len(a) == 6 {
			return gfx.Affine{A: a[0], B: a[1], C: a[2], D: a[3], E: a[4], F: a[5]}, true
		}
	case "translate":
		switch len(a) {
		case 1:
			return gfx.Translate(a[0], 0), true
		case 2:
			return gfx.Translate(a[0], a[1]), true
		}
	case "scale":
		switch len(a) {
		case 1:
			return gfx.Scale(a[0], a[0]), true
		case 2:
			return gfx.Scale(a[0], a[1]), true
		}
	case "rotate":
		switch len(a) {
		case 1:
			return gfx.Rotate(a[0] * math.Pi / 180), true
		case 3:
			return gfx.Translate(-a[1], -a[2]).Then(gfx.Rotate(a[0] * math.Pi / 180)).Then(gfx.Translate(a[1], a[2])), true
		}
	case "skewX":
		if len(a) == 1 {
			return gfx.Affine{A: 1, C: math.Tan(a[0] * math.Pi / 180), D: 1}, true
		}
	case "skewY":
		if len(a) == 1 {
			return gfx.Affine{A: 1, B: math.Tan(a[0] * math.Pi / 180), D: 1}, true
		}
	}
	return gfx.Identity, false
}

// mat4 is a transform in space, by columns, as in CSS. The z axis is seen
// from the front, so what a drawing gets of it is its part in the plane.
type mat4 [16]float64

func inSpace(a gfx.Affine) mat4 {
	return mat4{a.A, a.B, 0, 0, a.C, a.D, 0, 0, 0, 0, 1, 0, a.E, a.F, 0, 1}
}

// then returns the transform that applies m first and n second.
func (m mat4) then(n mat4) mat4 {
	var r mat4
	for c := range 4 {
		for l := range 4 {
			for k := range 4 {
				r[c*4+l] += n[k*4+l] * m[c*4+k]
			}
		}
	}
	return r
}

func (m mat4) flat() gfx.Affine {
	return gfx.Affine{A: m[0], B: m[1], C: m[4], D: m[5], E: m[12], F: m[13]}
}

// rotation turns by angle around the axis x, y, z.
func rotation(x, y, z, angle float64) mat4 {
	l := math.Sqrt(x*x + y*y + z*z)
	if l == 0 {
		return inSpace(gfx.Identity)
	}
	x, y, z = x/l, y/l, z/l
	s, c := math.Sincos(angle)
	t := 1 - c
	return mat4{
		t*x*x + c, t*x*y + s*z, t*x*z - s*y, 0,
		t*x*y - s*z, t*y*y + c, t*y*z + s*x, 0,
		t*x*z + s*y, t*y*z - s*x, t*z*z + c, 0,
		0, 0, 0, 1,
	}
}

// A transformReader reads the values of the transform properties, with
// lengths resolved by length for an axis.
type transformReader struct {
	length func(css.Value, axis) (float64, bool)
	args   []css.Value
	bad    bool
}

func (r *transformReader) arg(i int, get func(css.Value) (float64, bool)) float64 {
	if i >= len(r.args) {
		r.bad = true
		return 0
	}
	f, ok := get(r.args[i])
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		r.bad = true
	}
	return f
}

// num reads a number, or a percentage as a part of 1.
func (r *transformReader) num(i int) float64 {
	return r.arg(i, func(v css.Value) (float64, bool) {
		switch v.Type {
		case css.Number:
			return v.Num, true
		case css.Percentage:
			return v.Num / 100, true
		}
		return evalMath(v, "")
	})
}

func (r *transformReader) angle(i int) float64 {
	return r.arg(i, func(v css.Value) (float64, bool) {
		switch {
		case v.Type == css.Number && v.Num == 0:
			return 0, true
		case v.Type == css.Dimension:
			q, ok := css.Quantity{Value: v.Num, Unit: v.Unit}.Canonical()
			return q.Value * math.Pi / 180, ok && q.Unit == "deg"
		}
		f, ok := evalMath(v, "deg")
		return f * math.Pi / 180, ok
	})
}

func (r *transformReader) len(i int, ax axis) float64 {
	return r.arg(i, func(v css.Value) (float64, bool) { return r.length(v, ax) })
}

// evalMath evaluates a math function that gives the unit.
func evalMath(v css.Value, unit string) (float64, bool) {
	if v.Type != css.Function {
		return 0, false
	}
	m, err := css.ParseMath(v)
	if err != nil {
		return 0, false
	}
	q, err := m.Eval(&css.MathEnv{})
	if err != nil {
		return 0, false
	}
	q, ok := q.Canonical()
	return q.Value, ok && q.Unit == unit
}

// words returns the values without the white space between them.
func words(vs []css.Value) []css.Value {
	out := make([]css.Value, 0, len(vs))
	for _, v := range vs {
		if v.Type != css.Whitespace {
			out = append(out, v)
		}
	}
	return out
}

func isNone(vs []css.Value) bool {
	return len(vs) == 0 || len(vs) == 1 && vs[0].Type == css.Ident && strings.EqualFold(vs[0].Value, "none")
}

// cssTransform evaluates a CSS transform property value. What it does in
// space is seen from the front, without perspective, as in browsers.
func cssTransform(vs []css.Value, length func(css.Value, axis) (float64, bool)) (gfx.Affine, bool) {
	vs = words(vs)
	if isNone(vs) {
		return gfx.Identity, true
	}
	m := inSpace(gfx.Identity)
	for _, v := range vs {
		if v.Type != css.Function {
			return gfx.Identity, false
		}
		r := &transformReader{length: length}
		for _, part := range css.SplitCommas(v.Children) {
			r.args = append(r.args, words(part)...)
		}
		t, ok := r.function(strings.ToLower(v.Value))
		if !ok {
			return gfx.Identity, false
		}
		m = t.then(m)
	}
	return m.flat(), true
}

// function reads one transform function.
func (r *transformReader) function(name string) (mat4, bool) {
	count := func(lo, hi int) {
		if n := len(r.args); n < lo || n > hi {
			r.bad = true
		}
	}
	t := gfx.Identity
	var space *mat4
	turn := func(x, y, z float64, angle int) {
		m := rotation(x, y, z, r.angle(angle))
		space = &m
	}
	switch name {
	case "matrix":
		count(6, 6)
		t = gfx.Affine{A: r.num(0), B: r.num(1), C: r.num(2), D: r.num(3), E: r.num(4), F: r.num(5)}
	case "matrix3d":
		count(16, 16)
		space = &mat4{}
		for i := range space {
			space[i] = r.num(i)
		}
	case "translate":
		count(1, 2)
		x, y := r.len(0, axisX), 0.0
		if len(r.args) > 1 {
			y = r.len(1, axisY)
		}
		t = gfx.Translate(x, y)
	case "translate3d":
		count(3, 3)
		m := inSpace(gfx.Translate(r.len(0, axisX), r.len(1, axisY)))
		m[14] = r.len(2, axisOther)
		space = &m
	case "translatex":
		count(1, 1)
		t = gfx.Translate(r.len(0, axisX), 0)
	case "translatey":
		count(1, 1)
		t = gfx.Translate(0, r.len(0, axisY))
	case "translatez":
		count(1, 1)
		m := inSpace(t)
		m[14] = r.len(0, axisOther)
		space = &m
	case "scale":
		count(1, 2)
		x := r.num(0)
		y := x
		if len(r.args) > 1 {
			y = r.num(1)
		}
		t = gfx.Scale(x, y)
	case "scale3d":
		count(3, 3)
		m := inSpace(gfx.Scale(r.num(0), r.num(1)))
		m[10] = r.num(2)
		space = &m
	case "scalex":
		count(1, 1)
		t = gfx.Scale(r.num(0), 1)
	case "scaley":
		count(1, 1)
		t = gfx.Scale(1, r.num(0))
	case "scalez":
		count(1, 1)
		m := inSpace(t)
		m[10] = r.num(0)
		space = &m
	case "rotate", "rotatez":
		count(1, 1)
		t = gfx.Rotate(r.angle(0))
	case "rotatex":
		count(1, 1)
		turn(1, 0, 0, 0)
	case "rotatey":
		count(1, 1)
		turn(0, 1, 0, 0)
	case "rotate3d":
		count(4, 4)
		turn(r.num(0), r.num(1), r.num(2), 3)
	case "skew":
		count(1, 2)
		x, y := r.angle(0), 0.0
		if len(r.args) > 1 {
			y = r.angle(1)
		}
		t = gfx.Affine{A: 1, B: math.Tan(y), C: math.Tan(x), D: 1}
	case "skewx":
		count(1, 1)
		t = gfx.Affine{A: 1, C: math.Tan(r.angle(0)), D: 1}
	case "skewy":
		count(1, 1)
		t = gfx.Affine{A: 1, B: math.Tan(r.angle(0)), D: 1}
	case "perspective":
		count(1, 1) // it changes nothing that is seen without depth
	default:
		return mat4{}, false
	}
	if space != nil {
		return *space, !r.bad
	}
	return inSpace(t), !r.bad
}

// cssTranslate, cssRotate and cssScale evaluate the properties translate,
// rotate and scale.
func cssTranslate(vs []css.Value, length func(css.Value, axis) (float64, bool)) (mat4, bool) {
	r := &transformReader{length: length, args: words(vs)}
	switch {
	case isNone(r.args):
		return inSpace(gfx.Identity), true
	case len(r.args) > 3:
		return mat4{}, false
	case len(r.args) == 3:
		return r.function("translate3d")
	}
	return r.function("translate")
}

func cssScale(vs []css.Value) (mat4, bool) {
	r := &transformReader{args: words(vs)}
	switch {
	case isNone(r.args):
		return inSpace(gfx.Identity), true
	case len(r.args) > 3:
		return mat4{}, false
	case len(r.args) == 3:
		return r.function("scale3d")
	}
	return r.function("scale")
}

func cssRotate(vs []css.Value) (mat4, bool) {
	r := &transformReader{args: words(vs)}
	if isNone(r.args) {
		return inSpace(gfx.Identity), true
	}
	// The angle is first or last, around an axis with a name or three
	// numbers for it, or around z.
	n := len(r.args)
	at := n - 1
	if r.args[0].Type == css.Dimension {
		at = 0
	}
	rest := &transformReader{args: append(append([]css.Value(nil), r.args[:at]...), r.args[at+1:]...)}
	x, y, z := 0.0, 0.0, 1.0
	switch len(rest.args) {
	case 0:
	case 1:
		switch v := rest.args[0]; {
		case v.Type != css.Ident:
			return mat4{}, false
		case strings.EqualFold(v.Value, "x"):
			x, z = 1, 0
		case strings.EqualFold(v.Value, "y"):
			y, z = 1, 0
		case !strings.EqualFold(v.Value, "z"):
			return mat4{}, false
		}
	case 3:
		x, y, z = rest.num(0), rest.num(1), rest.num(2)
	default:
		return mat4{}, false
	}
	m := rotation(x, y, z, r.angle(at))
	return m, !r.bad && !rest.bad
}
