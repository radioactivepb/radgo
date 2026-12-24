package dwg

import (
	"encoding/binary"
	"math"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// bitWriter appends values to a bit stream. Bits fill each byte from the
// most significant bit down (ODA spec §2, the worked examples on pp. 7-8
// and 15); multi-byte raw values are little-endian (§2, p. 6).
type bitWriter struct {
	buf  []byte
	nbit int        // bits written
	ver  Version    // for the codes that depend on it; empty is R2000
	str  *bitWriter // the strings of R2007 and later, see endData
}

// pos returns the number of bits written.
func (w *bitWriter) pos() int { return w.nbit }

// bytes returns the stream, padded with zero bits to a byte boundary.
func (w *bitWriter) bytes() []byte { return w.buf }

// bit writes one bit (B, §2 p. 6).
func (w *bitWriter) bit(b bool) {
	if w.nbit&7 == 0 {
		w.buf = append(w.buf, 0)
	}
	if b {
		w.buf[len(w.buf)-1] |= 0x80 >> uint(w.nbit&7)
	}
	w.nbit++
}

// bits writes the low n bits of v, most significant first.
func (w *bitWriter) bits(v uint64, n int) {
	for i := n - 1; i >= 0; i-- {
		w.bit(v>>uint(i)&1 == 1)
	}
}

// bb writes a 2-bit code (BB, §2 p. 6).
func (w *bitWriter) bb(v int) { w.bits(uint64(v), 2) }

// rc writes a raw char (RC).
func (w *bitWriter) rc(v byte) {
	if w.nbit&7 == 0 {
		w.buf = append(w.buf, v)
		w.nbit += 8
		return
	}
	w.bits(uint64(v), 8)
}

// rawBytes writes bytes as consecutive RCs.
func (w *bitWriter) rawBytes(p []byte) {
	for _, c := range p {
		w.rc(c)
	}
}

// rs writes a raw short, little-endian (RS).
func (w *bitWriter) rs(v uint16) { w.rc(byte(v)); w.rc(byte(v >> 8)) }

// rl writes a raw long, little-endian (RL).
func (w *bitWriter) rl(v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	w.rawBytes(b[:])
}

// rd writes a raw IEEE double, little-endian (RD).
func (w *bitWriter) rd(v float64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], math.Float64bits(v))
	w.rawBytes(b[:])
}

// bs writes a bitshort (BS, §2.2 p. 7): 10 for 0, 11 for 256, 01 and one
// byte for 1..255, else 00 and a raw short.
func (w *bitWriter) bs(v int16) {
	switch {
	case v == 0:
		w.bb(2)
	case v == 256:
		w.bb(3)
	case v > 0 && v < 256:
		w.bb(1)
		w.rc(byte(v))
	default:
		w.bb(0)
		w.rs(uint16(v))
	}
}

// bl writes a bitlong (BL, §2.3 p. 8): 10 for 0, 01 and one byte for
// 1..255, else 00 and a raw long.
func (w *bitWriter) bl(v int32) {
	switch {
	case v == 0:
		w.bb(2)
	case v > 0 && v < 256:
		w.bb(1)
		w.rc(byte(v))
	default:
		w.bb(0)
		w.rl(uint32(v))
	}
}

// bd writes a bitdouble (BD, §2.5 p. 8): 01 for 1.0, 10 for 0.0, else 00
// and a raw double. Negative zero is written in full so it survives.
func (w *bitWriter) bd(v float64) {
	switch {
	case v == 1:
		w.bb(1)
	case v == 0 && !math.Signbit(v):
		w.bb(2)
	default:
		w.bb(0)
		w.rd(v)
	}
}

// dd writes a bitdouble with default (DD, §2.9 p. 12).
func (w *bitWriter) dd(v, def float64) {
	vb, db := math.Float64bits(v), math.Float64bits(def)
	switch {
	case vb == db:
		w.bb(0)
	case vb>>32 == db>>32:
		// Only the first (low) 4 bytes differ: patch them.
		w.bb(1)
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], uint32(vb))
		w.rawBytes(b[:])
	case vb>>48 == db>>48:
		// Bytes 5 and 6 and the first 4 bytes may differ: the first two
		// data bytes are bytes 5-6, the last four are bytes 1-4.
		w.bb(2)
		w.rc(byte(vb >> 32))
		w.rc(byte(vb >> 40))
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], uint32(vb))
		w.rawBytes(b[:])
	default:
		w.bb(3)
		w.rd(v)
	}
}

// bt writes a bit thickness (BT, §2.10 p. 13, R2000+): 1 for 0.0, else 0
// and a BD.
func (w *bitWriter) bt(v float64) {
	if v == 0 && !math.Signbit(v) {
		w.bit(true)
		return
	}
	w.bit(false)
	w.bd(v)
}

// be writes a bit extrusion (BE, §2.8 p. 12, R2000+): 1 for (0,0,1),
// else 0 and a 3BD. This package only writes 2D entities, so the
// extrusion is always (0,0,1).
func (w *bitWriter) beDefault() { w.bit(true) }

// bd3 writes a 3BD.
func (w *bitWriter) bd3(x, y, z float64) { w.bd(x); w.bd(y); w.bd(z) }

// bd2 writes a 2BD.
func (w *bitWriter) bd2(x, y float64) { w.bd(x); w.bd(y) }

// rd2 writes a 2RD.
func (w *bitWriter) rd2(x, y float64) { w.rd(x); w.rd(y) }

// cmc writes a colour (CMC, §2.11 p. 13) that is an index, 0 ByBlock, 256
// ByLayer: a BS colour index for R15 and earlier.
func (w *bitWriter) cmc(aci int16) {
	if w.ver < R2004 {
		w.bs(aci)
		return
	}
	w.cmcValue(aciValue(aci))
}

// The first byte of a CMC's value from R2004 on. The spec (§2.11 p. 13) calls
// all of it "RGB value"; these are AutoCAD's (PROVENANCE.md, "Observed").
// The first byte of the RGB value of an entity's colour is cmcRGB too.
const (
	cmcByLayer = 0xC0
	cmcByBlock = 0xC1
	cmcRGB     = 0xC2
	cmcIndex   = 0xC3 // the index is the last byte
)

// rgbValue is the 32-bit value of a true colour.
func rgbValue(c drawing.Color) uint32 {
	return cmcRGB<<24 | uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
}

// aciValue is the 32-bit value of a CMC that is a colour index, 0
// ByBlock, 256 ByLayer.
func aciValue(aci int16) uint32 {
	switch aci {
	case 0:
		return cmcByBlock << 24
	case 256:
		return cmcByLayer << 24
	}
	return cmcIndex<<24 | uint32(uint8(aci))
}

// cmcValue writes a CMC for R2004 and later (§2.11 p. 13): BS 0, the value
// and a byte that says no names follow.
func (w *bitWriter) cmcValue(v uint32) {
	w.bs(0)
	w.bl(int32(v))
	w.rc(0)
}

// Flags of an ENC (§2.11 p. 13), above the colour index.
const (
	encComplex      = 0x8000 // an RGB value follows
	encReference    = 0x4000 // a handle in the handle stream too
	encTransparency = 0x2000 // a transparency follows
	encIndex        = 0x1FFF
)

// enc writes the colour of an entity for R2004 and later (ENC, §2.11
// p. 13). The spec has the RGB value as a BS "containing the RGB value
// (last 24 bits)", but a BS has 16: AutoCAD writes a BL, as in a CMC, and keeps
// the index beside it.
func (w *bitWriter) enc(aci int16, rgb *drawing.Color) {
	if rgb == nil {
		w.bs(aci)
		return
	}
	w.bs(int16(uint16(aci) | encComplex))
	w.bl(int32(rgbValue(*rgb)))
}

// handle writes a handle reference (H, §2.13 p. 14):
// CODE (4 bits), COUNTER (4 bits), then COUNTER bytes of the handle,
// most significant first (the example 5.2.05.E7 on p. 15).
func (w *bitWriter) handle(code int, h uint64) {
	n := 0
	for v := h; v != 0; v >>= 8 {
		n++
	}
	w.bits(uint64(code), 4)
	w.bits(uint64(n), 4)
	for i := n - 1; i >= 0; i-- {
		w.rc(byte(h >> uint(8*i)))
	}
}

// text writes a T string (§2 p. 6): a BS length then the bytes, with no
// terminator (checked against the R14 TEXT example, §20.4.3.1 p. 109).
func (w *bitWriter) text(s []byte) {
	if w.ver >= r2007 {
		w.wideText(s)
		return
	}
	w.bs(int16(len(s)))
	w.rawBytes(s)
}

// appendMC appends a modular char (MC, §2.6 pp. 9-11): 7 bits per byte,
// least significant group first, high bit set on every byte but the
// last; in the last byte 0x40 marks a negative number.
func appendMC(dst []byte, v int64) []byte {
	neg := v < 0
	u := uint64(v)
	if neg {
		u = uint64(-v)
	}
	for {
		b := byte(u & 0x7f)
		u >>= 7
		if u == 0 && b&0x40 == 0 {
			if neg {
				b |= 0x40
			}
			return append(dst, b)
		}
		dst = append(dst, b|0x80)
	}
}

// appendUMC appends an unsigned modular char, as the object map's handle
// offsets use (§2.6 p. 11: no negation there). The 0x40 bit of the last
// byte is still kept clear, so a reader that applies the sign rule reads
// the same value.
func appendUMC(dst []byte, v uint64) []byte { return appendMC(dst, int64(v)) }

// appendMS appends a modular short (MS, §2.7 pp. 11-12): 15 bits per
// little-endian short, least significant first, bit 15 set on every
// short but the last.
func appendMS(dst []byte, v uint32) []byte {
	for {
		s := uint16(v & 0x7fff)
		v >>= 15
		if v != 0 {
			s |= 0x8000
		}
		dst = append(dst, byte(s), byte(s>>8))
		if v == 0 {
			return dst
		}
	}
}
