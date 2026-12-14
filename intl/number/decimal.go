package number

import (
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// decimal is an exact decimal: digits d (no leading zeros unless the value
// is zero, which has no digits) times 10^(exp-len(d)), i.e. the decimal
// point sits after the first exp digits.
type decimal struct {
	neg bool
	d   []byte // ASCII digits
	exp int    // position of the decimal point relative to d[0]
	inf bool
	nan bool
}

func (x *decimal) isZero() bool { return !x.inf && !x.nan && len(x.d) == 0 }

func (x *decimal) trim() {
	i := 0
	for i < len(x.d) && x.d[i] == '0' {
		i++
	}
	x.d = x.d[i:]
	x.exp -= i
	j := len(x.d)
	for j > 0 && x.d[j-1] == '0' {
		j--
	}
	x.d = x.d[:j]
	if len(x.d) == 0 {
		x.exp = 0
	}
}

// fromFloat uses the shortest decimal that round-trips, as ICU and V8 do.
func fromFloat(f float64) decimal {
	switch {
	case math.IsNaN(f):
		return decimal{nan: true}
	case math.IsInf(f, 0):
		return decimal{inf: true, neg: f < 0}
	}
	var x decimal
	x.neg = math.Signbit(f)
	s := strconv.FormatFloat(math.Abs(f), 'e', -1, 64)
	mant, e, _ := strings.Cut(s, "e")
	exp, _ := strconv.Atoi(e)
	mant = strings.Replace(mant, ".", "", 1)
	x.d = []byte(mant)
	x.exp = exp + 1
	x.trim()
	return x
}

var errDecimal = errors.New("number: invalid decimal string")

// errTiny is returned by parseDecimal for a nonzero value below 1e-100000.
var errTiny = errors.New("number: decimal string too close to zero")

// maxExp bounds a parsed exponent's size; larger ones saturate to it, which
// is far past both float64's range and the 1e-100000 limit.
const maxExp = 1e9

// parseDecimal parses a decimal string as ECMA-402 accepts for exact
// formatting: optional sign, digits with optional fraction, optional
// exponent; also "Infinity" and "NaN". Leading/trailing white space is
// trimmed. A zero mantissa gives zero whatever the exponent. Values far
// beyond the float64 range are infinite; nonzero values below 1e-100000
// give errTiny, with x's sign set.
func parseDecimal(s string) (decimal, error) {
	var x decimal
	s = strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(s, "-"):
		x.neg = true
		s = s[1:]
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	}
	switch s {
	case "Infinity":
		x.inf = true
		return x, nil
	case "NaN":
		return decimal{nan: true}, nil
	}
	mant, e, hasE := strings.Cut(strings.ToLower(s), "e")
	exp := 0
	if hasE {
		v, ok := parseExp(e)
		if !ok {
			return x, errDecimal
		}
		exp = v
	}
	ip, fp, _ := strings.Cut(mant, ".")
	if ip == "" && fp == "" {
		return x, errDecimal
	}
	for _, c := range ip + fp {
		if c < '0' || c > '9' {
			return x, errDecimal
		}
	}
	if len(ip)+len(fp) > 1e6 {
		return x, errDecimal
	}
	x.d = []byte(ip + fp)
	x.exp = len(ip) + exp
	x.trim()
	switch {
	case len(x.d) == 0:
		// Zero, whatever the exponent.
	case x.exp > 400:
		// Far beyond float64's range (about 1.8e308).
		return decimal{inf: true, neg: x.neg}, nil
	case x.exp < -100000:
		// Below 1e-100000 the output (which may show every digit)
		// would be unreasonably long.
		return decimal{neg: x.neg}, errTiny
	}
	return x, nil
}

// parseExp parses an exponent: an optional sign and decimal digits. Values
// beyond ±maxExp saturate.
func parseExp(s string) (int, bool) {
	neg := false
	switch {
	case strings.HasPrefix(s, "-"):
		neg = true
		s = s[1:]
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	}
	if s == "" {
		return 0, false
	}
	v := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		// Saturate before multiplying: v*10 overflows a 32-bit int.
		if v < maxExp/10 {
			v = v*10 + int(c-'0')
		} else {
			v = maxExp
		}
	}
	if neg {
		v = -v
	}
	return v, true
}

// fromBig converts a big.Int.
func fromBig(b *big.Int) decimal {
	var x decimal
	s := b.String()
	if strings.HasPrefix(s, "-") {
		x.neg = true
		s = s[1:]
	}
	x.d = []byte(s)
	x.exp = len(s)
	x.trim()
	return x
}

// magnitude returns the exponent of the most significant digit: the
// floor of log10 of the value (0 for zero).
func (x *decimal) magnitude() int {
	if len(x.d) == 0 {
		return 0
	}
	return x.exp - 1
}

// shift multiplies by 10^n.
func (x *decimal) shift(n int) {
	if len(x.d) > 0 {
		x.exp += n
	}
}

// RoundingMode is an ECMA-402 rounding mode.
type RoundingMode uint8

const (
	// HalfExpand rounds to nearest and ties away from zero. It is the
	// default and the zero value.
	HalfExpand RoundingMode = iota
	// Ceil rounds toward positive infinity.
	Ceil
	// Floor rounds toward negative infinity.
	Floor
	// Expand rounds away from zero.
	Expand
	// Trunc rounds toward zero.
	Trunc
	// HalfCeil rounds to nearest and ties toward positive infinity.
	HalfCeil
	// HalfFloor rounds to nearest and ties toward negative infinity.
	HalfFloor
	// HalfTrunc rounds to nearest and ties toward zero.
	HalfTrunc
	// HalfEven rounds to nearest and ties to the even neighbour.
	HalfEven
)

var roundingModeNames = map[string]RoundingMode{
	"halfExpand": HalfExpand, "ceil": Ceil, "floor": Floor, "expand": Expand, "trunc": Trunc,
	"halfCeil": HalfCeil, "halfFloor": HalfFloor, "halfTrunc": HalfTrunc, "halfEven": HalfEven,
}

// roundAt rounds to a multiple of increment × 10^pos (pos is the exponent
// of the last kept digit; increment is 1, 2, 5, 10, 20, 25, 50, ...).
func (x *decimal) roundAt(pos int, increment int, mode RoundingMode) {
	if x.inf || x.nan || len(x.d) == 0 {
		return
	}
	x.d = append([]byte(nil), x.d...) // values share digit slices
	if increment <= 1 {
		x.roundDigits(pos, mode)
		return
	}
	// General increment: work with big integers scaled to 10^pos.
	scale := x.exp - len(x.d) // exponent of the last digit
	n := new(big.Int)
	n.SetString(string(x.d), 10)
	// value = n * 10^scale; unit = increment * 10^pos
	unit := big.NewInt(int64(increment))
	num := new(big.Int).Set(n)
	den := new(big.Int).Set(unit)
	if scale >= pos {
		num.Mul(num, pow10(scale-pos))
	} else {
		den.Mul(den, pow10(pos-scale))
	}
	q, r := new(big.Int).QuoRem(num, den, new(big.Int))
	if r.Sign() != 0 {
		twice := new(big.Int).Lsh(r, 1)
		cmp := twice.Cmp(den) // compare remainder with half
		if roundUp(mode, x.neg, cmp, q.Bit(0) == 1) {
			q.Add(q, big.NewInt(1))
		}
	}
	q.Mul(q, unit)
	s := q.String()
	if s == "0" {
		x.d = nil
		x.exp = 0
		return
	}
	x.d = []byte(s)
	x.exp = len(s) + pos
	x.trim()
}

func pow10(n int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
}

// roundUp decides whether to round the magnitude away from zero, given
// the comparison of the discarded part with one half (-1, 0, 1) and
// whether the kept last digit is odd.
func roundUp(mode RoundingMode, neg bool, cmpHalf int, odd bool) bool {
	switch mode {
	case Ceil:
		return !neg
	case Floor:
		return neg
	case Expand:
		return true
	case Trunc:
		return false
	}
	if cmpHalf > 0 {
		return true
	}
	if cmpHalf < 0 {
		return false
	}
	switch mode {
	case HalfExpand:
		return true
	case HalfTrunc:
		return false
	case HalfCeil:
		return !neg
	case HalfFloor:
		return neg
	case HalfEven:
		return odd
	}
	return true
}

// roundDigits rounds so no digit below 10^pos remains.
func (x *decimal) roundDigits(pos int, mode RoundingMode) {
	keep := x.exp - pos // number of digits to keep
	if keep >= len(x.d) {
		return
	}
	if keep < 0 {
		// Everything is discarded and the value is below half a unit
		// unless rounding up regardless.
		if roundUp(mode, x.neg, -1, false) {
			x.d = []byte{'1'}
			x.exp = pos + 1
		} else {
			x.d, x.exp = nil, 0
		}
		return
	}
	rest := x.d[keep:]
	cmp := -1
	switch {
	case rest[0] > '5':
		cmp = 1
	case rest[0] == '5':
		cmp = 0
		for _, c := range rest[1:] {
			if c != '0' {
				cmp = 1
				break
			}
		}
	}
	odd := keep > 0 && (x.d[keep-1]-'0')%2 == 1
	up := roundUp(mode, x.neg, cmp, odd)
	x.d = x.d[:keep]
	if up {
		i := keep - 1
		for i >= 0 && x.d[i] == '9' {
			x.d[i] = '0'
			i--
		}
		if i < 0 {
			x.d = append([]byte{'1'}, x.d...)
			x.exp++
		} else {
			x.d[i]++
		}
	}
	x.trim()
}

// intDigits returns the digits before the decimal point ("0" for none).
func (x *decimal) intDigits() string {
	if x.exp <= 0 || len(x.d) == 0 {
		return "0"
	}
	if x.exp >= len(x.d) {
		return string(x.d) + strings.Repeat("0", x.exp-len(x.d))
	}
	return string(x.d[:x.exp])
}

// fracDigits returns the digits after the decimal point, without trailing
// zeros.
func (x *decimal) fracDigits() string {
	if len(x.d) == 0 || x.exp >= len(x.d) {
		return ""
	}
	if x.exp >= 0 {
		return string(x.d[x.exp:])
	}
	return strings.Repeat("0", -x.exp) + string(x.d)
}

// String returns a plain decimal string ("-12.5"), for plural rules.
func (x *decimal) String() string {
	s := x.intDigits()
	if f := x.fracDigits(); f != "" {
		s += "." + f
	}
	if x.neg {
		s = "-" + s
	}
	return s
}

// int64 returns x as an int64 when it is an integer in range.
func (x *decimal) int64() (int64, bool) {
	if x.inf || x.nan {
		return 0, false
	}
	if x.isZero() {
		return 0, true
	}
	if x.exp < len(x.d) || x.exp > 19 {
		return 0, false // a fraction, or too many digits
	}
	b, ok := new(big.Int).SetString(x.intDigits(), 10)
	if !ok || !b.IsInt64() {
		return 0, false
	}
	v := b.Int64()
	if x.neg {
		v = -v
	}
	return v, true
}
