package svg

import (
	"math"
	"strings"

	"git.radon.win/radon/radlib-go/v2/image/gfx"
	"git.radon.win/radon/radlib-go/v2/web/css"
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

// cssTransform evaluates a CSS transform property value (2D functions
// only), with lengths resolved by length.
func cssTransform(vs []css.Value, length func(css.Value) (float64, bool)) (gfx.Affine, bool) {
	vs = css.TrimWhitespace(vs)
	if len(vs) == 1 && vs[0].Type == css.Ident && strings.EqualFold(vs[0].Value, "none") {
		return gfx.Identity, true
	}
	m := gfx.Identity
	for _, v := range vs {
		if v.Type == css.Whitespace {
			continue
		}
		if v.Type != css.Function {
			return gfx.Identity, false
		}
		var args []css.Value
		for _, part := range css.SplitCommas(v.Children) {
			for _, x := range part {
				if x.Type != css.Whitespace {
					args = append(args, x)
				}
			}
		}
		num := func(x css.Value) (float64, bool) {
			if x.Type == css.Number {
				return x.Num, true
			}
			return 0, false
		}
		ang := func(x css.Value) (float64, bool) {
			if x.Type == css.Number && x.Num == 0 {
				return 0, true
			}
			if x.Type != css.Dimension {
				return 0, false
			}
			switch strings.ToLower(x.Unit) {
			case "deg":
				return x.Num * math.Pi / 180, true
			case "rad":
				return x.Num, true
			case "grad":
				return x.Num * math.Pi / 200, true
			case "turn":
				return x.Num * 2 * math.Pi, true
			}
			return 0, false
		}
		var t gfx.Affine
		ok := true
		get := func(f func(css.Value) (float64, bool), i int) float64 {
			if i >= len(args) {
				ok = false
				return 0
			}
			r, good := f(args[i])
			ok = ok && good
			return r
		}
		switch strings.ToLower(v.Value) {
		case "matrix":
			if len(args) != 6 {
				return gfx.Identity, false
			}
			t = gfx.Affine{A: get(num, 0), B: get(num, 1), C: get(num, 2), D: get(num, 3), E: get(num, 4), F: get(num, 5)}
		case "translate":
			x := get(length, 0)
			y := 0.0
			if len(args) > 1 {
				y = get(length, 1)
			}
			t = gfx.Translate(x, y)
		case "translatex":
			t = gfx.Translate(get(length, 0), 0)
		case "translatey":
			t = gfx.Translate(0, get(length, 0))
		case "scale":
			x := get(num, 0)
			y := x
			if len(args) > 1 {
				y = get(num, 1)
			}
			t = gfx.Scale(x, y)
		case "scalex":
			t = gfx.Scale(get(num, 0), 1)
		case "scaley":
			t = gfx.Scale(1, get(num, 0))
		case "rotate":
			t = gfx.Rotate(get(ang, 0))
		case "skew":
			x := get(ang, 0)
			y := 0.0
			if len(args) > 1 {
				y = get(ang, 1)
			}
			t = gfx.Affine{A: 1, B: math.Tan(y), C: math.Tan(x), D: 1}
		case "skewx":
			t = gfx.Affine{A: 1, C: math.Tan(get(ang, 0)), D: 1}
		case "skewy":
			t = gfx.Affine{A: 1, B: math.Tan(get(ang, 0)), D: 1}
		default:
			return gfx.Identity, false
		}
		if !ok {
			return gfx.Identity, false
		}
		m = t.Then(m)
	}
	return m, true
}
