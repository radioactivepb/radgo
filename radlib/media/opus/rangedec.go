package opus

import "math/bits"

// rangeDecoder reads the symbols of a frame (RFC 6716, section 4.1): range
// coded ones from the front and raw bits from the back. It never fails. Past
// the end it reads zeros, as the RFC asks.
type rangeDecoder struct {
	buf   []byte
	at    int    // the next byte from the front
	rest  byte   // the last byte read, whose lowest bit is not used yet
	val   uint32 // the high end of the range less the code, less 1
	rng   uint32 // the size of the range
	total int    // bits read so far, with those that wait in rng

	back  int    // raw bytes taken from the back
	raw   uint32 // raw bits not given out yet
	nraw  int    // how many
	wrong bool   // a number was out of its range: the frame is damaged
}

// init starts to read buf.
func (d *rangeDecoder) init(buf []byte) {
	*d = rangeDecoder{buf: buf, rng: 128, total: 9}
	d.rest = d.next()
	d.val = 127 - uint32(d.rest>>1)
	d.normalize()
}

func (d *rangeDecoder) next() byte {
	if d.at >= len(d.buf) {
		return 0
	}
	d.at++
	return d.buf[d.at-1]
}

func (d *rangeDecoder) normalize() {
	for d.rng <= 1<<23 {
		d.total += 8
		d.rng <<= 8
		sym := d.rest << 7
		d.rest = d.next()
		sym |= d.rest >> 1
		d.val = (d.val<<8 + uint32(255-sym)) & 0x7fffffff
	}
}

// tell returns the bits used so far, rounded up.
func (d *rangeDecoder) tell() int { return d.total - bits.Len32(d.rng) }

// tellFrac is tell in eighths of a bit.
func (d *rangeDecoder) tellFrac() int {
	lg := bits.Len32(d.rng)
	r := d.rng >> (lg - 16)
	for range 3 {
		r = r * r >> 15
		b := r >> 16
		lg = 2*lg + int(b)
		r >>= b
	}
	return d.total*8 - lg
}

// find returns a number below ft that lies in the range of the next symbol.
// update must follow.
func (d *rangeDecoder) find(ft uint32) uint32 {
	return ft - min(d.val/(d.rng/ft)+1, ft)
}

// update moves past the symbol with the range lo to hi of ft.
func (d *rangeDecoder) update(lo, hi, ft uint32) {
	r := d.rng / ft
	d.val -= r * (ft - hi)
	if lo > 0 {
		d.rng = r * (hi - lo)
	} else {
		d.rng -= r * (ft - hi)
	}
	d.normalize()
}

// bit reads a bit that is 1 with the probability 1/2^logp.
func (d *rangeDecoder) bit(logp int) bool {
	r := d.rng >> logp
	one := d.val < r
	if one {
		d.rng = r
	} else {
		d.val -= r
		d.rng -= r
	}
	d.normalize()
	return one
}

// icdf reads a symbol by a table of 2^ftb less the sum of the probabilities
// up to and with each symbol, so that the last entry is 0.
func (d *rangeDecoder) icdf(table []uint8, ftb int) int {
	r := d.rng >> ftb
	hi := d.rng
	for i, t := range table {
		lo := r * uint32(t)
		if d.val >= lo {
			d.val -= lo
			d.rng = hi - lo
			d.normalize()
			return i
		}
		hi = lo
	}
	return 0 // not reached: the last entry is 0
}

// uint reads a number below ft, all with the same probability. ft is more
// than 1.
func (d *rangeDecoder) uint(ft uint32) uint32 {
	ftb := bits.Len32(ft-1) - 8
	if ftb <= 0 {
		t := d.find(ft)
		d.update(t, t+1, ft)
		return t
	}
	top := (ft-1)>>ftb + 1
	t := d.find(top)
	d.update(t, t+1, top)
	t = t<<ftb | d.bits(ftb)
	if t >= ft {
		d.wrong = true
		return ft - 1
	}
	return t
}

// bits reads n raw bits, at most 24.
func (d *rangeDecoder) bits(n int) uint32 {
	for d.nraw < n {
		if d.back < len(d.buf) {
			d.back++
			d.raw |= uint32(d.buf[len(d.buf)-d.back]) << d.nraw
		}
		d.nraw += 8
	}
	v := d.raw & (1<<n - 1)
	d.raw >>= n
	d.nraw -= n
	d.total += n
	return v
}
