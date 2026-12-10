package dwg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// bitReader is the test-only reader of the bit codes in ODA spec §2,
// written from the spec independently of bitWriter. It records the first
// error and returns zero values after it.
type bitReader struct {
	b   []byte
	p   int // bit position
	err error
}

var errShort = errors.New("bit stream too short")

func (r *bitReader) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

func (r *bitReader) bit() bool {
	if r.err != nil {
		return false
	}
	if r.p>>3 >= len(r.b) {
		r.fail(errShort)
		return false
	}
	v := r.b[r.p>>3]>>(7-uint(r.p&7))&1 == 1
	r.p++
	return v
}

func (r *bitReader) bits(n int) uint64 {
	var v uint64
	for i := 0; i < n; i++ {
		v <<= 1
		if r.bit() {
			v |= 1
		}
	}
	return v
}

func (r *bitReader) bb() int    { return int(r.bits(2)) }
func (r *bitReader) rc() byte   { return byte(r.bits(8)) }
func (r *bitReader) rs() uint16 { return uint16(r.rc()) | uint16(r.rc())<<8 }
func (r *bitReader) rl() uint32 {
	return uint32(r.rs()) | uint32(r.rs())<<16
}

func (r *bitReader) raw(n int) []byte {
	p := make([]byte, n)
	for i := range p {
		p[i] = r.rc()
	}
	return p
}

func (r *bitReader) rd() float64 {
	return math.Float64frombits(binary.LittleEndian.Uint64(r.raw(8)))
}

// bs reads a BITSHORT (§2.2).
func (r *bitReader) bs() int16 {
	switch r.bb() {
	case 0:
		return int16(r.rs())
	case 1:
		return int16(r.rc())
	case 2:
		return 0
	default:
		return 256
	}
}

// bl reads a BITLONG (§2.3); code 11 is not used.
func (r *bitReader) bl() int32 {
	switch r.bb() {
	case 0:
		return int32(r.rl())
	case 1:
		return int32(r.rc())
	case 2:
		return 0
	default:
		r.fail(errors.New("BL code 11"))
		return 0
	}
}

// bd reads a BITDOUBLE (§2.5); code 11 is not used.
func (r *bitReader) bd() float64 {
	switch r.bb() {
	case 0:
		return r.rd()
	case 1:
		return 1
	case 2:
		return 0
	default:
		r.fail(errors.New("BD code 11"))
		return 0
	}
}

// dd reads a BitDouble With Default (§2.9).
func (r *bitReader) dd(def float64) float64 {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], math.Float64bits(def))
	switch r.bb() {
	case 0:
	case 1:
		copy(b[0:4], r.raw(4))
	case 2:
		p := r.raw(6)
		b[4], b[5] = p[0], p[1]
		copy(b[0:4], p[2:6])
	default:
		return r.rd()
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(b[:]))
}

// bt reads a BitThickness (§2.10, R2000+).
func (r *bitReader) bt() float64 {
	if r.bit() {
		return 0
	}
	return r.bd()
}

// be reads a BitExtrusion (§2.8, R2000+).
func (r *bitReader) be() [3]float64 {
	if r.bit() {
		return [3]float64{0, 0, 1}
	}
	return [3]float64{r.bd(), r.bd(), r.bd()}
}

type href struct {
	code int
	h    uint64
}

// handle reads a handle reference (§2.13).
func (r *bitReader) handle() href {
	code := int(r.bits(4))
	n := int(r.bits(4))
	var h uint64
	for i := 0; i < n; i++ {
		h = h<<8 | uint64(r.rc())
	}
	return href{code, h}
}

// text reads a T string: BS length and bytes.
func (r *bitReader) text() string {
	n := int(r.bs())
	if n < 0 || r.p/8+n > len(r.b) {
		r.fail(fmt.Errorf("bad text length %d", n))
		return ""
	}
	return string(r.raw(n))
}

// readMC reads a modular char (§2.6) from p, applying the sign rule.
func readMC(p []byte) (v int64, n int, err error) {
	var u uint64
	shift := uint(0)
	for i, c := range p {
		if i >= 9 {
			break
		}
		if c&0x80 != 0 {
			u |= uint64(c&0x7f) << shift
			shift += 7
			continue
		}
		neg := c&0x40 != 0
		u |= uint64(c&0x3f) << shift
		if neg {
			return -int64(u), i + 1, nil
		}
		return int64(u), i + 1, nil
	}
	return 0, 0, errShort
}

// readMS reads a modular short (§2.7) from p.
func readMS(p []byte) (v uint32, n int, err error) {
	shift := uint(0)
	for i := 0; i+1 < len(p) && i < 8; i += 2 {
		s := uint32(p[i]) | uint32(p[i+1])<<8
		v |= (s & 0x7fff) << shift
		shift += 15
		if s&0x8000 == 0 {
			return v, i + 2, nil
		}
	}
	return 0, 0, errShort
}
