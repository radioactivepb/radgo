package jxl

import "encoding/binary"

const maxICC = 1 << 28

// readICC reads a compressed color profile.
func readICC(r *bitReader) []byte {
	size := r.u64()
	if size > maxICC {
		fail("color profile of %d bytes", size)
	}
	s := newSymbols(readCode(r, 41, false), r, 0)
	start := r.consumed()
	var b []byte
	var b1, b2 byte
	for i := range int(size) {
		context := 0
		if i > 128 {
			context = 1 + iccKind1(b1) + 8*iccKind2(b2)
		}
		b1, b2 = byte(s.read(context)), b1
		b = append(b, b1)
		if i&0xffff == 0xffff {
			if r.check(); i > (r.consumed()-start)*32 {
				fail("color profile")
			}
		}
	}
	s.end()
	return unpackICC(b)
}

func iccKind1(b byte) int {
	switch {
	case 'a' <= b && b <= 'z', 'A' <= b && b <= 'Z':
		return 0
	case '0' <= b && b <= '9', b == '.', b == ',':
		return 1
	case b <= 1:
		return 2 + int(b)
	case b < 16:
		return 4
	case b == 255:
		return 6
	case b > 240:
		return 5
	}
	return 7
}

func iccKind2(b byte) int {
	switch {
	case 'a' <= b && b <= 'z', 'A' <= b && b <= 'Z':
		return 0
	case '0' <= b && b <= '9', b == '.', b == ',':
		return 1
	case b < 16:
		return 2
	case b > 240:
		return 3
	}
	return 4
}

// iccBytes takes bytes from the front.
type iccBytes []byte

func (b *iccBytes) next(n uint64) []byte {
	if n > uint64(len(*b)) {
		fail("color profile")
	}
	v := (*b)[:n:n]
	*b = (*b)[n:]
	return v
}

func (b *iccBytes) varint() uint64 {
	v, n := binary.Uvarint(*b)
	if n <= 0 {
		fail("color profile")
	}
	*b = (*b)[n:]
	return v
}

func (b *iccBytes) varint32() uint32 {
	v := b.varint()
	if v>>32 != 0 {
		fail("color profile")
	}
	return uint32(v)
}

const (
	iccTags  = "cprtwtptbkptrXYZgXYZbXYZkXYZrTRCgTRCbTRCkTRCchaddescchrmdmnddmddlumi"
	iccTypes = "XYZ desctextmlucparacurvsf32gbd "
)

// unpackICC makes a profile of commands and data: what each byte differs
// from a guess by.
func unpackICC(b []byte) []byte {
	data := iccBytes(b)
	size := data.varint32()
	if size > maxICC {
		fail("color profile of %d bytes", size)
	}
	commands := iccBytes(data.next(uint64(data.varint32())))
	var out []byte
	put := func(s string, v ...uint32) {
		out = append(out, s...)
		for _, v := range v {
			out = binary.BigEndian.AppendUint32(out, v)
		}
		if len(out) > int(size) {
			fail("color profile")
		}
	}
	end := func() []byte {
		if len(commands) > 0 || len(data) > 0 || len(out) != int(size) {
			fail("color profile")
		}
		return out
	}

	var header [128]byte
	binary.BigEndian.PutUint32(header[:], size)
	header[8] = 4
	copy(header[12:], "mntrRGB XYZ ")
	copy(header[36:], "acsp")
	copy(header[70:], "\xf6\xd6\x00\x01\x00\x00\x00\x00\xd3\x2d")
	for i := range header {
		if len(out) == int(size) {
			return end()
		}
		switch {
		case i == 8:
			copy(header[80:], out[4:8])
		case i == 41 && out[40] == 'A':
			copy(header[41:], "PPL")
		case i == 41 && out[40] == 'M':
			copy(header[41:], "SFT")
		case i == 42 && out[40] == 'S' && out[41] == 'G':
			copy(header[42:], "I ")
		case i == 42 && out[40] == 'S' && out[41] == 'U':
			copy(header[42:], "NW")
		}
		out = append(out, data.next(1)[0]+header[i])
	}
	if len(out) == int(size) {
		return end()
	}

	if n := commands.varint(); n > 0 {
		n--
		if n>>32 != 0 {
			fail("color profile")
		}
		put("", uint32(n))
		at, length := uint64(128+12*n), uint64(0)
		for len(commands) > 0 {
			c := commands.next(1)[0]
			var tag string
			switch k := int(c & 63); {
			case k == 0:
			case k == 1:
				tag = string(data.next(4))
			case k == 2:
				tag = "rTRC"
			case k == 3:
				tag = "rXYZ"
			case k-4 < len(iccTags)/4:
				tag = iccTags[4*(k-4):][:4]
			default:
				fail("color profile")
			}
			if tag == "" {
				break
			}
			at += length
			switch tag {
			case "rXYZ", "gXYZ", "bXYZ", "kXYZ", "wtpt", "bkpt", "lumi":
				length = 20
			}
			if c&64 != 0 {
				at = commands.varint()
			}
			if c&128 != 0 {
				length = commands.varint()
			}
			if at>>32 != 0 || length>>32 != 0 || at+2*length > 1<<32-1 && c&63 == 3 {
				fail("color profile")
			}
			a, l := uint32(at), uint32(length)
			put(tag, a, l)
			switch c & 63 {
			case 2:
				put("gTRC", a, l)
				put("bTRC", a, l)
			case 3:
				put("gXYZ", a+l, l)
				put("bXYZ", a+2*l, l)
			}
		}
	}
	for len(commands) > 0 {
		switch c := commands.next(1)[0]; {
		case c == 1:
			put(string(data.next(commands.varint())))
		case c == 2 || c == 3:
			put(string(iccShuffle(data.next(commands.varint()), 2*int(c-1))))
		case c == 4:
			flags := commands.next(1)[0]
			width, order := int(flags&3)+1, int(flags>>2&3)
			if width == 3 || order == 3 {
				fail("color profile")
			}
			stride := uint64(width)
			if flags&16 != 0 {
				stride = commands.varint()
			}
			if stride < uint64(width) || stride > uint64(len(out)-1)>>2 {
				fail("color profile")
			}
			d := iccShuffle(data.next(commands.varint()), width)
			start := len(out)
			put(string(d))
			for i := range d {
				out[start+i] += iccGuess(out, start, i, int(stride), width, order)
			}
		case c == 10:
			put("XYZ \x00\x00\x00\x00")
			put(string(data.next(12)))
		case c >= 16 && int(c-16) < len(iccTypes)/4:
			put(iccTypes[4*(c-16):][:4], 0)
		default:
			fail("color profile")
		}
	}
	return end()
}

// iccShuffle puts bytes together that are in rows by their place in a number.
func iccShuffle(b []byte, width int) []byte {
	if width == 1 {
		return b
	}
	rows := (len(b) + width - 1) / width
	out := make([]byte, 0, len(b))
	for s := 0; len(out) < len(b); s++ {
		for j := s; j < len(b) && len(out) < len(b); j += rows {
			out = append(out, b[j])
		}
	}
	return out
}

// iccGuess continues a row of numbers of width bytes.
func iccGuess(b []byte, start, i, stride, width, order int) byte {
	at := start + i/width*width
	var v [3]uint32
	for k := range v {
		for _, c := range b[at-(k+1)*stride:][:width] {
			v[k] = v[k]<<8 | uint32(c)
		}
	}
	p := v[0]
	switch order {
	case 1:
		p = 2*v[0] - v[1]
	case 2:
		p = 3*v[0] - 3*v[1] + v[2]
	}
	return byte(p >> (8 * (width - 1 - i%width)))
}
