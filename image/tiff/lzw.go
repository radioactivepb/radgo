package tiff

import (
	"bytes"
	"fmt"
)

// TIFF LZW (TIFF 6.0 section 13): codes most significant bit first, 9 to
// 12 bits wide, Clear 256, EndOfInformation 257, and the code width
// growing one code early (libtiff's "early change"). Written from the
// specification; the standard library's compress/lzw has no early change.

const (
	lzwClear = 256
	lzwEOI   = 257
	lzwFirst = 258
	lzwMax   = 4096
)

// lzwDecode decompresses src into dst, stopping when dst is full, at
// EndOfInformation, or at the end of src. It returns the bytes written.
// Old-style (LSB-first, pre-TIFF 5.0) data is ErrUnsupported; a code not
// yet in the table ends the data with ErrFormat.
func lzwDecode(dst, src []byte) (int, error) {
	if len(src) >= 2 && src[0] == 0 && src[1]&1 != 0 {
		return 0, fmt.Errorf("%w: old-style LZW", ErrUnsupported)
	}
	var (
		prefix [lzwMax]uint16
		suffix [lzwMax]byte
		length [lzwMax]uint16
		first  [lzwMax]byte
	)
	for i := range 256 {
		suffix[i], first[i], length[i] = byte(i), byte(i), 1
	}
	var acc uint32
	nbits, width := 0, 9
	next, prev := lzwFirst, -1
	pos, out := 0, 0
	for out < len(dst) {
		for nbits < width {
			if pos >= len(src) {
				return out, nil
			}
			acc = acc<<8 | uint32(src[pos])
			pos++
			nbits += 8
		}
		code := int(acc>>(nbits-width)) & (1<<width - 1)
		nbits -= width
		switch {
		case code == lzwClear:
			width, next, prev = 9, lzwFirst, -1
			continue
		case code == lzwEOI:
			return out, nil
		case prev < 0:
			if code >= 256 {
				return out, fmt.Errorf("%w: LZW code %d after Clear", ErrFormat, code)
			}
			dst[out] = byte(code)
			out++
			prev = code
			continue
		}
		var fb byte
		switch {
		case code < next:
			fb = first[code]
		case code == next && next < lzwMax:
			fb = first[prev]
		default:
			return out, fmt.Errorf("%w: LZW code %d not in the table", ErrFormat, code)
		}
		if next < lzwMax {
			prefix[next], suffix[next] = uint16(prev), fb
			length[next], first[next] = length[prev]+1, first[prev]
			next++
		}
		// Write the string for code, backwards from its end.
		n := int(length[code])
		end := out + n
		c := code
		for i := end - 1; i >= out; i-- {
			if i < len(dst) {
				dst[i] = suffix[c]
			}
			c = int(prefix[c])
		}
		out = min(end, len(dst))
		prev = code
		if next+1 >= 1<<width && width < 12 {
			width++
		}
	}
	return out, nil
}

// lzwEncode compresses src as TIFF LZW.
func lzwEncode(src []byte) []byte {
	var out bytes.Buffer
	var acc uint32
	nbits, width := 0, 9
	put := func(code int) {
		acc = acc<<width | uint32(code)
		nbits += width
		for nbits >= 8 {
			out.WriteByte(byte(acc >> (nbits - 8)))
			nbits -= 8
		}
	}
	table := make(map[uint32]uint16, lzwMax)
	next := lzwFirst
	put(lzwClear)
	if len(src) == 0 {
		put(lzwEOI)
	} else {
		w := int(src[0])
		for _, c := range src[1:] {
			key := uint32(w)<<8 | uint32(c)
			if code, ok := table[key]; ok {
				w = int(code)
				continue
			}
			put(w)
			table[key] = uint16(next)
			next++
			w = int(c)
			if next == lzwMax-2 {
				put(lzwClear)
				clear(table)
				next, width = lzwFirst, 9
			} else if next > 1<<width-1 {
				width++
			}
		}
		put(w)
		// The decoder adds an entry for the last code and may widen
		// before EndOfInformation; follow it.
		if next+1 >= 1<<width && width < 12 {
			width++
		}
		put(lzwEOI)
	}
	if nbits > 0 {
		out.WriteByte(byte(acc << (8 - nbits)))
	}
	return out.Bytes()
}

// unpackBits decodes PackBits data into dst, stopping when dst is full
// or src ends.
func unpackBits(dst, src []byte) {
	o := 0
	for i := 0; i < len(src) && o < len(dst); {
		n := int(int8(src[i]))
		i++
		switch {
		case n >= 0:
			k := min(n+1, len(src)-i, len(dst)-o)
			copy(dst[o:], src[i:i+k])
			i += n + 1
			o += k
		case n != -128:
			if i >= len(src) {
				return
			}
			k := min(1-n, len(dst)-o)
			for j := range k {
				dst[o+j] = src[i]
			}
			i++
			o += k
		}
	}
}
