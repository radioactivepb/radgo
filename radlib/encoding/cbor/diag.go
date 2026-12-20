package cbor

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"
)

// Diagnose returns the diagnostic notation (RFC 8949 section 8) of one
// CBOR data item, for logs and debugging.
func Diagnose(data []byte) (string, error) {
	end, err := wellFormed(data, 0, 0, defaultMaxDepth)
	if err != nil {
		return "", err
	}
	if end != len(data) {
		return "", &SyntaxError{end, "extra data after the data item"}
	}
	var b strings.Builder
	diag(&b, data, 0)
	return b.String(), nil
}

func diag(b *strings.Builder, data []byte, off int) int {
	major, ai, arg, next, _ := head(data, off)
	switch major {
	case majorUint:
		b.WriteString(strconv.FormatUint(arg, 10))
		return next
	case majorNint:
		b.WriteString(bigString(majorNint, arg))
		return next
	case majorBytes, majorText:
		if ai == 31 {
			b.WriteString("(_ ")
			off = next
			first := true
			for data[off] != 0xff {
				if !first {
					b.WriteString(", ")
				}
				first = false
				off = diag(b, data, off)
			}
			b.WriteString(")")
			return off + 1
		}
		s := data[next : next+int(arg)]
		if major == majorBytes {
			b.WriteString("h'" + hex.EncodeToString(s) + "'")
		} else {
			b.WriteString(strconv.Quote(string(s)))
		}
		return next + int(arg)
	case majorArray, majorMap:
		open, close := "[", "]"
		if major == majorMap {
			open, close = "{", "}"
		}
		b.WriteString(open)
		off = next
		n := int(arg)
		if major == majorMap {
			n *= 2
		}
		if ai == 31 {
			b.WriteString("_ ")
			n = -1
		}
		for i := 0; n < 0 && data[off] != 0xff || i < n; i++ {
			if i > 0 {
				if major == majorMap && i%2 == 1 {
					b.WriteString(": ")
				} else {
					b.WriteString(", ")
				}
			}
			off = diag(b, data, off)
		}
		if n < 0 {
			off++
		}
		b.WriteString(close)
		return off
	case majorTag:
		b.WriteString(strconv.FormatUint(arg, 10) + "(")
		off = diag(b, data, next)
		b.WriteString(")")
		return off
	}
	switch {
	case ai == 20:
		b.WriteString("false")
	case ai == 21:
		b.WriteString("true")
	case ai == 22:
		b.WriteString("null")
	case ai == 23:
		b.WriteString("undefined")
	case ai >= 25 && ai <= 27:
		f := floatFrom(ai, arg)
		switch {
		case math.IsNaN(f):
			b.WriteString("NaN")
		case math.IsInf(f, 1):
			b.WriteString("Infinity")
		case math.IsInf(f, -1):
			b.WriteString("-Infinity")
		default:
			bits := 64
			if ai == 26 {
				bits = 32
			}
			if ai == 25 {
				bits = 32
			}
			// Like Python's repr, which the RFC's examples use.
			s := strconv.FormatFloat(f, 'f', -1, bits)
			if a := math.Abs(f); a != 0 && (a < 1e-4 || a >= 1e16) {
				s = strconv.FormatFloat(f, 'e', -1, bits)
			}
			if !strings.ContainsAny(s, ".eEn") {
				s += ".0"
			}
			b.WriteString(s)
		}
	default:
		b.WriteString("simple(" + strconv.FormatUint(arg, 10) + ")")
	}
	return next
}
