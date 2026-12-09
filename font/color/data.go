package color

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
	if off < 0 || off > len(d)-2 {
		return 0
	}
	return uint16(d[off])<<8 | uint16(d[off+1])
}

func (d data) i16(off int) int16 { return int16(d.u16(off)) }

func (d data) u24(off int) uint32 {
	if off < 0 || off > len(d)-3 {
		return 0
	}
	return uint32(d[off])<<16 | uint32(d[off+1])<<8 | uint32(d[off+2])
}

func (d data) u32(off int) uint32 {
	if off < 0 || off > len(d)-4 {
		return 0
	}
	return uint32(d[off])<<24 | uint32(d[off+1])<<16 | uint32(d[off+2])<<8 | uint32(d[off+3])
}

// f2dot14 reads a signed 2.14 fixed-point number.
func (d data) f2dot14(off int) float32 { return float32(d.i16(off)) / (1 << 14) }

// fixed reads a signed 16.16 fixed-point number.
func (d data) fixed(off int) float32 { return float32(int32(d.u32(off))) / (1 << 16) }

// from returns the data starting at off, or nil when off is zero or out
// of range.
func (d data) from(off uint32) data {
	if off == 0 || off >= uint32(len(d)) {
		return nil
	}
	return d[off:]
}
