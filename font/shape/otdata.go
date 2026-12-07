package shape

// data is a byte slice whose accessors return zero instead of panicking
// when an offset is out of range, so that malformed tables never crash.
type data []byte

func (d data) u8(off int) uint8 {
	if off < 0 || off >= len(d) {
		return 0
	}
	return d[off]
}

func (d data) u16(off int) uint16 {
	if off < 0 || off+2 > len(d) {
		return 0
	}
	return uint16(d[off])<<8 | uint16(d[off+1])
}

func (d data) i16(off int) int16 { return int16(d.u16(off)) }

func (d data) u24(off int) uint32 {
	if off < 0 || off+3 > len(d) {
		return 0
	}
	return uint32(d[off])<<16 | uint32(d[off+1])<<8 | uint32(d[off+2])
}

func (d data) u32(off int) uint32 {
	if off < 0 || off+4 > len(d) {
		return 0
	}
	return uint32(d[off])<<24 | uint32(d[off+1])<<16 | uint32(d[off+2])<<8 | uint32(d[off+3])
}

// from returns the data starting at off, or nil when off is out of range.
func (d data) from(off int) data {
	if off <= 0 || off >= len(d) {
		return nil
	}
	return d[off:]
}

// off16 follows a 16-bit offset stored at pos; a zero offset gives nil.
func (d data) off16(pos int) data { return d.from(int(d.u16(pos))) }

// off32 follows a 32-bit offset stored at pos.
func (d data) off32(pos int) data {
	o := d.u32(pos)
	if o > uint32(len(d)) {
		return nil
	}
	return d.from(int(o))
}

const notCovered = -1

// coverageIndex returns g's index in a Coverage table, or notCovered.
func coverageIndex(c data, g uint32) int {
	switch c.u16(0) {
	case 1:
		n := int(c.u16(2))
		if 4+2*n > len(c) {
			n = (len(c) - 4) / 2
		}
		lo, hi := 0, n
		for lo < hi {
			m := int(uint(lo+hi) >> 1)
			v := uint32(c.u16(4 + 2*m))
			if g < v {
				hi = m
			} else if g > v {
				lo = m + 1
			} else {
				return m
			}
		}
	case 2:
		n := int(c.u16(2))
		if 4+6*n > len(c) {
			n = (len(c) - 4) / 6
		}
		lo, hi := 0, n
		for lo < hi {
			m := int(uint(lo+hi) >> 1)
			r := 4 + 6*m
			if g < uint32(c.u16(r)) {
				hi = m
			} else if g > uint32(c.u16(r+2)) {
				lo = m + 1
			} else {
				return int(c.u16(r+4)) + int(g) - int(c.u16(r))
			}
		}
	}
	return notCovered
}

// classOf returns g's class in a ClassDef table (0 when absent).
func classOf(c data, g uint32) uint32 {
	switch c.u16(0) {
	case 1:
		start := uint32(c.u16(2))
		n := uint32(c.u16(4))
		if g >= start && g-start < n {
			return uint32(c.u16(6 + 2*int(g-start)))
		}
	case 2:
		n := int(c.u16(2))
		if 4+6*n > len(c) {
			n = (len(c) - 4) / 6
		}
		lo, hi := 0, n
		for lo < hi {
			m := int(uint(lo+hi) >> 1)
			r := 4 + 6*m
			if g < uint32(c.u16(r)) {
				hi = m
			} else if g > uint32(c.u16(r+2)) {
				lo = m + 1
			} else {
				return uint32(c.u16(r + 4))
			}
		}
	}
	return 0
}

func tagOf(s string) uint32 {
	var t uint32
	for i := 0; i < 4; i++ {
		c := byte(' ')
		if i < len(s) {
			c = s[i]
		}
		t = t<<8 | uint32(c)
	}
	return t
}

func tagString(t uint32) string {
	return string([]byte{byte(t >> 24), byte(t >> 16), byte(t >> 8), byte(t)})
}
