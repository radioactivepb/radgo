package css

import (
	"math"
	"strconv"
	"strings"
)

// ParseAnB parses the An+B microsyntax (CSS Syntax 6), as used by
// :nth-child(): "odd", "even", "3", "-n+2", "2n- 1". It returns the step
// A and offset B, or ok false if vs is not valid An+B. Surrounding
// whitespace is allowed. Values beyond the int32 range are clamped.
func ParseAnB(vs []Value) (a, b int, ok bool) {
	vs = TrimWhitespace(vs)
	if len(vs) == 0 {
		return 0, 0, false
	}
	i := 0
	nextNonWS := func() (*Value, bool) {
		for i < len(vs) && vs[i].Type == Whitespace {
			i++
		}
		if i >= len(vs) {
			return nil, false
		}
		v := &vs[i]
		i++
		return v, true
	}
	done := func() bool {
		_, more := nextNonWS()
		return !more
	}
	// rest parses what may follow "An": nothing, a signed integer, or a
	// sign and a signless integer.
	rest := func(a int) (int, int, bool) {
		v, more := nextNonWS()
		if !more {
			return a, 0, true
		}
		switch {
		case v.Type == Number && v.Integer && v.Sign != 0:
			return a, clampInt(v.Num), done()
		case v.IsDelim('+') || v.IsDelim('-'):
			neg := v.IsDelim('-')
			w, more := nextNonWS()
			if !more || w.Type != Number || !w.Integer || w.Sign != 0 {
				return 0, 0, false
			}
			b := clampInt(w.Num)
			if neg {
				b = -b
			}
			return a, b, done()
		}
		return 0, 0, false
	}
	// signless parses the integer after "An-".
	signless := func(a int) (int, int, bool) {
		w, more := nextNonWS()
		if !more || w.Type != Number || !w.Integer || w.Sign != 0 {
			return 0, 0, false
		}
		return a, -clampInt(w.Num), done()
	}
	// fromName handles an "n..." ident or unit with step a.
	fromName := func(a int, name string) (int, int, bool) {
		name = strings.ToLower(name) // ASCII only matters: n and digits
		switch {
		case name == "n":
			return rest(a)
		case name == "n-":
			return signless(a)
		case strings.HasPrefix(name, "n-") && allDigits(name[2:]):
			b, _ := strconv.ParseFloat(name[2:], 64)
			return a, -clampInt(b), done()
		}
		return 0, 0, false
	}

	v, _ := nextNonWS()
	switch {
	case v.IsIdent("odd"):
		return 2, 1, done()
	case v.IsIdent("even"):
		return 2, 0, done()
	case v.Type == Number && v.Integer:
		return 0, clampInt(v.Num), done()
	case v.Type == Dimension && v.Integer && isASCIIName(v.Unit):
		return fromName(clampInt(v.Num), v.Unit)
	case v.Type == Ident && isASCIIName(v.Value):
		name := strings.ToLower(v.Value)
		if strings.HasPrefix(name, "-") {
			return fromName(-1, name[1:])
		}
		return fromName(1, name)
	case v.IsDelim('+'):
		// "+n...": no whitespace between "+" and the ident.
		if i >= len(vs) || vs[i].Type != Ident || !isASCIIName(vs[i].Value) {
			return 0, 0, false
		}
		name := strings.ToLower(vs[i].Value)
		i++
		if strings.HasPrefix(name, "-") {
			return 0, 0, false
		}
		return fromName(1, name)
	}
	return 0, 0, false
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isASCIIName reports whether an ident or unit is plain ASCII (An+B
// names never match with non-ASCII case folding).
func isASCIIName(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func clampInt(f float64) int {
	switch {
	case f > math.MaxInt32:
		return math.MaxInt32
	case f < math.MinInt32:
		return math.MinInt32
	}
	return int(f)
}
