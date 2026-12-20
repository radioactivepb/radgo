package sqlite

import (
	"encoding/binary"
	"math"
	"unicode/utf16"
	"unicode/utf8"
)

// varint decodes a SQLite variable-length integer. n is 0 when b is too short.
func varint(b []byte) (v uint64, n int) {
	for i := 0; i < 8; i++ {
		if i >= len(b) {
			return 0, 0
		}
		v = v<<7 | uint64(b[i]&0x7f)
		if b[i]&0x80 == 0 {
			return v, i + 1
		}
	}
	if len(b) < 9 {
		return 0, 0
	}
	return v<<8 | uint64(b[8]), 9
}

// decodeRecord parses a record into values. Text is converted to UTF-8.
func decodeRecord(p []byte, enc int) ([]any, error) {
	hsize, n := varint(p)
	if n == 0 || hsize < uint64(n) || hsize > uint64(len(p)) {
		return nil, corrupt("bad record header size")
	}
	hdr := p[n:hsize]
	body := p[hsize:]
	out := make([]any, 0, min(len(hdr), 64))
	for len(hdr) > 0 {
		t, k := varint(hdr)
		if k == 0 {
			return nil, corrupt("truncated record header")
		}
		hdr = hdr[k:]
		var sz int
		switch {
		case t == 0, t == 8, t == 9:
		case t >= 1 && t <= 4:
			sz = int(t)
		case t == 5:
			sz = 6
		case t == 6, t == 7:
			sz = 8
		case t == 10 || t == 11:
			return nil, corrupt("reserved serial type %d", t)
		default:
			if t/2-6 > uint64(len(body)) {
				return nil, corrupt("record field exceeds its payload")
			}
			if t&1 == 1 {
				sz = int((t - 13) / 2)
			} else {
				sz = int((t - 12) / 2)
			}
		}
		if sz > len(body) {
			return nil, corrupt("record field exceeds its payload")
		}
		f := body[:sz]
		body = body[sz:]
		var v any
		switch {
		case t == 0:
		case t == 8:
			v = int64(0)
		case t == 9:
			v = int64(1)
		case t >= 1 && t <= 6:
			v = signedBE(f)
		case t == 7:
			v = math.Float64frombits(binary.BigEndian.Uint64(f))
		case t&1 == 0:
			v = append([]byte{}, f...)
		default:
			v = decodeText(f, enc)
		}
		out = append(out, v)
	}
	return out, nil
}

func signedBE(b []byte) int64 {
	var v int64
	if b[0]&0x80 != 0 {
		v = -1
	}
	for _, c := range b {
		v = v<<8 | int64(c)
	}
	return v
}

func decodeText(b []byte, enc int) string {
	if enc == UTF8 {
		return string(b)
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		if enc == UTF16LE {
			u = append(u, binary.LittleEndian.Uint16(b[i:]))
		} else {
			u = append(u, binary.BigEndian.Uint16(b[i:]))
		}
	}
	s := string(utf16.Decode(u))
	if len(b)&1 == 1 {
		s += string(utf8.RuneError)
	}
	return s
}
