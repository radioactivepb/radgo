package dwg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"unicode/utf16"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// bitReader reads the bit codes of ODA spec §2 (cited per code in
// PROVENANCE.md). It records the first error and returns zero values
// after it, so a decoder can read a run of fields and check once. Every
// read is bounded by the data: a short stream fails, it never panics or
// allocates more than the bytes left.
type bitReader struct {
	b   []byte
	p   int // bit position
	err error
	// For R2007 and later: strings come from str, which may be nil, and are
	// UTF-16. See wide.go.
	wide bool
	page *textenc.Encoding // of the bytes of strings before that; nil is Windows-1252
	str  *bitReader
	end  int // of str: the bit where the strings end
}

var errShort = errors.New("bit stream too short")

func (r *bitReader) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

// left returns the number of unread bits.
func (r *bitReader) left() int { return len(r.b)*8 - r.p }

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

func (r *bitReader) bb() int { return int(r.bits(2)) }

// rc reads a raw char: eight bits, MSB first, from any bit position.
func (r *bitReader) rc() byte {
	if r.err != nil {
		return 0
	}
	if r.left() < 8 {
		r.fail(errShort)
		return 0
	}
	i, s := r.p>>3, uint(r.p&7)
	v := r.b[i] << s
	if s > 0 {
		v |= r.b[i+1] >> (8 - s)
	}
	r.p += 8
	return v
}

func (r *bitReader) rs() uint16 { return uint16(r.rc()) | uint16(r.rc())<<8 }
func (r *bitReader) rl() uint32 {
	return uint32(r.rs()) | uint32(r.rs())<<16
}

// raw reads n raw chars. It returns nil, and fails, when fewer than n
// bytes are left, before allocating.
func (r *bitReader) raw(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || n > r.left()/8 {
		r.fail(errShort)
		return nil
	}
	p := make([]byte, n)
	for i := range p {
		p[i] = r.rc()
	}
	return p
}

// skip skips n raw chars without allocating, and fails when fewer
// than n bytes are left.
func (r *bitReader) skip(n int) {
	if r.err != nil {
		return
	}
	if n < 0 || n > r.left()/8 {
		r.fail(errShort)
		return
	}
	r.p += 8 * n
}

// rd reads a raw double, without allocating.
func (r *bitReader) rd() float64 {
	if r.left() < 64 {
		r.fail(errShort)
		return 0
	}
	var v uint64
	for i := 0; i < 8; i++ {
		v |= uint64(r.rc()) << (8 * i)
	}
	return math.Float64frombits(v)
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

// color is a decoded colour: an index, 0 ByBlock, 256 ByLayer, and the
// true colour if it has one. An index of -1 means that only the true
// colour is known.
type color struct {
	index  int
	rgb    drawing.Color
	isTrue bool
}

func rgbOf(v uint32) drawing.Color {
	return drawing.Color{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v)}
}

// cmc reads a CMC colour (§2.11 p. 13) as version ver has it.
func (r *bitReader) cmc(ver Version) color {
	index := int(r.bs())
	if ver < R2004 {
		return color{index: index}
	}
	v := uint32(r.bl())
	names := r.rc()
	if names&1 != 0 {
		r.skipText()
	}
	if names&2 != 0 {
		r.skipText()
	}
	switch v >> 24 {
	case cmcByLayer:
		return color{index: 256}
	case cmcByBlock:
		return color{index: 0}
	case cmcIndex:
		return color{index: int(uint8(v))}
	}
	return color{index: -1, rgb: rgbOf(v), isTrue: true}
}

// enc reads the colour of an entity for R2004 and later (ENC, §2.11
// p. 13), and reports whether the handle of a colour object is in the
// handle stream.
func (r *bitReader) enc() (c color, ref bool) {
	v := int(uint16(r.bs()))
	c.index = v & encIndex
	// A colour object has the RGB value itself: AutoCAD writes none beside its
	// handle (PROVENANCE.md, "Observed").
	if v&encComplex != 0 && v&encReference == 0 {
		c.rgb, c.isTrue = rgbOf(uint32(r.bl())), true
		if c.index == 0 {
			c.index = -1
		}
	}
	if v&encTransparency != 0 {
		r.bl()
	}
	return c, v&encReference != 0
}

func (r *bitReader) bd3r() [3]float64 { return [3]float64{r.bd(), r.bd(), r.bd()} }

// dd reads a BitDouble With Default (§2.9).
func (r *bitReader) dd(def float64) float64 {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], math.Float64bits(def))
	switch r.bb() {
	case 0:
	case 1:
		if r.left() < 32 {
			r.fail(errShort)
			return 0
		}
		for i := 0; i < 4; i++ {
			b[i] = r.rc()
		}
	case 2:
		if r.left() < 48 {
			r.fail(errShort)
			return 0
		}
		b[4], b[5] = r.rc(), r.rc()
		for i := 0; i < 4; i++ {
			b[i] = r.rc()
		}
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
	return r.bd3r()
}

type href struct {
	code int
	h    uint64
}

// absolute resolves a handle reference that is relative to the object with
// handle base (§2.13 pp. 14-15). Others, and unknown codes, stay as they
// are.
func (h href) absolute(base uint64) href {
	switch h.code {
	case 6:
		h.h = base + 1
	case 8:
		h.h = base - 1
	case 0xA:
		h.h = base + h.h
	case 0xC:
		h.h = base - h.h
	default:
		return h
	}
	h.code = softPointer
	return h
}

// handle reads a handle reference (§2.13): CODE(4) COUNTER(4) then
// COUNTER bytes, most significant first. A counter over 8 fails: the
// handle would not fit 64 bits.
func (r *bitReader) handle() href {
	code := int(r.bits(4))
	n := int(r.bits(4))
	if n > 8 {
		r.fail(fmt.Errorf("handle of %d bytes", n))
		return href{}
	}
	var h uint64
	for i := 0; i < n; i++ {
		h = h<<8 | uint64(r.rc())
	}
	return href{code, h}
}

// bll reads a BITLONGLONG (§2.4 p. 8): three bits that are the count of
// bytes, which follow, least significant first. §2.1 p. 7 has the three bits
// end at a zero bit; AutoCAD writes all three (PROVENANCE.md, "Observed").
func (r *bitReader) bll() uint64 {
	var v uint64
	for i, n := 0, int(r.bits(3)); i < n; i++ {
		v |= uint64(r.rc()) << (8 * i)
	}
	return v
}

// ot reads the object type of R2010 and later (§2.12 pp. 13-14).
func (r *bitReader) ot() int {
	switch r.bb() {
	case 0:
		return int(r.rc())
	case 1:
		return int(r.rc()) + 0x1F0
	default:
		return int(r.rs())
	}
}

// utf16 reads n 16-bit characters, little-endian; the caller has checked
// that they are there. Half a surrogate pair reads as U+FFFD.
func (r *bitReader) utf16(n int) string {
	b := make([]byte, 0, n)
	var high rune // the first half of a pair
	for i := 0; i < n; i++ {
		c := rune(r.rs())
		if high != 0 {
			if p := utf16.DecodeRune(high, c); p != utf8.RuneError {
				b, high = utf8.AppendRune(b, p), 0
				continue
			}
			b, high = utf8.AppendRune(b, utf8.RuneError), 0
		}
		if c >= 0xD800 && c < 0xDC00 {
			high = c
			continue
		}
		b = utf8.AppendRune(b, c)
	}
	if high != 0 {
		b = utf8.AppendRune(b, utf8.RuneError)
	}
	return string(b)
}

// tv reads a string and decodes it: its bytes by the code page, or UTF-16,
// where \U+XXXX escapes count too, as in cad/dxf.
func (r *bitReader) tv() string {
	if r.wide {
		return expandEscapes(r.wideText())
	}
	return expandEscapes(pageText(r.text(), r.page))
}

// text reads a T string: BS length and bytes. For R2007 and later it is a TU
// string, returned as UTF-8.
func (r *bitReader) text() string {
	if r.wide {
		return r.wideText()
	}
	n := int(r.bs())
	if n < 0 || n > r.left()/8 {
		r.fail(fmt.Errorf("bad text length %d", n))
		return ""
	}
	return trimZero(r.raw(n))
}

// trimZero returns the string of the bytes p without the zero that AutoCAD
// 2016 and later end the strings of R2000 and R2004 files with. Their length
// counts it.
func trimZero(p []byte) string { return string(bytes.TrimSuffix(p, []byte{0})) }

// skipText skips a T string without allocating.
func (r *bitReader) skipText() {
	if r.wide {
		r.skipWideText()
		return
	}
	r.skip(int(r.bs()))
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

// readUMC reads a modular char without the sign rule: seven bits of every
// byte count. The handle offsets of the object map are stored so.
func readUMC(p []byte) (v uint64, n int, err error) {
	for i := 0; i < len(p) && i < 9; i++ {
		v |= uint64(p[i]&0x7f) << (7 * i)
		if p[i]&0x80 == 0 {
			return v, i + 1, nil
		}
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
