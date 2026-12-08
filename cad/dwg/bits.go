// Package dwg writes drawing.Drawing values as native AutoCAD DWG files.
//
// The format knowledge comes from the Open Design Alliance specification and
// from studying LibreDWG's format description (docs/dwg/R2000_WRITE_SPEC.md);
// the code here is an independent implementation.
package dwg

import (
	"encoding/binary"
	"math"
)

// bitWriter appends values MSB-first at bit granularity.
type bitWriter struct {
	buf  []byte
	nbit uint64 // total bits written
}

func (w *bitWriter) bits() uint64 { return w.nbit }

func (w *bitWriter) writeBit(b uint) {
	idx := w.nbit >> 3
	if idx >= uint64(len(w.buf)) {
		w.buf = append(w.buf, 0)
	}
	if b != 0 {
		w.buf[idx] |= 0x80 >> (w.nbit & 7)
	}
	w.nbit++
}

// writeBits writes the low n bits of v, most significant first.
func (w *bitWriter) writeBits(v uint64, n int) {
	for i := n - 1; i >= 0; i-- {
		w.writeBit(uint((v >> uint(i)) & 1))
	}
}

// setBits overwrites n bits at bit position pos (used to patch sizes).
func (w *bitWriter) setBits(pos uint64, v uint64, n int) {
	for i := 0; i < n; i++ {
		p := pos + uint64(i)
		bit := (v >> uint(n-1-i)) & 1
		mask := byte(0x80 >> (p & 7))
		if bit != 0 {
			w.buf[p>>3] |= mask
		} else {
			w.buf[p>>3] &^= mask
		}
	}
}

func (w *bitWriter) B(b bool) {
	if b {
		w.writeBit(1)
	} else {
		w.writeBit(0)
	}
}

func (w *bitWriter) BB(v uint) { w.writeBits(uint64(v&3), 2) }

func (w *bitWriter) RC(v byte) { w.writeBits(uint64(v), 8) }

func (w *bitWriter) RS(v uint16) {
	w.RC(byte(v))
	w.RC(byte(v >> 8))
}

func (w *bitWriter) RL(v uint32) {
	w.RS(uint16(v))
	w.RS(uint16(v >> 16))
}

func (w *bitWriter) RD(v float64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], math.Float64bits(v))
	for _, c := range b {
		w.RC(c)
	}
}

func (w *bitWriter) BS(v int) {
	u := uint16(v)
	switch {
	case u == 0:
		w.BB(2)
	case u == 256:
		w.BB(3)
	case u < 256:
		w.BB(1)
		w.RC(byte(u))
	default:
		w.BB(0)
		w.RS(u)
	}
}

func (w *bitWriter) BL(v int) {
	u := uint32(v)
	switch {
	case u == 0:
		w.BB(2)
	case u < 256:
		w.BB(1)
		w.RC(byte(u))
	default:
		w.BB(0)
		w.RL(u)
	}
}

func (w *bitWriter) BD(v float64) {
	switch v {
	case 0:
		w.BB(2)
	case 1:
		w.BB(1)
	default:
		w.BB(0)
		w.RD(v)
	}
}

// DD writes a double with a default value (we always use the full forms).
func (w *bitWriter) DD(v, def float64) {
	if math.Float64bits(v) == math.Float64bits(def) {
		w.BB(0)
		return
	}
	w.BB(3)
	w.RD(v)
}

func (w *bitWriter) RD2(x, y float64) {
	w.RD(x)
	w.RD(y)
}

func (w *bitWriter) BD2(x, y float64) {
	w.BD(x)
	w.BD(y)
}

func (w *bitWriter) BD3(x, y, z float64) {
	w.BD(x)
	w.BD(y)
	w.BD(z)
}

// BT thickness (R2000+).
func (w *bitWriter) BT(v float64) {
	if v == 0 {
		w.B(true)
		return
	}
	w.B(false)
	w.BD(v)
}

// BE extrusion (R2000+); we only ever write the default (0,0,1).
func (w *bitWriter) BEDefault() { w.B(true) }

// CMC colour for R2000: just the index.
func (w *bitWriter) CMC(index int) { w.BS(index) }

// H writes a handle reference.
func (w *bitWriter) H(code byte, value uint64) {
	n := 0
	for v := value; v != 0; v >>= 8 {
		n++
	}
	w.RC(code<<4 | byte(n))
	for i := n - 1; i >= 0; i-- {
		w.RC(byte(value >> (8 * uint(i))))
	}
}

// TV writes an R2000 text value in the drawing codepage (Windows-1252).
func (w *bitWriter) TV(s string) {
	b := toCP1252(s)
	if len(b) > 0xFFFE {
		b = b[:0xFFFE]
	}
	w.BS(len(b))
	for _, c := range b {
		w.RC(c)
	}
}

// append copies all bits of o onto w.
func (w *bitWriter) append(o *bitWriter) {
	full := o.nbit / 8
	if w.nbit%8 == 0 {
		w.buf = append(w.buf[:w.nbit/8], o.buf[:full]...)
		w.nbit += full * 8
	} else {
		for i := uint64(0); i < full; i++ {
			w.RC(o.buf[i])
		}
	}
	for i := full * 8; i < o.nbit; i++ {
		w.writeBit(uint((o.buf[i>>3] >> (7 - (i & 7))) & 1))
	}
}

// bytes returns the buffer padded to a whole byte.
func (w *bitWriter) bytes() []byte {
	n := (w.nbit + 7) / 8
	return w.buf[:n]
}

// ---- byte-level helpers ----

var crcTable = func() [256]uint16 {
	var t [256]uint16
	for i := 0; i < 256; i++ {
		c := uint16(i)
		for k := 0; k < 8; k++ {
			if c&1 != 0 {
				c = c>>1 ^ 0xA001
			} else {
				c >>= 1
			}
		}
		t[i] = c
	}
	return t
}()

// crc16 is the DWG CRC (CRC-16/ARC table, caller-provided seed).
func crc16(seed uint16, data []byte) uint16 {
	dx := seed
	for _, b := range data {
		dx = (dx >> 8) ^ crcTable[byte(dx)^b]
	}
	return dx
}

// appendMS appends a modular short.
func appendMS(b []byte, v int) []byte {
	if v <= 0x7FFF {
		return binary.LittleEndian.AppendUint16(b, uint16(v))
	}
	b = binary.LittleEndian.AppendUint16(b, uint16(v&0x7FFF|0x8000))
	return binary.LittleEndian.AppendUint16(b, uint16(v>>15))
}

// appendUMC appends an unsigned modular char.
func appendUMC(b []byte, v uint64) []byte {
	for v > 0x7F {
		b = append(b, byte(v&0x7F|0x80))
		v >>= 7
	}
	return append(b, byte(v))
}

// appendMC appends a signed modular char.
func appendMC(b []byte, v int64) []byte {
	neg := v < 0
	u := uint64(v)
	if neg {
		u = uint64(-v)
	}
	var groups []byte
	for {
		groups = append(groups, byte(u&0x7F))
		u >>= 7
		if u == 0 {
			break
		}
	}
	if groups[len(groups)-1]&0x40 != 0 {
		groups = append(groups, 0)
	}
	if neg {
		groups[len(groups)-1] |= 0x40
	}
	for i := 0; i < len(groups)-1; i++ {
		groups[i] |= 0x80
	}
	return append(b, groups...)
}

// toCP1252 converts a UTF-8 string to Windows-1252; characters outside the
// code page become "\U+XXXX" escapes, which AutoCAD renders as the character.
func toCP1252(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r < 0x80 || (r >= 0xA0 && r <= 0xFF) {
			out = append(out, byte(r))
			continue
		}
		if c, ok := cp1252High[r]; ok {
			out = append(out, c)
			continue
		}
		out = append(out, []byte(escapeU(r))...)
	}
	return out
}

func escapeU(r rune) string {
	const hex = "0123456789ABCDEF"
	b := []byte(`\U+0000`)
	for i := 0; i < 4; i++ {
		b[6-i] = hex[(r>>(4*uint(i)))&0xF]
	}
	return string(b)
}

var cp1252High = map[rune]byte{
	0x20AC: 0x80, 0x201A: 0x82, 0x0192: 0x83, 0x201E: 0x84, 0x2026: 0x85, 0x2020: 0x86,
	0x2021: 0x87, 0x02C6: 0x88, 0x2030: 0x89, 0x0160: 0x8A, 0x2039: 0x8B, 0x0152: 0x8C,
	0x017D: 0x8E, 0x2018: 0x91, 0x2019: 0x92, 0x201C: 0x93, 0x201D: 0x94, 0x2022: 0x95,
	0x2013: 0x96, 0x2014: 0x97, 0x02DC: 0x98, 0x2122: 0x99, 0x0161: 0x9A, 0x203A: 0x9B,
	0x0153: 0x9C, 0x017E: 0x9E, 0x0178: 0x9F,
}
