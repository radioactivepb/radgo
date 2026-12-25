// Copyright 2012 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style license that can be
// found in NOTICE, section 24. It covers the functions refine and
// refineNonZeroes, which follow scan.go of Go's image/jpeg.

// Package jpegrecode rewrites a JPEG, without loss, into a form that Go's
// image/jpeg can decode: one sequential scan of all components, without
// restart markers.
//
// image/jpeg fails on a valid JPEG that has restart markers in a scan of one
// component that is sampled more than once per MCU, such as the luma scans of
// a progressive JPEG with 4:2:0 chroma: it counts the restart interval of such
// a scan in the image's MCUs, not in the component's blocks. Recode reads the
// quantized DCT coefficients of every scan and writes them out again, so the
// pixels that image/jpeg then gives are exactly those of its own inverse DCT
// on the file's coefficients. It does no inverse DCT of its own.
package jpegrecode

import (
	"image/jpeg"
	"math/bits"
)

// maxCoef bounds the magnitude of a coefficient. An 8-bit JPEG has none
// above 2047; the bound keeps them, and the differences of two DC values,
// within what the output's Huffman codes can say.
const maxCoef = 1<<14 - 1

// block is the 64 quantized coefficients of a block, in zig-zag order.
type block = [64]int16

type component struct {
	id, tq byte
	h, v   int // sampling factors
	bw, bh int // blocks in a scan of this component alone
	stride int // blocks in a row of coef
	coef   []block
	quant  [64]uint16 // the table to dequantize with
}

type decoder struct {
	data []byte
	pos  int

	width, height int
	hmax, vmax    int
	mxx, myy      int // MCUs of the image
	progressive   bool
	comp          []component
	ri            int
	quant         [4][64]uint16
	huff          [2][4]huffman // DC and AC tables
	app           []byte        // the APP0 and APP14 segments, as read
	scanned       bool

	bits bitReader
}

// Recode returns data, a baseline, extended or progressive JPEG of 8 bits, as
// an extended sequential JPEG with a single scan and no restart markers. The
// APP0 and APP14 segments, the frame's size, its components and their sampling
// factors are kept; other APP segments and comments are dropped.
//
// An image of more than maxPixels pixels is refused before anything is
// allocated for it. The coefficients take about 2 bytes for each sample; the
// result can be larger than that, and is held twice while it grows, so a dense
// image can take some tens of bytes for each pixel. The time grows with the number of scans times the size of the image,
// so the caller bounds the number of scans (each starts with the bytes ff da).
//
// A stream without an end marker is taken as complete, so one that was cut
// short can come out with wrong pixels and no error: a caller that cares checks
// for that itself. A frame whose sampling factors add up to more than 10 blocks
// cannot go into one scan and is refused.
//
// The errors are of type jpeg.FormatError and jpeg.UnsupportedError.
func Recode(data []byte, maxPixels int64) ([]byte, error) {
	if len(data) < 2 || data[0] != 0xff || data[1] != 0xd8 {
		return nil, jpeg.FormatError("missing SOI marker")
	}
	d := &decoder{data: data, pos: 2}
	if err := d.decode(maxPixels); err != nil {
		return nil, err
	}
	return d.encode()
}

// marker returns the next marker, skipping bytes that belong to none, as
// image/jpeg does. ok is false at the end of the data.
func (d *decoder) marker() (m byte, ok bool) {
	for ; d.pos+1 < len(d.data); d.pos++ {
		if m = d.data[d.pos+1]; d.data[d.pos] == 0xff && m != 0 && m != 0xff {
			d.pos += 2
			return m, true
		}
	}
	return 0, false
}

func (d *decoder) decode(maxPixels int64) error {
	for {
		m, ok := d.marker()
		if !ok || m == 0xd9 { // the end, or a JPEG that lost its end marker
			break
		}
		if m >= 0xd0 && m <= 0xd7 { // a restart marker after the last block
			continue
		}
		if d.pos+2 > len(d.data) {
			return jpeg.FormatError("short segment")
		}
		n := int(d.data[d.pos])<<8 | int(d.data[d.pos+1])
		if n < 2 || n > len(d.data)-d.pos {
			return jpeg.FormatError("short segment")
		}
		seg := d.data[d.pos+2 : d.pos+n]
		start := d.pos - 2
		d.pos += n
		var err error
		switch {
		case m == 0xc0 || m == 0xc1 || m == 0xc2:
			d.progressive = m == 0xc2
			err = d.frame(seg, maxPixels)
		case m == 0xc4:
			err = d.huffmanTables(seg)
		case m == 0xdb:
			err = d.quantTables(seg)
		case m == 0xdd:
			if len(seg) != 2 {
				return jpeg.FormatError("DRI has wrong length")
			}
			d.ri = int(seg[0])<<8 | int(seg[1])
		case m == 0xda:
			err = d.scan(seg)
		case m == 0xe0 || m == 0xee:
			d.app = append(d.app, d.data[start:d.pos]...)
		case m > 0xe0 && m <= 0xef || m == 0xfe:
		default:
			return jpeg.UnsupportedError("unknown marker")
		}
		if err != nil {
			return err
		}
	}
	if !d.scanned {
		return jpeg.FormatError("missing SOS marker")
	}
	if d.progressive {
		// Its coefficients are dequantized after the last scan.
		for i := range d.comp {
			d.comp[i].quant = d.quant[d.comp[i].tq]
		}
	}
	return nil
}

// frame reads a SOF segment.
func (d *decoder) frame(seg []byte, maxPixels int64) error {
	if d.comp != nil {
		return jpeg.FormatError("multiple SOF markers")
	}
	if len(seg) < 6 {
		return jpeg.FormatError("SOF has wrong length")
	}
	n := int(seg[5])
	if n != 1 && n != 3 && n != 4 {
		return jpeg.UnsupportedError("number of components")
	}
	if len(seg) != 6+3*n {
		return jpeg.FormatError("SOF has wrong length")
	}
	if seg[0] != 8 {
		return jpeg.UnsupportedError("precision")
	}
	d.height = int(seg[1])<<8 | int(seg[2])
	d.width = int(seg[3])<<8 | int(seg[4])
	if d.width == 0 || d.height == 0 {
		return jpeg.FormatError("image without pixels")
	}
	if int64(d.width) > maxPixels/int64(d.height) {
		return jpeg.UnsupportedError("image over the pixel limit")
	}
	comp := make([]component, n)
	total := 0
	for i := range comp {
		c := &comp[i]
		c.id, c.tq = seg[6+3*i], seg[8+3*i]
		c.h, c.v = int(seg[7+3*i]>>4), int(seg[7+3*i]&15)
		for _, o := range comp[:i] {
			if o.id == c.id {
				return jpeg.FormatError("repeated component identifier")
			}
		}
		if c.tq > 3 {
			return jpeg.FormatError("bad Tq value")
		}
		if c.h < 1 || c.h > 4 || c.v < 1 || c.v > 4 || c.h == 3 || c.v == 3 {
			return jpeg.UnsupportedError("luma/chroma subsampling ratio")
		}
		if n == 1 { // the factors of a single component mean nothing
			c.h, c.v = 1, 1
		}
		d.hmax, d.vmax = max(d.hmax, c.h), max(d.vmax, c.v)
		total += c.h * c.v
	}
	// The components go into one scan, which holds 10 blocks at most.
	if n > 1 && total > 10 {
		return jpeg.UnsupportedError("total sampling factors too large")
	}
	d.mxx = (d.width + 8*d.hmax - 1) / (8 * d.hmax)
	d.myy = (d.height + 8*d.vmax - 1) / (8 * d.vmax)
	for i := range comp {
		c := &comp[i]
		c.bw = ((d.width*c.h+d.hmax-1)/d.hmax + 7) / 8
		c.bh = ((d.height*c.v+d.vmax-1)/d.vmax + 7) / 8
		c.stride = d.mxx * c.h
	}
	d.comp = comp
	return nil
}

// quantTables reads a DQT segment.
func (d *decoder) quantTables(seg []byte) error {
	for len(seg) > 0 {
		pq, tq := int(seg[0]>>4), seg[0]&15
		if pq > 1 || tq > 3 {
			return jpeg.FormatError("bad DQT table")
		}
		size := 64 * (pq + 1)
		if len(seg) < 1+size {
			return jpeg.FormatError("DQT has wrong length")
		}
		for i := range d.quant[tq] {
			if pq == 0 {
				d.quant[tq][i] = uint16(seg[1+i])
			} else {
				d.quant[tq][i] = uint16(seg[1+2*i])<<8 | uint16(seg[2+2*i])
			}
		}
		seg = seg[1+size:]
	}
	return nil
}

// scan reads an SOS segment and the coded data that follows it.
func (d *decoder) scan(seg []byte) error {
	if d.comp == nil {
		return jpeg.FormatError("missing SOF marker")
	}
	if len(seg) < 1 || int(seg[0]) < 1 || int(seg[0]) > len(d.comp) || len(seg) != 4+2*int(seg[0]) {
		return jpeg.FormatError("SOS has wrong length")
	}
	ns := int(seg[0])
	var sc [4]struct {
		c      *component
		dc, ac *huffman
		pred   int32
	}
	total := 0
	for i := range ns {
		id, td, ta := seg[1+2*i], seg[2+2*i]>>4, seg[2+2*i]&15
		for j := range d.comp {
			if d.comp[j].id == id {
				sc[i].c = &d.comp[j]
			}
		}
		if sc[i].c == nil {
			return jpeg.FormatError("unknown component selector")
		}
		for j := range i {
			if sc[j].c == sc[i].c {
				return jpeg.FormatError("repeated component selector")
			}
		}
		if td > 3 || ta > 3 {
			return jpeg.FormatError("bad Huffman table selector")
		}
		sc[i].dc, sc[i].ac = &d.huff[0][td], &d.huff[1][ta]
		total += sc[i].c.h * sc[i].c.v
	}
	if len(d.comp) > 1 && total > 10 {
		return jpeg.FormatError("total sampling factors too large")
	}
	p := params{se: 63}
	if d.progressive {
		p.ss, p.se = int(seg[1+2*ns]), int(seg[2+2*ns])
		p.ah, p.al = seg[3+2*ns]>>4, seg[3+2*ns]&15
		if p.ss == 0 && p.se != 0 || p.ss > p.se || p.se > 63 {
			return jpeg.FormatError("bad spectral selection bounds")
		}
		if p.ss != 0 && ns != 1 {
			return jpeg.FormatError("progressive AC coefficients for more than one component")
		}
		if p.al > 13 || p.ah != 0 && p.ah != p.al+1 {
			return jpeg.FormatError("bad successive approximation values")
		}
	}
	for i := range ns {
		if p.ss == 0 && p.ah == 0 && !sc[i].dc.set || p.se > 0 && !sc[i].ac.set {
			return jpeg.FormatError("uninitialized Huffman table")
		}
		c := sc[i].c
		if c.coef == nil {
			c.coef = make([]block, c.stride*d.myy*c.v)
		}
		if !d.progressive {
			c.quant = d.quant[c.tq]
		}
	}
	d.scanned = true

	d.bits = bitReader{data: d.data, pos: d.pos}
	eobRun := 0
	// A scan of one component has its blocks in rows, and each is a unit;
	// an interleaved one has the image's MCUs.
	units := d.mxx * d.myy
	if ns == 1 {
		units = sc[0].c.bw * sc[0].c.bh
	}
	rst := byte(0xd0)
	for u := range units {
		if d.ri > 0 && u > 0 && u%d.ri == 0 {
			if err := d.bits.restart(rst); err != nil {
				return err
			}
			rst = 0xd0 + (rst-0xd0+1)&7
			eobRun = 0
			for i := range ns {
				sc[i].pred = 0
			}
		}
		for i := range ns {
			s := &sc[i]
			c := s.c
			if ns == 1 {
				b := &c.coef[u/c.bw*c.stride+u%c.bw]
				if err := d.block(b, s.dc, s.ac, p, &s.pred, &eobRun); err != nil {
					return err
				}
				continue
			}
			for j := range c.h * c.v {
				b := &c.coef[(c.v*(u/d.mxx)+j/c.h)*c.stride+c.h*(u%d.mxx)+j%c.h]
				if err := d.block(b, s.dc, s.ac, p, &s.pred, &eobRun); err != nil {
					return err
				}
			}
		}
	}
	d.pos = d.bits.pos
	return nil
}

// params are a scan's spectral selection and successive approximation.
type params struct {
	ss, se int
	ah, al byte
}

// block decodes one scan's part of a block.
func (d *decoder) block(b *block, dc, ac *huffman, p params, pred *int32, eobRun *int) error {
	if p.ah != 0 {
		return d.refine(b, ac, p, eobRun)
	}
	if !d.progressive {
		*b = block{}
	}
	k := p.ss
	if k == 0 {
		k = 1
		size, err := d.bits.symbol(dc)
		if err != nil {
			return err
		}
		if size > 16 {
			return jpeg.UnsupportedError("excessive DC component")
		}
		diff, err := d.bits.extend(uint(size))
		if err != nil {
			return err
		}
		// Both terms are small, so the sum does not overflow.
		*pred += diff
		if b[0], err = coefficient(*pred, p.al); err != nil {
			return err
		}
	}
	if k <= p.se && *eobRun > 0 {
		*eobRun--
		return nil
	}
	for ; k <= p.se; k++ {
		rs, err := d.bits.symbol(ac)
		if err != nil {
			return err
		}
		run, size := int(rs>>4), uint(rs&15)
		switch {
		case size != 0:
			if k += run; k > p.se {
				return nil
			}
			v, err := d.bits.extend(size)
			if err != nil {
				return err
			}
			if b[k], err = coefficient(v, p.al); err != nil {
				return err
			}
		case run == 15:
			k += 15
		default: // the end of this band, here and in the blocks to come
			extra, err := d.bits.read(uint(run))
			if err != nil {
				return err
			}
			*eobRun = 1<<run + int(extra) - 1
			return nil
		}
	}
	return nil
}

// coefficient returns v << al.
func coefficient(v int32, al byte) (int16, error) {
	if v < -maxCoef || v > maxCoef || v<<al < -maxCoef || v<<al > maxCoef {
		return 0, jpeg.FormatError("coefficient out of range")
	}
	return int16(v << al), nil
}

// refine adds one bit to the coefficients of a block (T.81, G.1.2).
func (d *decoder) refine(b *block, ac *huffman, p params, eobRun *int) error {
	delta := int16(1) << p.al
	if p.ss == 0 {
		bit, err := d.bits.read(1)
		if bit != 0 {
			b[0] |= delta
		}
		return err
	}
	k := p.ss
	if *eobRun == 0 {
		for ; k <= p.se; k++ {
			rs, err := d.bits.symbol(ac)
			if err != nil {
				return err
			}
			run, size := int(rs>>4), rs&15
			var z int16
			if size == 1 {
				bit, err := d.bits.read(1)
				if err != nil {
					return err
				}
				if z = delta; bit == 0 {
					z = -delta
				}
			} else if size != 0 {
				return jpeg.FormatError("unexpected Huffman code")
			} else if run != 15 {
				extra, err := d.bits.read(uint(run))
				if err != nil {
					return err
				}
				*eobRun = 1<<run + int(extra)
				break
			}
			if k, err = d.refineNonZeroes(b, k, p.se, run, delta); err != nil {
				return err
			}
			if k > p.se {
				return jpeg.FormatError("too many coefficients")
			}
			if z != 0 {
				b[k] = z
			}
		}
	}
	if *eobRun > 0 {
		*eobRun--
		if _, err := d.refineNonZeroes(b, k, p.se, -1, delta); err != nil {
			return err
		}
	}
	return nil
}

// refineNonZeroes adds a bit to the non-zero coefficients from k to se. When
// zeroes is not negative, it stops at the zero that follows that many zeroes.
func (d *decoder) refineNonZeroes(b *block, k, se, zeroes int, delta int16) (int, error) {
	for ; k <= se; k++ {
		if b[k] == 0 {
			if zeroes == 0 {
				break
			}
			zeroes--
			continue
		}
		bit, err := d.bits.read(1)
		if err != nil {
			return 0, err
		}
		if bit == 0 {
			continue
		}
		v := int32(b[k])
		if v >= 0 {
			v += int32(delta)
		} else {
			v -= int32(delta)
		}
		if b[k], err = coefficient(v, 0); err != nil {
			return 0, err
		}
	}
	return k, nil
}

// huffman is a Huffman decoding table.
type huffman struct {
	set bool
	// lut gives, for the next 8 bits, the code's length in the high byte
	// and its value in the low one, or 0 when the code is longer.
	lut     [256]uint16
	maxCode [17]int32 // the largest code of each length, or -1
	offset  [17]int32 // the index in vals of a code less the code
	vals    [256]byte
}

// huffmanTables reads a DHT segment.
func (d *decoder) huffmanTables(seg []byte) error {
	for len(seg) > 0 {
		if len(seg) < 17 {
			return jpeg.FormatError("DHT has wrong length")
		}
		class, id := seg[0]>>4, seg[0]&15
		if class > 1 || id > 3 {
			return jpeg.FormatError("bad DHT table")
		}
		total := 0
		for _, n := range seg[1:17] {
			total += int(n)
		}
		if total == 0 || total > 256 || len(seg) < 17+total {
			return jpeg.FormatError("DHT has wrong length")
		}
		h := &d.huff[class][id]
		*h = huffman{set: true}
		copy(h.vals[:], seg[17:17+total])
		code, index := int32(0), int32(0)
		for length := 1; length <= 16; length++ {
			n := int32(seg[length])
			if code+n > 1<<length {
				return jpeg.FormatError("bad Huffman code lengths")
			}
			h.maxCode[length], h.offset[length] = -1, index-code
			if n > 0 {
				h.maxCode[length] = code + n - 1
			}
			for range n {
				if length <= 8 {
					e := uint16(length)<<8 | uint16(h.vals[index])
					first := int(code) << (8 - length)
					for j := range 1 << (8 - length) {
						h.lut[first+j] = e
					}
				}
				code++
				index++
			}
			code <<= 1
		}
		seg = seg[17+total:]
	}
	return nil
}

// bitReader reads the coded data of a scan, up to the next marker.
type bitReader struct {
	data []byte
	pos  int    // the next byte to take into acc
	acc  uint64 // the low n bits are unread
	n    uint
}

var errShort = jpeg.FormatError("short Huffman data")

func (r *bitReader) fill() {
	for r.n <= 56 && r.pos < len(r.data) {
		c := r.data[r.pos]
		if c == 0xff {
			if r.pos+1 >= len(r.data) || r.data[r.pos+1] != 0 {
				return // a marker
			}
			r.pos++ // the stuffed zero
		}
		r.pos++
		r.acc = r.acc<<8 | uint64(c)
		r.n += 8
	}
}

// read returns the next k bits, k at most 16.
func (r *bitReader) read(k uint) (uint32, error) {
	if r.n < k {
		if r.fill(); r.n < k {
			return 0, errShort
		}
	}
	r.n -= k
	return uint32(r.acc>>r.n) & (1<<k - 1), nil
}

// extend reads a value of size bits (T.81, F.2.2.1).
func (r *bitReader) extend(size uint) (int32, error) {
	if size == 0 {
		return 0, nil
	}
	u, err := r.read(size)
	if err != nil {
		return 0, err
	}
	v := int32(u)
	if v < 1<<(size-1) {
		v += -1<<size + 1
	}
	return v, nil
}

// symbol reads one Huffman code and returns its value.
func (r *bitReader) symbol(h *huffman) (byte, error) {
	if r.n < 16 {
		r.fill()
	}
	var next uint32 // the next 8 bits, with zeroes past the data
	if r.n >= 8 {
		next = uint32(r.acc>>(r.n-8)) & 255
	} else {
		next = uint32(r.acc<<(8-r.n)) & 255
	}
	if e := h.lut[next]; e != 0 {
		length := uint(e >> 8)
		if length > r.n {
			return 0, errShort
		}
		r.n -= length
		return byte(e), nil
	}
	code := int32(0)
	for length := uint(1); length <= 16; length++ {
		if length > r.n {
			return 0, errShort
		}
		code = code<<1 | int32(r.acc>>(r.n-length))&1
		if code <= h.maxCode[length] {
			r.n -= length
			return h.vals[(h.offset[length]+code)&255], nil
		}
	}
	return 0, jpeg.FormatError("bad Huffman code")
}

// restart moves past the restart marker that has to come next. Like
// image/jpeg, it skips bytes before it that belong to no marker.
func (r *bitReader) restart(want byte) error {
	r.n = 0 // the padding of the last byte
	for ; r.pos+1 < len(r.data); r.pos++ {
		if m := r.data[r.pos+1]; r.data[r.pos] == 0xff && m != 0 && m != 0xff {
			if m != want {
				return jpeg.FormatError("bad RST marker")
			}
			r.pos += 2
			return nil
		}
	}
	return errShort
}

// The output's Huffman codes: every DC size has a code of 5 bits, and every
// AC symbol one of 8 bits. The AC codes are the end of a block, a run of 16
// zeroes, and then 14 sizes for each run of 0 to 15.
const (
	dcSizes = 16
	acSizes = 14
	acCodes = 2 + 16*acSizes
	codeEOB = 0
	codeZRL = 1
)

// encode writes the coefficients as a sequential JPEG.
func (d *decoder) encode() ([]byte, error) {
	w := &bitWriter{out: make([]byte, 0, len(d.data)+len(d.data)/4+1024)}
	w.out = append(w.out, 0xff, 0xd8)
	w.out = append(w.out, d.app...)
	n := len(d.comp)
	for i := range d.comp {
		w.segment(0xdb, 1+128)
		w.out = append(w.out, 0x10|byte(i))
		for _, q := range d.comp[i].quant {
			w.out = append(w.out, byte(q>>8), byte(q))
		}
	}
	w.segment(0xc1, 6+3*n)
	w.out = append(w.out, 8, byte(d.height>>8), byte(d.height), byte(d.width>>8), byte(d.width), byte(n))
	for i, c := range d.comp {
		w.out = append(w.out, c.id, byte(c.h<<4|c.v), byte(i))
	}
	var counts [16]byte
	w.segment(0xc4, 17+dcSizes)
	counts[4] = dcSizes
	w.out = append(append(w.out, 0x00), counts[:]...)
	for s := range dcSizes {
		w.out = append(w.out, byte(s))
	}
	w.segment(0xc4, 17+acCodes)
	counts = [16]byte{7: acCodes}
	w.out = append(append(w.out, 0x10), counts[:]...)
	w.out = append(w.out, 0x00, 0xf0)
	for run := range 16 {
		for s := 1; s <= acSizes; s++ {
			w.out = append(w.out, byte(run<<4|s))
		}
	}
	w.segment(0xda, 4+2*n)
	w.out = append(w.out, byte(n))
	for _, c := range d.comp {
		w.out = append(w.out, c.id, 0)
	}
	w.out = append(w.out, 0, 63, 0)

	var pred [4]int32
	var zero block // of a component that no scan had
	for u := range d.mxx * d.myy {
		for i := range d.comp {
			c := &d.comp[i]
			for j := range c.h * c.v {
				b := &zero
				if c.coef != nil {
					b = &c.coef[(c.v*(u/d.mxx)+j/c.h)*c.stride+c.h*(u%d.mxx)+j%c.h]
				}
				diff := int32(b[0]) - pred[i]
				pred[i] = int32(b[0])
				size, value := category(diff)
				w.put(uint32(size), 5)
				w.put(value, size)
				run := 0
				for _, v := range b[1:] {
					if v == 0 {
						run++
						continue
					}
					for ; run > 15; run -= 16 {
						w.put(codeZRL, 8)
					}
					size, value := category(int32(v))
					w.put(uint32(2+run*acSizes)+uint32(size)-1, 8)
					w.put(value, size)
					run = 0
				}
				if run > 0 {
					w.put(codeEOB, 8)
				}
			}
		}
	}
	if w.n > 0 {
		w.put(1<<(8-w.n)-1, 8-w.n) // pad with ones
	}
	return append(w.out, 0xff, 0xd9), nil
}

// category returns the number of bits of v and those bits (T.81, F.1.2).
func category(v int32) (size uint, value uint32) {
	m := v
	if v < 0 {
		m, v = -v, v-1
	}
	size = uint(bits.Len32(uint32(m)))
	return size, uint32(v) & (1<<size - 1)
}

type bitWriter struct {
	out []byte
	acc uint32
	n   uint // bits in acc, less than 8
}

// segment writes a marker and the length of a segment of n bytes.
func (w *bitWriter) segment(marker byte, n int) {
	w.out = append(w.out, 0xff, marker, byte((n+2)>>8), byte(n+2))
}

// put writes the low size bits of v, size at most 16.
func (w *bitWriter) put(v uint32, size uint) {
	w.acc = w.acc<<size | v
	w.n += size
	for w.n >= 8 {
		c := byte(w.acc >> (w.n - 8))
		w.out = append(w.out, c)
		if c == 0xff {
			w.out = append(w.out, 0)
		}
		w.n -= 8
	}
}
