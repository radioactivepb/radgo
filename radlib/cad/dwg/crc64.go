package dwg

// The 64-bit CRCs and the page checksum of R2007 (ODA spec §5.12 pp. 61-65
// and §5.4.1 pp. 50-52).

// crc64Normal and crc64Mirrored are the tables of §5.12.1 and §5.12.2. The
// spec prints them; they follow from the first entry that is not zero
// (normal) and from entry 0x80 (mirrored), and a test compares entries
// with the print.
var crc64Normal, crc64Mirrored = func() (n, m [256]uint64) {
	for i := range n {
		c, d := uint64(i)<<56, uint64(i)
		for range 8 {
			if c>>63 != 0 {
				c = c<<1 ^ 0x42f0e1eba9ea3693
			} else {
				c <<= 1
			}
			if d&1 != 0 {
				d = d>>1 ^ 0x95ac9329ac4bc9b5
			} else {
				d >>= 1
			}
		}
		n[i], m[i] = c, d
	}
	return
}()

// crcOrder is the order in which the bytes of a block of 8, and of what is
// left after the blocks of 8, enter a CRC or a checksum (§5.12 p. 61, with
// each block of 2 to 4 bytes read by its own line of the table; §5.4.1
// spells out the same order).
var crcOrder = [9][]uint8{
	1: {0},
	2: {0, 1},
	3: {0, 1, 2},
	4: {2, 3, 0, 1},
	5: {2, 3, 0, 1, 4},
	6: {2, 3, 0, 1, 4, 5},
	7: {2, 3, 0, 1, 4, 5, 6},
	8: {6, 7, 4, 5, 2, 3, 0, 1},
}

// crc64 is the 64-bit CRC of p from seed: the normal one, inverted at the
// end, or the mirrored one.
func crc64(seed uint64, p []byte, mirrored bool) uint64 {
	c := seed
	for len(p) > 0 {
		n := min(len(p), 8)
		for _, i := range crcOrder[n] {
			if mirrored {
				c = crc64Mirrored[byte(c)^p[i]] ^ c>>8
			} else {
				c = crc64Normal[byte(c>>56)^p[i]] ^ c<<8
			}
		}
		p = p[n:]
	}
	if !mirrored {
		c = ^c
	}
	return c
}

// crcSeed1 and crcSeed2 prepare the seed of a CRC of n bytes (§5.12 p. 62).
func crcSeed1(seed uint64, n int) uint64 {
	seed = (seed+uint64(n))*0x343fd + 0x269ec3
	seed |= seed*(0x343fd<<32) + 0x269ec3<<32
	return ^seed
}

func crcSeed2(seed uint64, n int) uint64 {
	seed = (seed+uint64(n))*0x343fd + 0x269ec3
	seed = seed*(1<<32+0x343fd) + uint64(n) + 0x269ec3
	return ^seed
}

// crcBits are the places of the ten data bits, from the lowest up, in a
// value of the CRC random encoding (§5.11 pp. 59-61).
var crcBits = [10]uint{32 + 27, 32 + 21, 32 + 15, 32 + 9, 32 + 3, 29, 23, 17, 11, 5}

// crcDecode takes the ten data bits out of a value of the CRC random
// encoding (§5.11 pp. 60-61).
func crcDecode(v uint64) (r uint32) {
	for i, bit := range crcBits {
		r |= uint32(v>>bit&1) << i
	}
	return
}

// checksum2007 is the 32-bit checksum of the data of a page (§5.4.1).
func checksum2007(seed uint64, p []byte) uint32 {
	seed = (seed+uint64(len(p)))*0x343fd + 0x269ec3
	s1, s2 := uint32(seed&0xffff), uint32(seed>>16&0xffff)
	for len(p) > 0 {
		big := p[:min(len(p), 0x15b0)]
		p = p[len(big):]
		for len(big) > 0 {
			n := min(len(big), 8)
			for _, i := range crcOrder[n] {
				s1 += uint32(big[i])
				s2 += s1
			}
			big = big[n:]
		}
		s1 %= 0xfff1
		s2 %= 0xfff1
	}
	return s2<<16 | s1&0xffff
}
