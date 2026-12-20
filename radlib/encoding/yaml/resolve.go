package yaml

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// resolve applies the YAML 1.2 core schema to a plain scalar, returning
// its tag and value (nil, bool, int64, uint64, float64 or string).
func resolve(s string) (string, any) {
	switch s {
	case "", "~", "null", "Null", "NULL":
		return nullTag, nil
	case "true", "True", "TRUE":
		return boolTag, true
	case "false", "False", "FALSE":
		return boolTag, false
	case ".inf", ".Inf", ".INF", "+.inf", "+.Inf", "+.INF":
		return floatTag, math.Inf(1)
	case "-.inf", "-.Inf", "-.INF":
		return floatTag, math.Inf(-1)
	case ".nan", ".NaN", ".NAN":
		return floatTag, math.NaN()
	}
	c := s[0]
	if !(c >= '0' && c <= '9' || c == '-' || c == '+' || c == '.') {
		return strTag, s
	}
	if v, ok := parseInt(s); ok {
		return intTag, v
	}
	if isFloat(s) {
		f, err := strconv.ParseFloat(s, 64)
		if err == nil || math.IsInf(f, 0) {
			return floatTag, f
		}
	}
	return strTag, s
}

// parseInt matches the core schema's integer forms: [-+]?[0-9]+, 0o[0-7]+
// and 0x[0-9a-fA-F]+. Values beyond int64 come back as uint64 or, past
// that, float64.
func parseInt(s string) (any, bool) {
	if s == "" {
		return nil, false
	}
	digits, base, neg := s, 10, false
	switch {
	case strings.HasPrefix(s, "0o"):
		digits, base = s[2:], 8
	case strings.HasPrefix(s, "0x"):
		digits, base = s[2:], 16
	default:
		if s[0] == '-' || s[0] == '+' {
			neg = s[0] == '-'
			digits = s[1:]
		}
	}
	if digits == "" {
		return nil, false
	}
	for i := 0; i < len(digits); i++ {
		c := digits[i]
		ok := false
		switch base {
		case 8:
			ok = c >= '0' && c <= '7'
		case 10:
			ok = c >= '0' && c <= '9'
		case 16:
			ok = c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
		}
		if !ok {
			return nil, false
		}
	}
	u, err := strconv.ParseUint(digits, base, 64)
	if err != nil {
		// Too big for 64 bits: a float approximation.
		f, _ := strconv.ParseFloat(digits, 64)
		if base != 10 {
			f = 0
			for i := 0; i < len(digits); i++ {
				d, _ := strconv.ParseUint(digits[i:i+1], base, 8)
				f = f*float64(base) + float64(d)
			}
		}
		if neg {
			f = -f
		}
		return f, true
	}
	if neg {
		if u <= 1<<63 {
			return -int64(u-1) - 1, true
		}
		return -float64(u), true
	}
	if u <= math.MaxInt64 {
		return int64(u), true
	}
	return u, true
}

// isFloat matches [-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?.
func isFloat(s string) bool {
	i := 0
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		i++
	}
	digits := func() int {
		n := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			n++
		}
		return n
	}
	if i < len(s) && s[i] == '.' {
		i++
		if digits() == 0 {
			return false
		}
	} else {
		if digits() == 0 {
			return false
		}
		if i < len(s) && s[i] == '.' {
			i++
			digits()
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '-' || s[i] == '+') {
			i++
		}
		if digits() == 0 {
			return false
		}
	}
	return i == len(s)
}

// Timestamp formats of the YAML 1.1 timestamp type, accepted when decoding
// into time.Time.
var timestampFormats = []string{
	"2006-1-2T15:4:5.999999999Z07:00",
	"2006-1-2t15:4:5.999999999Z07:00",
	"2006-1-2 15:4:5.999999999",
	"2006-1-2 15:4:5.999999999Z07:00",
	"2006-1-2 15:4:5.999999999 Z07:00",
	"2006-1-2 15:4:5.999999999 -7",
	"2006-1-2 15:4:5.999999999-7",
	"2006-1-2T15:4:5.999999999",
	"2006-1-2",
}

func parseTimestamp(s string) (time.Time, bool) {
	// Quick reject: must start with a 4-digit year and '-'.
	if len(s) < 8 || s[4] != '-' {
		return time.Time{}, false
	}
	for i := 0; i < 4; i++ {
		if s[i] < '0' || s[i] > '9' {
			return time.Time{}, false
		}
	}
	for _, f := range timestampFormats {
		if t, err := time.Parse(f, s); err == nil {
			return t, true
		}
	}
	// "Z" after a space-separated time.
	if strings.HasSuffix(s, "Z") {
		if t, err := time.Parse("2006-1-2 15:4:5.999999999", strings.TrimSpace(s[:len(s)-1])); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
