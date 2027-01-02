package ass

import "math"

func isSpace(c byte) bool { return c == ' ' || c-'\t' < 5 }

func isDigit(c byte) bool { return c-'0' < 10 }

// number reads a decimal number at the start of s, after white space, and
// returns how many bytes it took; 0 is no number.
func number(s string) (v float64, n int) {
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		neg = s[i] == '-'
		i++
	}
	var m uint64
	exp, digits, point := 0, 0, false
	for ; i < len(s); i++ {
		c := s[i]
		if c == '.' && !point {
			point = true
			continue
		}
		if !isDigit(c) {
			break
		}
		digits++
		if m < 1e17 {
			m = m*10 + uint64(c-'0')
			if point {
				exp--
			}
		} else if !point {
			exp++
		}
	}
	if digits == 0 {
		return 0, 0
	}
	if i+1 < len(s) && s[i]|0x20 == 'e' {
		j, eneg := i+1, false
		if s[j] == '-' || s[j] == '+' {
			eneg = s[j] == '-'
			j++
		}
		if j < len(s) && isDigit(s[j]) {
			e := 0
			for ; j < len(s) && isDigit(s[j]); j++ {
				e = min(e*10+int(s[j]-'0'), 1000)
			}
			if eneg {
				e = -e
			}
			exp, i = exp+e, j
		}
	}
	v = float64(m)
	if m != 0 && exp != 0 {
		if exp > 0 {
			v = min(v*math.Pow10(exp), math.MaxFloat32)
		} else {
			v /= math.Pow10(-exp)
		}
	}
	if neg {
		v = -v
	}
	return v, i
}

func float(s string) float64 {
	v, _ := number(s)
	return v
}

// integer reads an integer as scanf does on Windows: modulo 2^32.
func integer(s string, base uint32) int32 {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		neg = s[i] == '-'
		i++
	}
	if base == 16 && i+1 < len(s) && s[i] == '0' && s[i+1]|0x20 == 'x' {
		i += 2
	}
	var v uint32
	for ; i < len(s); i++ {
		c := s[i]
		d := uint32(99)
		switch {
		case isDigit(c):
			d = uint32(c - '0')
		case c|0x20 >= 'a' && c|0x20 <= 'f':
			d = uint32(c|0x20-'a') + 10
		}
		if d >= base {
			break
		}
		v = v*base + d
	}
	if neg {
		v = -v
	}
	return int32(v)
}

// toInt cuts off a fraction. What an int32 doesn't hold becomes its least
// value, as on x86.
func toInt(v float64) int32 {
	if !(v > math.MinInt32-1 && v < math.MaxInt32+1) {
		return math.MinInt32
	}
	return int32(v)
}

// d6 converts pixels to 26.6 fixed point. It stops far outside of every
// picture, where sums still fit.
func d6(v float64) int32 {
	const far = 1 << 29
	return int32(math.RoundToEven(min(max(v*64, -far), far)))
}

func fromD6(v int32) float64 { return float64(v) / 64 }

// round rounds to the nearest integer, halves to even.
func round(v float64) int32 {
	const far = 1 << 29
	return int32(math.RoundToEven(min(max(v, -far), far)))
}
