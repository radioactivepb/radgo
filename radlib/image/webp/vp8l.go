package webp

import (
	"errors"
)

// VP8L lossless bitstream (RFC 9649 section 3-5).

var (
	errVP8L    = errors.New("webp: invalid VP8L lossless data")
	errVP8LEOF = errors.New("webp: truncated VP8L lossless data")
)

// lbits is the LSB-first bit reader used by VP8L.
type lbits struct {
	data  []byte
	pos   int
	val   uint64
	nbits uint
	eos   bool
}

func (b *lbits) fill() {
	for b.nbits <= 56 {
		if b.pos >= len(b.data) {
			return
		}
		b.val |= uint64(b.data[b.pos]) << b.nbits
		b.pos++
		b.nbits += 8
	}
}

// read returns the next n (<= 32) bits.
func (b *lbits) read(n uint) uint32 {
	if b.nbits < n {
		b.fill()
		if b.nbits < n {
			b.eos = true
			v := uint32(b.val)
			b.val, b.nbits = 0, 0
			return v & (1<<n - 1)
		}
	}
	v := uint32(b.val) & (1<<n - 1)
	b.val >>= n
	b.nbits -= n
	return v
}

// remaining reports how many bits are left.
func (b *lbits) remaining() int {
	return int(b.nbits) + 8*(len(b.data)-b.pos)
}

// Huffman tables: an 8-bit root table; codes longer than 8 bits continue in
// a second-level table.
const huffRootBits = 8

type huffEntry struct {
	bits  uint8  // bits to consume; in the root, > 8 marks a link
	value uint16 // symbol, or offset of the second-level table
}

type huffman struct {
	t []huffEntry
	// single is set when the code has one symbol: it costs no bits.
	single bool
	sym    uint16
}

// build makes a decoding table from code lengths. It fails on codes that
// are over-subscribed, incomplete (unless only one symbol is used), or
// empty, as libwebp does.
func (h *huffman) build(lengths []uint8) bool {
	var count [16]int
	nsym := 0
	var last int
	for s, l := range lengths {
		if l > 15 {
			return false
		}
		count[l]++
		if l > 0 {
			nsym++
			last = s
		}
	}
	if nsym == 0 {
		return false
	}
	if nsym == 1 {
		h.single, h.sym, h.t = true, uint16(last), nil
		return true
	}
	h.single = false
	// Reject over-subscribed and incomplete codes.
	left := 1
	for l := 1; l <= 15; l++ {
		left = left<<1 - count[l]
		if left < 0 {
			return false
		}
	}
	if left != 0 {
		return false
	}
	// First canonical code of each length.
	var next [16]int
	count[0] = 0
	for l, code := 1, 0; l <= 15; l++ {
		code = (code + count[l-1]) << 1
		next[l] = code
	}
	// Max length per root prefix, to size second-level tables.
	var maxLen [1 << huffRootBits]uint8
	codes := make([]uint16, len(lengths))
	for s, l := range lengths {
		if l == 0 {
			continue
		}
		c := next[l]
		next[l]++
		r := reverseBits(uint16(c), l)
		codes[s] = r
		if l > huffRootBits {
			p := r & (1<<huffRootBits - 1)
			if l > maxLen[p] {
				maxLen[p] = l
			}
		}
	}
	size := 1 << huffRootBits
	var subOff [1 << huffRootBits]int
	for p, ml := range maxLen {
		if ml > 0 {
			subOff[p] = size
			size += 1 << (ml - huffRootBits)
		}
	}
	if cap(h.t) >= size {
		h.t = h.t[:size]
	} else {
		h.t = make([]huffEntry, size)
	}
	for p, ml := range maxLen {
		if ml > 0 {
			h.t[p] = huffEntry{bits: ml, value: uint16(subOff[p] - p)}
		}
	}
	for s, l := range lengths {
		if l == 0 {
			continue
		}
		r := int(codes[s])
		if l <= huffRootBits {
			for i := r; i < 1<<huffRootBits; i += 1 << l {
				h.t[i] = huffEntry{bits: l, value: uint16(s)}
			}
			continue
		}
		p := r & (1<<huffRootBits - 1)
		sub := h.t[subOff[p] : subOff[p]+1<<(maxLen[p]-huffRootBits)]
		sl := l - huffRootBits
		for i := r >> huffRootBits; i < len(sub); i += 1 << sl {
			sub[i] = huffEntry{bits: sl, value: uint16(s)}
		}
	}
	return true
}

func reverseBits(c uint16, n uint8) uint16 {
	var r uint16
	for i := uint8(0); i < n; i++ {
		r = r<<1 | c&1
		c >>= 1
	}
	return r
}

func (b *lbits) decode(h *huffman) int {
	if h.single {
		return int(h.sym)
	}
	if b.nbits < 15 {
		b.fill()
	}
	v := uint32(b.val)
	e := h.t[v&(1<<huffRootBits-1)]
	if e.bits > huffRootBits {
		idx := int(v&(1<<huffRootBits-1)) + int(e.value) + int((v>>huffRootBits)&(1<<(e.bits-huffRootBits)-1))
		e = h.t[idx]
		b.skip(huffRootBits + uint(e.bits))
		return int(e.value)
	}
	b.skip(uint(e.bits))
	return int(e.value)
}

func (b *lbits) skip(n uint) {
	if b.nbits < n {
		b.eos = true
		b.val, b.nbits = 0, 0
		return
	}
	b.val >>= n
	b.nbits -= n
}

var codeLengthOrder = [19]uint8{17, 18, 0, 1, 2, 3, 4, 5, 16, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// readCode reads one prefix code over an alphabet of the given size.
func (d *vp8lDecoder) readCode(h *huffman, alphabet int) error {
	b := &d.br
	lengths := d.lengths[:alphabet]
	clear(lengths)
	if b.read(1) == 1 { // simple code
		n := b.read(1) + 1
		first := b.read(1)
		s := int(b.read(1 + 7*uint(first)))
		if s < alphabet {
			lengths[s] = 1
		}
		if n == 2 {
			s = int(b.read(8))
			if s < alphabet {
				lengths[s] = 1
			}
		}
	} else {
		var cl [19]uint8
		n := int(b.read(4)) + 4
		for i := 0; i < n; i++ {
			cl[codeLengthOrder[i]] = uint8(b.read(3))
		}
		var clh huffman
		if !clh.build(cl[:]) {
			return errVP8L
		}
		max := alphabet
		if b.read(1) == 1 {
			nb := 2 + 2*uint(b.read(3))
			max = 2 + int(b.read(nb))
			if max > alphabet {
				return errVP8L
			}
		}
		prev := uint8(8)
		for s := 0; s < alphabet && !b.eos; {
			if max == 0 {
				break
			}
			max--
			c := b.decode(&clh)
			switch {
			case c < 16:
				lengths[s] = uint8(c)
				s++
				if c != 0 {
					prev = uint8(c)
				}
			default:
				var rep int
				var l uint8
				switch c {
				case 16:
					rep, l = 3+int(b.read(2)), prev
				case 17:
					rep = 3 + int(b.read(3))
				default:
					rep = 11 + int(b.read(7))
				}
				if s+rep > alphabet {
					return errVP8L
				}
				for ; rep > 0; rep-- {
					lengths[s] = l
					s++
				}
			}
		}
	}
	if b.eos {
		return errVP8LEOF
	}
	if !h.build(lengths) {
		return errVP8L
	}
	return nil
}

type htreeGroup [5]huffman

const (
	numLiteral = 256
	numLength  = 24
	numDist    = 40
)

type transform struct {
	kind  int
	bits  uint
	xsize int // width before this transform (the decoded width)
	data  []uint32
}

type vp8lDecoder struct {
	br         lbits
	lengths    []uint8
	transforms []transform
	maxPixels  int
}

// decodeVP8L decodes a full VP8L stream (with its 5-byte header) to ARGB.
func decodeVP8L(data []byte, maxPixels int) (pix []uint32, w, h int, err error) {
	if len(data) < 5 || data[0] != 0x2f {
		return nil, 0, 0, errVP8L
	}
	d := &vp8lDecoder{br: lbits{data: data[1:]}, maxPixels: maxPixels}
	w = int(d.br.read(14)) + 1
	h = int(d.br.read(14)) + 1
	alphaUsed := d.br.read(1) == 1
	if d.br.read(3) != 0 {
		return nil, 0, 0, errVP8L
	}
	pix, err = d.decodeImage(w, h)
	if err == nil && !alphaUsed {
		// libwebp reports such images as opaque and dwebp, Pillow and
		// browsers show them so, whatever alpha the pixels carry.
		for i := range pix {
			pix[i] |= 0xff000000
		}
	}
	return pix, w, h, err
}

// decodeVP8LHeaderless decodes the lossless stream inside an ALPH chunk,
// which has no header; the size comes from the frame.
func decodeVP8LHeaderless(data []byte, w, h, maxPixels int) ([]uint32, error) {
	d := &vp8lDecoder{br: lbits{data: data}, maxPixels: maxPixels}
	return d.decodeImage(w, h)
}

func (d *vp8lDecoder) decodeImage(w, h int) ([]uint32, error) {
	if d.maxPixels > 0 && w*h > d.maxPixels {
		return nil, errTooBig
	}
	d.lengths = make([]uint8, numLiteral+numLength+(1<<11))
	xsize := w
	var seen [4]bool
	for d.br.read(1) == 1 {
		t := transform{kind: int(d.br.read(2)), xsize: xsize}
		if seen[t.kind] {
			return nil, errVP8L
		}
		seen[t.kind] = true
		switch t.kind {
		case 0, 1: // predictor, color
			t.bits = uint(d.br.read(3)) + 2
			var err error
			t.data, err = d.decodeEntropyImage(subSize(xsize, t.bits), subSize(h, t.bits), false)
			if err != nil {
				return nil, err
			}
		case 2: // subtract green
		case 3: // color indexing
			n := int(d.br.read(8)) + 1
			switch {
			case n > 16:
				t.bits = 0
			case n > 4:
				t.bits = 1
			case n > 2:
				t.bits = 2
			default:
				t.bits = 3
			}
			pal, err := d.decodeEntropyImage(n, 1, false)
			if err != nil {
				return nil, err
			}
			full := make([]uint32, 256)
			var prev uint32
			for i, c := range pal {
				prev = addPixels(prev, c)
				full[i] = prev
			}
			t.data = full
			xsize = subSize(xsize, t.bits)
		}
		if d.br.eos {
			return nil, errVP8LEOF
		}
		d.transforms = append(d.transforms, t)
	}
	pix, err := d.decodeEntropyImage(xsize, h, true)
	if err != nil {
		return nil, err
	}
	for i := len(d.transforms) - 1; i >= 0; i-- {
		pix = d.transforms[i].inverse(pix, h)
	}
	return pix, nil
}

func subSize(size int, bits uint) int {
	return (size + 1<<bits - 1) >> bits
}

// decodeEntropyImage decodes an entropy-coded image. Only the main image
// (level0) may have a meta prefix-code image.
func (d *vp8lDecoder) decodeEntropyImage(w, h int, level0 bool) ([]uint32, error) {
	b := &d.br
	cacheBits := uint(0)
	if b.read(1) == 1 {
		cacheBits = uint(b.read(4))
		if cacheBits < 1 || cacheBits > 11 {
			return nil, errVP8L
		}
	}
	metaBits := uint(0)
	var meta []uint32
	numGroups := 1
	if level0 && b.read(1) == 1 {
		metaBits = uint(b.read(3)) + 2
		var err error
		meta, err = d.decodeEntropyImage(subSize(w, metaBits), subSize(h, metaBits), false)
		if err != nil {
			return nil, err
		}
		for i, m := range meta {
			g := int(m>>8) & 0xffff
			meta[i] = uint32(g)
			if g >= numGroups {
				numGroups = g + 1
			}
		}
	}
	if b.eos {
		return nil, errVP8LEOF
	}
	// Each group costs at least 20 bits; reject impossible counts before
	// allocating.
	if numGroups*20 > b.remaining() {
		return nil, errVP8LEOF
	}
	// Map the used group indices onto a dense range so unused groups,
	// which must still be read, cost no memory.
	var mapping []int32
	used := numGroups
	if meta != nil && numGroups > 1 {
		mapping = make([]int32, numGroups)
		for i := range mapping {
			mapping[i] = -1
		}
		used = 0
		for i, m := range meta {
			if mapping[m] < 0 {
				mapping[m] = int32(used)
				used++
			}
			meta[i] = uint32(mapping[m])
		}
	}
	groups := make([]htreeGroup, used)
	var scratch htreeGroup
	cacheSize := 0
	if cacheBits > 0 {
		cacheSize = 1 << cacheBits
	}
	sizes := [5]int{numLiteral + numLength + cacheSize, 256, 256, 256, numDist}
	for g := 0; g < numGroups; g++ {
		dst := &scratch
		if mapping == nil {
			dst = &groups[g]
		} else if mapping[g] >= 0 {
			dst = &groups[mapping[g]]
		}
		for k := 0; k < 5; k++ {
			if err := d.readCode(&dst[k], sizes[k]); err != nil {
				return nil, err
			}
		}
	}
	return d.decodePixels(w, h, groups, meta, metaBits, cacheBits)
}

func (d *vp8lDecoder) decodePixels(w, h int, groups []htreeGroup, meta []uint32, metaBits, cacheBits uint) ([]uint32, error) {
	if d.maxPixels > 0 && w*h > d.maxPixels {
		return nil, errTooBig
	}
	b := &d.br
	pix := make([]uint32, w*h)
	var cache []uint32
	cacheShift := 32 - cacheBits
	if cacheBits > 0 {
		cache = make([]uint32, 1<<cacheBits)
	}
	metaW := subSize(w, metaBits)
	mask := 0
	if meta != nil {
		mask = 1<<metaBits - 1
	}
	g := &groups[0]
	groupAt := func(x, y int) *htreeGroup {
		if meta == nil {
			return &groups[0]
		}
		return &groups[meta[(y>>metaBits)*metaW+(x>>metaBits)]]
	}
	lastCached := 0
	x, y := 0, 0
	n := len(pix)
	for pos := 0; pos < n; {
		if x&mask == 0 {
			g = groupAt(x, y)
		}
		s := b.decode(&g[0])
		switch {
		case s < numLiteral:
			r := b.decode(&g[1])
			bl := b.decode(&g[2])
			a := b.decode(&g[3])
			pix[pos] = uint32(a)<<24 | uint32(r)<<16 | uint32(s)<<8 | uint32(bl)
			pos++
			x++
			if x >= w {
				x = 0
				y++
			}
		case s < numLiteral+numLength:
			length := prefixValue(b, s-numLiteral)
			ds := b.decode(&g[4])
			dist := planeToDistance(w, prefixValue(b, ds))
			if b.eos {
				return nil, errVP8LEOF
			}
			if dist > pos || length > n-pos {
				return nil, errVP8L
			}
			src := pos - dist
			for i := 0; i < length; i++ {
				pix[pos+i] = pix[src+i]
			}
			pos += length
			x += length
			for x >= w {
				x -= w
				y++
			}
			if pos < n && x&mask != 0 {
				g = groupAt(x, y)
			}
		default:
			k := s - numLiteral - numLength
			if cache == nil || k >= len(cache) {
				return nil, errVP8L
			}
			for ; lastCached < pos; lastCached++ {
				c := pix[lastCached]
				cache[(0x1e35a7bd*c)>>cacheShift] = c
			}
			pix[pos] = cache[k]
			pos++
			x++
			if x >= w {
				x = 0
				y++
			}
		}
		if b.eos {
			return nil, errVP8LEOF
		}
		if cache != nil {
			for ; lastCached < pos; lastCached++ {
				c := pix[lastCached]
				cache[(0x1e35a7bd*c)>>cacheShift] = c
			}
		}
	}
	return pix, nil
}

func prefixValue(b *lbits, code int) int {
	if code < 4 {
		return code + 1
	}
	extra := uint(code-2) >> 1
	offset := (2 + code&1) << extra
	return offset + int(b.read(extra)) + 1
}

var codeToPlane = [120]uint8{
	0x18, 0x07, 0x17, 0x19, 0x28, 0x06, 0x27, 0x29, 0x16, 0x1a, 0x26, 0x2a,
	0x38, 0x05, 0x37, 0x39, 0x15, 0x1b, 0x36, 0x3a, 0x25, 0x2b, 0x48, 0x04,
	0x47, 0x49, 0x14, 0x1c, 0x35, 0x3b, 0x46, 0x4a, 0x24, 0x2c, 0x58, 0x45,
	0x4b, 0x34, 0x3c, 0x03, 0x57, 0x59, 0x13, 0x1d, 0x56, 0x5a, 0x23, 0x2d,
	0x44, 0x4c, 0x55, 0x5b, 0x33, 0x3d, 0x68, 0x02, 0x67, 0x69, 0x12, 0x1e,
	0x66, 0x6a, 0x22, 0x2e, 0x54, 0x5c, 0x43, 0x4d, 0x65, 0x6b, 0x32, 0x3e,
	0x78, 0x01, 0x77, 0x79, 0x53, 0x5d, 0x11, 0x1f, 0x64, 0x6c, 0x42, 0x4e,
	0x76, 0x7a, 0x21, 0x2f, 0x75, 0x7b, 0x31, 0x3f, 0x63, 0x6d, 0x52, 0x5e,
	0x00, 0x74, 0x7c, 0x41, 0x4f, 0x10, 0x20, 0x62, 0x6e, 0x30, 0x73, 0x7d,
	0x51, 0x5f, 0x40, 0x72, 0x7e, 0x61, 0x6f, 0x50, 0x71, 0x7f, 0x60, 0x70,
}

func planeToDistance(xsize, code int) int {
	if code > 120 {
		return code - 120
	}
	c := codeToPlane[code-1]
	yo := int(c >> 4)
	xo := 8 - int(c&0xf)
	d := yo*xsize + xo
	if d < 1 {
		return 1
	}
	return d
}

func addPixels(a, b uint32) uint32 {
	ag := (a & 0xff00ff00) + (b & 0xff00ff00)
	rb := (a & 0x00ff00ff) + (b & 0x00ff00ff)
	return ag&0xff00ff00 | rb&0x00ff00ff
}

func average2(a, b uint32) uint32 {
	return (((a ^ b) & 0xfefefefe) >> 1) + (a & b)
}

func clampByte(v int32) uint32 {
	if uint32(v) > 255 {
		if v < 0 {
			return 0
		}
		return 255
	}
	return uint32(v)
}

func clampAddSubtractFull(a, b, c uint32) uint32 {
	var r uint32
	for s := uint(0); s < 32; s += 8 {
		v := int32(a>>s&0xff) + int32(b>>s&0xff) - int32(c>>s&0xff)
		r |= clampByte(v) << s
	}
	return r
}

func clampAddSubtractHalf(a, b uint32) uint32 {
	var r uint32
	for s := uint(0); s < 32; s += 8 {
		x := int32(a >> s & 0xff)
		y := int32(b >> s & 0xff)
		r |= clampByte(x+(x-y)/2) << s
	}
	return r
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func selectPred(l, t, tl uint32) uint32 {
	var pl, pt int32
	for s := uint(0); s < 32; s += 8 {
		pl += abs32(int32(t>>s&0xff) - int32(tl>>s&0xff))
		pt += abs32(int32(l>>s&0xff) - int32(tl>>s&0xff))
	}
	if pl < pt {
		return l
	}
	return t
}

func predict(mode uint32, l, t, tr, tl uint32) uint32 {
	switch mode {
	case 1:
		return l
	case 2:
		return t
	case 3:
		return tr
	case 4:
		return tl
	case 5:
		return average2(average2(l, tr), t)
	case 6:
		return average2(l, tl)
	case 7:
		return average2(l, t)
	case 8:
		return average2(tl, t)
	case 9:
		return average2(t, tr)
	case 10:
		return average2(average2(l, tl), average2(t, tr))
	case 11:
		return selectPred(l, t, tl)
	case 12:
		return clampAddSubtractFull(l, t, tl)
	case 13:
		return clampAddSubtractHalf(average2(l, t), tl)
	}
	return 0xff000000
}

func colorDelta(t, c uint8) int32 {
	return (int32(int8(t)) * int32(int8(c))) >> 5
}

func (t *transform) inverse(in []uint32, h int) []uint32 {
	w := t.xsize
	switch t.kind {
	case 0: // predictor
		p := in
		bw := subSize(w, t.bits)
		// First row: pixel 0 predicts black, the rest predict L.
		p[0] = addPixels(p[0], 0xff000000)
		for x := 1; x < w; x++ {
			p[x] = addPixels(p[x], p[x-1])
		}
		for y := 1; y < h; y++ {
			row := y * w
			p[row] = addPixels(p[row], p[row-w])
			mrow := t.data[(y>>t.bits)*bw:]
			for x := 1; x < w; x++ {
				mode := (mrow[x>>t.bits] >> 8) & 0xf
				i := row + x
				// TR of the last column is the first pixel of this row,
				// which linear addressing gives for free.
				p[i] = addPixels(p[i], predict(mode, p[i-1], p[i-w], p[i-w+1], p[i-w-1]))
			}
		}
		return p
	case 1: // color transform
		bw := subSize(w, t.bits)
		for y := 0; y < h; y++ {
			mrow := t.data[(y>>t.bits)*bw:]
			row := in[y*w : y*w+w]
			for x, c := range row {
				m := mrow[x>>t.bits]
				g2r, g2b, r2b := uint8(m), uint8(m>>8), uint8(m>>16)
				g := uint8(c >> 8)
				r := uint8(c>>16) + uint8(colorDelta(g2r, g))
				bl := uint8(c) + uint8(colorDelta(g2b, g)) + uint8(colorDelta(r2b, r))
				row[x] = c&0xff00ff00 | uint32(r)<<16 | uint32(bl)
			}
		}
		return in
	case 2: // subtract green
		for i, c := range in {
			g := (c >> 8) & 0xff
			rb := (c & 0x00ff00ff) + (g<<16 | g)
			in[i] = c&0xff00ff00 | rb&0x00ff00ff
		}
		return in
	default: // color indexing
		pal := t.data
		if t.bits == 0 {
			for i, c := range in {
				in[i] = pal[(c>>8)&0xff]
			}
			return in
		}
		out := make([]uint32, w*h)
		pw := subSize(w, t.bits)
		bitsPer := uint(8) >> t.bits
		xmask := 1<<t.bits - 1
		vmask := uint32(1)<<bitsPer - 1
		for y := 0; y < h; y++ {
			src := in[y*pw:]
			dst := out[y*w : y*w+w]
			for x := range dst {
				v := (src[x>>t.bits] >> 8) >> (bitsPer * uint(x&xmask)) & vmask
				dst[x] = pal[v]
			}
		}
		return out
	}
}
