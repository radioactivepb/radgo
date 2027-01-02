package mjpeg

import (
	"bytes"
	"encoding/binary"
)

// zigzag is where the coefficients of a block go, in the order of the file: the
// column, and then the row in the low three bits, as mpegdct.Block has them.
var zigzag = func() (z [64]uint8) {
	x, y := 0, 0
	for k := range z {
		z[k] = uint8(x<<3 | y)
		switch {
		case (x+y)%2 == 0 && x == 7, (x+y)%2 == 1 && y < 7 && x == 0:
			y++
		case (x+y)%2 == 0 && y == 0, (x+y)%2 == 1 && y == 7:
			x++
		case (x+y)%2 == 0:
			x, y = x+1, y-1
		default:
			x, y = x-1, y+1
		}
	}
	return z
}()

// bitReader reads bits, the high ones of a byte first. After the end of data
// they are zero.
type bitReader struct {
	data []byte // with 8 zeros after its end
	at   int    // the next byte to take
	acc  uint64 // the next bits, from the top
	n    uint   // how many of them count
}

// fill makes sure that there are 56 bits.
func (r *bitReader) fill() {
	if r.at+8 <= len(r.data) {
		r.acc |= binary.BigEndian.Uint64(r.data[r.at:]) >> (r.n & 63)
	}
	r.at += int((63 - r.n) >> 3)
	r.n |= 56
}

// used is how many bits were read.
func (r *bitReader) used() int { return 8*r.at - int(r.n) }

// target is where the samples of a component go.
type target struct {
	pix     []byte
	stride  int
	h, v    int // blocks in a unit of an interleaved scan
	columns int // blocks, in a scan of this component alone
	rows    int
}

// decodeScan decodes a scan and reports whether all of it was there.
func (j *job) decodeScan(m *jpegImage, s *scan) bool {
	w := &j.worker
	w.scan = s
	w.units, w.across = m.across*m.down, m.across
	w.alone = len(s.comps) == 1
	if w.alone {
		t := &w.to[s.comps[0].index]
		w.units, w.across = t.columns*t.rows, t.columns
	}
	good := true
	for i := range s.comps {
		c := &s.comps[i]
		if w.dc[i], w.ac[i] = j.table(c.dc), j.table(c.ac); w.dc[i] == nil || w.ac[i] == nil {
			w.gray(0, w.units)
			return false
		}
	}
	interval := s.interval
	if interval == 0 {
		interval = w.units
	}
	data, unit := s.data, 0
	for unit < w.units {
		part, rest, mark := j.part(s, data)
		end := min(unit+interval, w.units)
		if !w.decode(part, unit, end) {
			good = false
		}
		unit = end
		if mark == 0 || s.interval == 0 {
			break
		}
		data = rest
		// The markers count to 7, so some that are missing can be told.
		if lost := (int(mark) - unit/interval + 1) & 7; lost != 0 && unit < w.units {
			good = false
			if lost < 5 {
				to := min(unit+lost*interval, w.units)
				w.gray(unit, to)
				unit = to
			}
		}
	}
	if unit < w.units {
		w.gray(unit, w.units)
		good = false
	}
	return good
}

// part returns the bytes of data up to the next restart marker, without the
// zeros after 0xff and with 8 zeros at the end, and what comes after the
// marker. mark is 0 if there was none.
func (j *job) part(s *scan, data []byte) (part, rest []byte, mark uint8) {
	out := j.plain[:0]
	for !s.plain {
		i := bytes.IndexByte(data, 0xff)
		if i < 0 || i+1 >= len(data) {
			break
		}
		next := data[i+1]
		if next == 0 {
			out = append(out, data[:i+1]...)
			data = data[i+2:]
			continue
		}
		out = append(out, data[:i]...)
		data = data[i+1:]
		if next != 0xff {
			mark, rest = next, data[1:]
			data = nil
			break
		}
	}
	out = append(out, data...)
	j.plain = append(out, make([]byte, 8)...)
	return j.plain, rest, mark
}

// decode decodes the units from unit to end and reports whether all were good.
// Those after an error are gray.
func (w *worker) decode(data []byte, unit, end int) bool {
	r := bitReader{data: data}
	limit := 8 * (len(data) - 8)
	var dc [3]int32
	comps := w.scan.comps
	for ; unit < end; unit++ {
		x, y := unit%w.across, unit/w.across
		good := true
		if w.alone {
			t := &w.to[comps[0].index]
			good = w.block(&r, 0, &dc[0], t.pix[8*(y*t.stride+x):], t.stride)
		} else {
			for i := range comps {
				t := &w.to[comps[i].index]
				for v := range t.v {
					at := 8 * ((y*t.v+v)*t.stride + x*t.h)
					for h := range t.h {
						good = w.block(&r, i, &dc[i], t.pix[at+8*h:], t.stride) && good
					}
				}
			}
		}
		if !good || r.used() > limit {
			w.gray(unit, end)
			return false
		}
	}
	return true
}

// block decodes a block. It reports false if that can't be.
func (w *worker) block(r *bitReader, comp int, dc *int32, dst []byte, stride int) bool {
	quant := &w.scan.comps[comp].quant
	coefs := &w.dct.Coefs
	if r.n < 32 {
		r.fill()
	}
	table := w.dc[comp]
	e := table.look[r.acc>>(64-lookBits)]
	if e == 0 {
		if e = table.long(r.acc); e == 0 {
			return false
		}
	}
	r.acc <<= e & 31
	r.n -= uint(e & 31)
	v := int32(e) >> 16
	if size := uint(e >> 5 & 15); size > 0 {
		v = extend(int32(r.acc>>(64-size)), int(size))
		r.acc <<= size
		r.n -= size
	}
	*dc += v
	coefs[0] = *dc*quant[0] + 128*8
	rows := uint8(1)

	table = w.ac[comp]
	acc, n := r.acc, r.n
	good := true
	for k := 1; k < 64; k++ {
		if n < 32 {
			r.acc, r.n = acc, n
			r.fill()
			acc, n = r.acc, r.n
		}
		e := table.look[acc>>(64-lookBits)]
		if e == 0 {
			if e = table.long(acc); e == 0 {
				good = false
				break
			}
		}
		acc <<= e & 31
		n -= uint(e & 31)
		k += int(e >> 9 & 15)
		v := int32(e) >> 16
		if v == 0 {
			size := uint(e >> 5 & 15)
			if size == 0 {
				if e>>9&15 == 15 {
					continue
				}
				break // the rest is zero
			}
			v = extend(int32(acc>>(64-size)), int(size))
			acc <<= size
			n -= size
		}
		if k > 63 {
			good = false
			break
		}
		z := zigzag[k&63]
		rows |= 1 << (z & 7)
		coefs[z&63] = v * quant[k&63]
	}
	r.acc, r.n = acc, n
	w.dct.Residual(dst, stride, rows, false) // it clears the coefficients
	return good
}

// gray fills units of the picture that are missing.
func (w *worker) gray(unit, end int) {
	for ; unit < end; unit++ {
		x, y := unit%w.across, unit/w.across
		for i := range w.scan.comps {
			t := &w.to[w.scan.comps[i].index]
			h, v := t.h, t.v
			if w.alone {
				h, v = 1, 1
			}
			for row := range 8 * v {
				line := t.pix[(8*y*v+row)*t.stride+8*x*h:][:8*h]
				for i := range line {
					line[i] = 0x80
				}
			}
		}
	}
}
