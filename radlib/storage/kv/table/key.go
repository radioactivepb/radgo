package table

import (
	"encoding/binary"
	"math"
	"time"
)

// Uint64 returns v as 8 big-endian bytes, so keys sort as numbers.
func Uint64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

// Int64 returns v as 8 bytes that sort as signed numbers.
func Int64(v int64) []byte { return Uint64(uint64(v) ^ 1<<63) }

// Time returns t as 12 bytes that sort in time order: the Unix seconds as
// Int64 and then the nanoseconds. The location and monotonic reading are
// dropped.
func Time(t time.Time) []byte {
	return binary.BigEndian.AppendUint32(Int64(t.Unix()), uint32(t.Nanosecond()))
}

// Float64 returns v as 8 bytes that sort as numbers (-0 before +0; NaNs
// sort after +Inf, or before -Inf if their sign bit is set).
func Float64(v float64) []byte {
	b := math.Float64bits(v)
	if b&(1<<63) != 0 {
		b = ^b
	} else {
		b |= 1 << 63
	}
	return Uint64(b)
}

// Tuple joins parts into one key that sorts part by part: by the first
// part, then by the second, and so on, whatever their lengths. A Tuple of
// the first parts is a prefix of the Tuple of all of them, so a Query with
// Prefix Tuple(room) finds exactly the keys Tuple(room, ...) of that room,
// not those of a room whose name merely starts with it. Each part is
// escaped (0x00 becomes 0x00 0xFF) and ends with 0x00 0x01.
func Tuple(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = appendEscaped(out, p)
		out = append(out, 0, 1)
	}
	return out
}

func appendEscaped(dst, p []byte) []byte {
	for _, c := range p {
		dst = append(dst, c)
		if c == 0 {
			dst = append(dst, 0xFF)
		}
	}
	return dst
}

// splitEscaped reads one escaped, terminated part from b and returns the
// rest after its terminator.
func splitEscaped(b []byte) (rest []byte, ok bool) {
	for i := 0; i < len(b); i++ {
		if b[i] != 0 {
			continue
		}
		if i+1 >= len(b) {
			return nil, false
		}
		switch b[i+1] {
		case 0xFF:
			i++
		case 1:
			return b[i+2:], true
		default:
			return nil, false
		}
	}
	return nil, false
}

// successor returns the smallest key greater than every key that starts
// with p, or nil if there is none (p is all 0xFF).
func successor(p []byte) []byte {
	s := append([]byte(nil), p...)
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] != 0xFF {
			s[i]++
			return s[:i+1]
		}
	}
	return nil
}
