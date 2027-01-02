package mjpeg

// spec is a Huffman table as a file has it: how many codes there are of each
// length, and what they mean, the shortest first.
type spec struct {
	counts  [16]uint8
	symbols [256]uint8
	dc      bool
}

// lookBits is how many bits are looked up at once.
const lookBits = 10

// huffman is a table to decode with. A symbol says how many coefficients are
// zero, and how many bits the one after them has, which follow the code.
//
// look has an entry for the next lookBits bits: bits 0 to 4 are how many of them
// to take, 5 to 8 how many bits of the coefficient are still to read, 9 to 12
// the number of zeros, 16 to 31 the coefficient, if it was among them. Zero is
// for longer codes, and for what is no code.
type huffman struct {
	spec  spec
	good  bool // spec is a table
	look  [1 << lookBits]uint32
	first [17]int32 // the first code of each length, and where its symbol is
	at    [17]int32
}

// build returns false if the lengths can't be.
func (h *huffman) build(s *spec) bool {
	h.spec, h.good = *s, false
	clear(h.look[:])
	code, at := int32(0), int32(0)
	for l := 1; l <= 16; l++ {
		n := int32(s.counts[l-1])
		h.first[l], h.at[l] = code, at
		if code+n > 1<<l || at+n > 256 {
			return false
		}
		if l <= lookBits {
			for i := range n {
				h.fill(uint32(code+i), l, s.symbols[at+i])
			}
		}
		code, at = (code+n)<<1, at+n
	}
	h.good = true
	return true
}

func (h *huffman) fill(code uint32, l int, symbol uint8) {
	size := int(symbol & 15)
	if h.spec.dc && symbol > 11 {
		return
	}
	from, rest := code<<(lookBits-l), lookBits-l
	base := uint32(symbol>>4) << 9
	for i := range uint32(1) << rest {
		if size == 0 || size > rest {
			h.look[from+i] = base | uint32(size)<<5 | uint32(l)
			continue
		}
		v := extend(int32(i>>(rest-size)), size)
		h.look[from+i] = base | uint32(l+size) | uint32(v)<<16
	}
}

// long returns the entry for the codes that look hasn't, with bits at the top
// of acc, and 0 if there is none.
func (h *huffman) long(acc uint64) uint32 {
	for l := lookBits + 1; l <= 16; l++ {
		i := int32(acc>>(64-l)) - h.first[l]
		if i >= 0 && i < int32(h.spec.counts[l-1]) {
			symbol := h.spec.symbols[h.at[l]+i]
			if h.spec.dc && symbol > 11 {
				return 0
			}
			return uint32(symbol>>4)<<9 | uint32(symbol&15)<<5 | uint32(l)
		}
	}
	return 0
}

// extend returns the number that the n bits of v stand for.
func extend(v int32, n int) int32 {
	if v < 1<<(n-1) {
		v -= 1<<n - 1
	}
	return v
}

func makeSpec(dc bool, counts [16]uint8, symbols string) spec {
	s := spec{counts: counts, dc: dc}
	copy(s.symbols[:], symbols)
	return s
}

// usual are the tables of the standard's annex K.3, which video without tables
// uses: for the first component, and for the others.
var usual = [2][2]spec{
	{
		makeSpec(true, [16]uint8{0, 1, 5, 1, 1, 1, 1, 1, 1}, "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b"),
		makeSpec(true, [16]uint8{0, 3, 1, 1, 1, 1, 1, 1, 1, 1, 1}, "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b"),
	},
	{
		makeSpec(false, [16]uint8{0, 2, 1, 3, 3, 2, 4, 3, 5, 5, 4, 4, 0, 0, 1, 0x7d},
			"\x01\x02\x03\x00\x04\x11\x05\x12\x21\x31\x41\x06\x13\x51\x61\x07"+
				"\x22\x71\x14\x32\x81\x91\xa1\x08\x23\x42\xb1\xc1\x15\x52\xd1\xf0"+
				"\x24\x33\x62\x72\x82\x09\x0a\x16\x17\x18\x19\x1a\x25\x26\x27\x28"+
				"\x29\x2a\x34\x35\x36\x37\x38\x39\x3a\x43\x44\x45\x46\x47\x48\x49"+
				"\x4a\x53\x54\x55\x56\x57\x58\x59\x5a\x63\x64\x65\x66\x67\x68\x69"+
				"\x6a\x73\x74\x75\x76\x77\x78\x79\x7a\x83\x84\x85\x86\x87\x88\x89"+
				"\x8a\x92\x93\x94\x95\x96\x97\x98\x99\x9a\xa2\xa3\xa4\xa5\xa6\xa7"+
				"\xa8\xa9\xaa\xb2\xb3\xb4\xb5\xb6\xb7\xb8\xb9\xba\xc2\xc3\xc4\xc5"+
				"\xc6\xc7\xc8\xc9\xca\xd2\xd3\xd4\xd5\xd6\xd7\xd8\xd9\xda\xe1\xe2"+
				"\xe3\xe4\xe5\xe6\xe7\xe8\xe9\xea\xf1\xf2\xf3\xf4\xf5\xf6\xf7\xf8"+
				"\xf9\xfa"),
		makeSpec(false, [16]uint8{0, 2, 1, 2, 4, 4, 3, 4, 7, 5, 4, 4, 0, 1, 2, 0x77},
			"\x00\x01\x02\x03\x11\x04\x05\x21\x31\x06\x12\x41\x51\x07\x61\x71"+
				"\x13\x22\x32\x81\x08\x14\x42\x91\xa1\xb1\xc1\x09\x23\x33\x52\xf0"+
				"\x15\x62\x72\xd1\x0a\x16\x24\x34\xe1\x25\xf1\x17\x18\x19\x1a\x26"+
				"\x27\x28\x29\x2a\x35\x36\x37\x38\x39\x3a\x43\x44\x45\x46\x47\x48"+
				"\x49\x4a\x53\x54\x55\x56\x57\x58\x59\x5a\x63\x64\x65\x66\x67\x68"+
				"\x69\x6a\x73\x74\x75\x76\x77\x78\x79\x7a\x82\x83\x84\x85\x86\x87"+
				"\x88\x89\x8a\x92\x93\x94\x95\x96\x97\x98\x99\x9a\xa2\xa3\xa4\xa5"+
				"\xa6\xa7\xa8\xa9\xaa\xb2\xb3\xb4\xb5\xb6\xb7\xb8\xb9\xba\xc2\xc3"+
				"\xc4\xc5\xc6\xc7\xc8\xc9\xca\xd2\xd3\xd4\xd5\xd6\xd7\xd8\xd9\xda"+
				"\xe2\xe3\xe4\xe5\xe6\xe7\xe8\xe9\xea\xf2\xf3\xf4\xf5\xf6\xf7\xf8"+
				"\xf9\xfa"),
	},
}
