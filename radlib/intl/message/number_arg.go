package message

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// decimal is a number as an unscaled integer and a count of fraction digits:
// the value is unscaled / 10^scale.
type decimal struct {
	unscaled *big.Int
	scale    int
}

// parseDecimal reads an optionally signed plain decimal such as "-12.50".
func parseDecimal(s string) (decimal, bool) {
	if s == "" {
		return decimal{}, false
	}
	neg := false
	if s[0] == '-' || s[0] == '+' {
		neg = s[0] == '-'
		s = s[1:]
	}
	ip, fp, hasDot := strings.Cut(s, ".")
	if ip == "" && fp == "" || hasDot && fp == "" && ip == "" {
		return decimal{}, false
	}
	for _, part := range []string{ip, fp} {
		for i := 0; i < len(part); i++ {
			if part[i] < '0' || part[i] > '9' {
				return decimal{}, false
			}
		}
	}
	if len(ip)+len(fp) > 400 {
		return decimal{}, false
	}
	u, ok := new(big.Int).SetString(ip+fp, 10)
	if !ok {
		u = new(big.Int)
	}
	if neg {
		u.Neg(u)
	}
	return decimal{u, len(fp)}, true
}

func (d decimal) String() string {
	s := new(big.Int).Abs(d.unscaled).String()
	if d.scale > 0 {
		if len(s) <= d.scale {
			s = strings.Repeat("0", d.scale-len(s)+1) + s
		}
		s = s[:len(s)-d.scale] + "." + s[len(s)-d.scale:]
	}
	if d.unscaled.Sign() < 0 {
		s = "-" + s
	}
	return s
}

// sub returns d - n for an integer n.
func (d decimal) sub(n int64) decimal {
	t := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(d.scale)), nil)
	t.Mul(t, big.NewInt(n))
	return decimal{new(big.Int).Sub(d.unscaled, t), d.scale}
}

// cmp compares two decimals numerically.
func (d decimal) cmp(e decimal) int {
	a, b := d.unscaled, e.unscaled
	switch {
	case d.scale < e.scale:
		a = new(big.Int).Mul(a, pow10(e.scale-d.scale))
	case d.scale > e.scale:
		b = new(big.Int).Mul(b, pow10(d.scale-e.scale))
	}
	return a.Cmp(b)
}

func pow10(n int) *big.Int { return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil) }

// toDecimal converts an argument to a decimal. Floats use their shortest
// round-trip decimal, as the rest of this module does; NaN and infinities
// are not decimals (ok is false, special says which).
func toDecimal(v any) (d decimal, special string, ok bool) {
	switch x := v.(type) {
	case int:
		return fromInt(int64(x)), "", true
	case int8:
		return fromInt(int64(x)), "", true
	case int16:
		return fromInt(int64(x)), "", true
	case int32:
		return fromInt(int64(x)), "", true
	case int64:
		return fromInt(x), "", true
	case uint:
		return fromBig(new(big.Int).SetUint64(uint64(x))), "", true
	case uint8:
		return fromInt(int64(x)), "", true
	case uint16:
		return fromInt(int64(x)), "", true
	case uint32:
		return fromInt(int64(x)), "", true
	case uint64:
		return fromBig(new(big.Int).SetUint64(x)), "", true
	case float32:
		return fromFloat(float64(x), 32)
	case float64:
		return fromFloat(x, 64)
	case *big.Int:
		if x == nil {
			return d, "", false
		}
		return fromBig(new(big.Int).Set(x)), "", true
	case string:
		if d, ok := parseDecimal(strings.TrimSpace(x)); ok {
			return d, "", true
		}
	case json.Number:
		if d, ok := parseDecimal(string(x)); ok {
			return d, "", true
		}
	}
	return d, "", false
}

func fromInt(n int64) decimal { return decimal{big.NewInt(n), 0} }
func fromBig(b *big.Int) decimal {
	return decimal{b, 0}
}

func fromFloat(f float64, bits int) (decimal, string, bool) {
	switch {
	case math.IsNaN(f):
		return decimal{}, "nan", false
	case math.IsInf(f, 1):
		return decimal{}, "inf", false
	case math.IsInf(f, -1):
		return decimal{}, "-inf", false
	}
	s := strconv.FormatFloat(f, 'f', -1, bits)
	d, ok := parseDecimal(s)
	return d, "", ok
}
