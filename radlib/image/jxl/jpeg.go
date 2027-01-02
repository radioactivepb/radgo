package jxl

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/bits"

	"git.radon.win/radon/radgo/radlib/compress/brotli"
)

// JPEG returns the JPEG file that a JPEG XL file was made of, each byte as it
// was. Info.HasJPEG says which files can do that; for others the error is
// [ErrNoJPEG].
func (d *Decoder) JPEG(data []byte) (file []byte, err error) {
	defer catch(&err)
	c, h, r := open(data)
	if c.jpeg == nil {
		return nil, ErrNoJPEG
	}
	if h.xyb {
		fail("JPEG with other colors")
	}
	j := readJPEG(c.jpeg)
	j.metadata(c, h.profile)
	pixels, total := d.limits()
	dec := newDecoder(h, r, pixels, total)
	f := readFrameHeader(r, h, false)
	if f.modular || f.flags&flagUseDC != 0 || f.transform == transformXYB || f.upsampling != 1 {
		fail("frame is not of a JPEG")
	}
	if f.width > 65535 || f.height > 65535 {
		fail("size of a JPEG")
	}
	fr := dec.begin(f)
	fr.jpeg = j
	j.plan(f)
	fr.read()
	return j.write(), nil
}

// A jpegFile is what a JPEG has besides its coefficients, and then those too.
type jpegFile struct {
	markers    []byte
	app        [][]byte
	appKinds   []uint32
	comments   [][]byte
	quant      []jpegQuant
	components []jpegComponent
	codes      []jpegCode
	scans      []jpegScan
	restart    int
	between    [][]byte
	tail       []byte
	padding    []byte // bits that are not 1, or nil
	zeroPads   bool

	width, height int
	places        [3]int // of X or Cb, Y, B or Cr among the components, or -1
	scaled        [3][64]int32
	offset        [3]float32
}

const (
	appICC  = 1
	appExif = 2
	appXMP  = 3
)

var appNames = [4]string{appICC: "ICC_PROFILE\x00", appExif: "Exif\x00\x00", appXMP: "http://ns.adobe.com/xap/1.0/\x00"}

type jpegQuant struct {
	wide, last bool
	index      uint8
	values     [64]int32
}

type jpegComponent struct {
	id, quant     uint8
	h, v          int // sampling factors
	width, height int // in blocks
	coef          []int16
}

type jpegCode struct {
	slot   uint8 // 16 is added for those of the other coefficients
	last   bool
	counts [17]int
	values []uint16
}

type jpegScan struct {
	components []jpegScanComponent
	from, to   int
	high, low  int // bits
	resets     []uint32
	runs       []jpegRun
}

type jpegScanComponent struct{ component, dc, ac uint8 }

// jpegRun is a block with runs of zeros that it does not need.
type jpegRun struct{ block, count uint32 }

const maxJPEGExtras = 1 << 27

func readJPEG(data []byte) *jpegFile {
	r := newBitReader(data)
	j := &jpegFile{}
	r.bool() // whether it is gray, which follows again
	apps, comments, scans, between, dri := 0, 0, 0, 0, false
	for {
		m := uint8(r.bits(6)) + 0xc0
		j.markers = append(j.markers, m)
		switch {
		case m&0xf0 == 0xe0:
			apps++
		case m == 0xfe:
			comments++
		case m == 0xda:
			scans++
		case m == 0xff:
			between++
		case m == 0xdd:
			dri = true
		}
		if m == 0xd9 {
			break
		}
		if len(j.markers) >= 16384 {
			fail("markers of a JPEG")
		}
	}
	r.check()
	if scans == 0 {
		fail("JPEG without a scan")
	}
	total := 0
	size := func(n int) int {
		if total += n; total > maxJPEGExtras {
			tooLarge("parts of a JPEG")
		}
		return n
	}
	marker := func() int {
		n := int(r.bits(16)) + 1
		if n < 3 {
			fail("marker of a JPEG")
		}
		return size(n)
	}
	// What is compressed after the header, in its order.
	type piece struct {
		to     *[]byte
		n      int
		marker bool
	}
	var pieces []piece
	j.app, j.appKinds = make([][]byte, apps), make([]uint32, apps)
	for i := range j.app {
		kind := r.u32(dist{0, 0}, dist{0, 1}, dist{1, 2}, dist{2, 4})
		if kind > appXMP {
			fail("marker of a JPEG")
		}
		j.appKinds[i] = kind
		n := marker()
		if kind == 0 {
			pieces = append(pieces, piece{&j.app[i], n, true})
			continue
		}
		name := appNames[kind]
		extra := 3 + len(name)
		if kind == appICC {
			extra += 2
		}
		if n < extra {
			fail("marker of a JPEG")
		}
		r.check()
		m := make([]byte, n)
		m[0] = 0xe1
		if kind == appICC {
			m[0] = 0xe2
		}
		m[1], m[2] = byte((n-1)>>8), byte(n-1)
		copy(m[3:], name)
		j.app[i] = m
	}
	j.comments = make([][]byte, comments)
	for i := range j.comments {
		pieces = append(pieces, piece{&j.comments[i], marker(), true})
	}

	n := r.u32(dist{0, 1}, dist{0, 2}, dist{0, 3}, dist{0, 4})
	if n == 4 {
		fail("quantizers of a JPEG")
	}
	j.quant = make([]jpegQuant, n)
	for i := range j.quant {
		j.quant[i] = jpegQuant{wide: r.bool(), index: uint8(r.bits(2)), last: r.bool()}
	}
	ids := []uint8{1, 2, 3}
	switch r.bits(2) {
	case 0:
		ids = ids[:1]
	case 2:
		ids = []uint8("RGB")
	case 3:
		n := r.u32(dist{0, 1}, dist{0, 2}, dist{0, 3}, dist{0, 4})
		if n != 1 && n != 3 {
			fail("components of a JPEG")
		}
		ids = ids[:n]
		for i := range ids {
			ids[i] = uint8(r.bits(8))
		}
	}
	j.components = make([]jpegComponent, len(ids))
	var used [4]bool
	for i, id := range ids {
		q := uint8(r.bits(2))
		if int(q) >= len(j.quant) {
			fail("quantizers of a JPEG")
		}
		used[q] = true
		j.components[i] = jpegComponent{id: id, quant: q}
	}
	if !used[0] {
		fail("quantizers of a JPEG")
	}

	j.codes = make([]jpegCode, r.u32(dist{0, 4}, dist{3, 2}, dist{4, 10}, dist{6, 26}))
	for i := range j.codes {
		c := &j.codes[i]
		if r.bool() {
			c.slot = 16
		}
		c.slot |= uint8(r.bits(2))
		c.last = r.bool()
		all := 0
		for k := range c.counts {
			c.counts[k] = int(r.u32(dist{0, 0}, dist{0, 1}, dist{3, 2}, dist{8, 0}))
			all += c.counts[k]
		}
		if all == 0 {
			continue
		}
		if all > 257 {
			fail("code of a JPEG")
		}
		var seen [257]bool
		c.values = make([]uint16, all)
		for k := range c.values {
			v := r.u32(dist{2, 0}, dist{2, 4}, dist{4, 8}, dist{8, 1})
			if seen[v] || (v == 256) != (k == all-1) || c.slot < 16 && v >= 12 && v != 256 {
				fail("code of a JPEG")
			}
			seen[v] = true
			c.values[k] = uint16(v)
		}
		r.check()
	}

	j.scans = make([]jpegScan, scans)
	for i := range j.scans {
		s := &j.scans[i]
		n := r.u32(dist{0, 1}, dist{0, 2}, dist{0, 3}, dist{0, 4})
		if n == 4 {
			fail("scan of a JPEG")
		}
		s.from, s.to, s.low, s.high = int(r.bits(6)), int(r.bits(6)), int(r.bits(4)), int(r.bits(4))
		s.components = make([]jpegScanComponent, n)
		for k := range s.components {
			c := jpegScanComponent{component: uint8(r.bits(2)), ac: uint8(r.bits(2)), dc: uint8(r.bits(2))}
			if int(c.component) >= len(j.components) {
				fail("scan of a JPEG")
			}
			s.components[k] = c
		}
		r.u32(dist{0, 0}, dist{0, 1}, dist{0, 2}, dist{3, 3})
		r.check()
	}
	if dri {
		j.restart = int(r.bits(16))
	}
	for i := range j.scans {
		s := &j.scans[i]
		next := uint32(0)
		block := func() uint32 {
			b := next + r.u32(dist{0, 0}, dist{3, 1}, dist{5, 9}, dist{28, 41})
			if b >= 3<<26 {
				fail("block of a JPEG")
			}
			next = b + 1
			r.check()
			return b
		}
		for range r.u32(dist{0, 0}, dist{2, 1}, dist{4, 4}, dist{16, 20}) {
			s.resets = append(s.resets, block())
		}
		next = 0
		for range r.u32(dist{0, 0}, dist{2, 1}, dist{4, 4}, dist{16, 20}) {
			count := r.u32(dist{0, 1}, dist{2, 2}, dist{4, 5}, dist{8, 20})
			if count > 4 {
				fail("zeros of a JPEG")
			}
			s.runs = append(s.runs, jpegRun{block(), count})
		}
	}
	j.between = make([][]byte, between)
	for i := range j.between {
		pieces = append(pieces, piece{&j.between[i], size(int(r.bits(16))), false})
	}
	tail := size(int(r.u32(dist{0, 0}, dist{8, 1}, dist{16, 257}, dist{22, 65793})))
	pieces = append(pieces, piece{&j.tail, tail, false})
	if j.zeroPads = r.bool(); j.zeroPads {
		n := int(r.bits(24))
		if n > 8*len(data) {
			fail("padding of a JPEG")
		}
		j.padding = make([]byte, n)
		for i := range j.padding {
			j.padding[i] = byte(r.bits(1))
		}
	}
	r.check()
	r.align()

	b := brotli.NewReader(bytes.NewReader(data[r.consumed()/8:]))
	for _, p := range pieces {
		// What is there is read before anything is made for what was said.
		part, err := io.ReadAll(io.LimitReader(b, int64(p.n)))
		if err != nil || len(part) != p.n {
			fail("parts of a JPEG")
		}
		if p.marker && int(part[1])<<8+int(part[2])+1 != len(part) {
			fail("marker of a JPEG")
		}
		*p.to = part
	}
	if n, err := b.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		fail("parts of a JPEG")
	}
	return j
}

// metadata fills in the markers with what the file has elsewhere.
func (j *jpegFile) metadata(c *container, profile []byte) {
	chunks := 0
	for _, k := range j.appKinds {
		if k == appICC {
			chunks++
		}
	}
	index, exif, xmp := 0, false, false
	rest := profile
	for i, k := range j.appKinds {
		m := j.app[i]
		name := 3 + len(appNames[k])
		switch {
		case k == appICC:
			index++
			m[name], m[name+1] = byte(index), byte(chunks)
			n := copy(m[name+2:], rest)
			if n != len(m)-name-2 {
				fail("color profile of a JPEG")
			}
			rest = rest[n:]
		case k == appExif && !exif:
			exif = true
			if len(c.exifBox) != len(m)-name+4 {
				fail("Exif of a JPEG")
			}
			copy(m[name:], c.exifBox[4:])
		case k == appXMP && !xmp:
			xmp = true
			if len(c.xmp) != len(m)-name {
				fail("XMP of a JPEG")
			}
			copy(m[name:], c.xmp)
		}
	}
	if chunks > 0 && len(rest) > 0 && len(rest) < len(profile) {
		fail("color profile of a JPEG")
	}
}

// plan makes room for the coefficients.
func (j *jpegFile) plan(f *frameHeader) {
	j.width, j.height = f.width, f.height
	j.places = [3]int{1, 0, 2}
	if f.transform == transformNone {
		j.places = [3]int{0, 1, 2}
	}
	if len(j.components) == 1 {
		j.places = [3]int{-1, 0, -1}
	}
	for c, at := range j.places {
		if at < 0 {
			continue
		}
		p := &j.components[at]
		p.h, p.v = 1<<f.samplingH[c], 1<<f.samplingV[c]
		p.width, p.height = f.blocksX>>f.shiftH[c], f.blocksY>>f.shiftV[c]
		p.coef = make([]int16, 64*p.width*p.height)
	}
}

// tables takes over the quantizers.
func (j *jpegFile) tables(d *dctFrame) {
	t := &d.tables[0]
	fr := d.fr
	if t.mode != quantRaw || abs(t.unit-1./(8*255)) > 1e-8 {
		fail("quantizers are not of a JPEG")
	}
	if fr.baseX != 0 || fr.baseB != 0 || d.dcX != 0 || d.dcB != 0 || d.factor != 1./84 {
		fail("colors are not of a JPEG")
	}
	var set [4]bool
	for c, at := range j.places {
		if fr.f.transform == transformNone {
			j.offset[c] = float32(1024 / t.raw[64*c])
		}
		for i := range 64 {
			num, den := t.raw[64+i], t.raw[64*c+i]
			if num >= 1<<16 || den >= 1<<16 {
				fail("quantizers are not of a JPEG")
			}
			j.scaled[c][i] = num << 11 / den
		}
		if at < 0 {
			continue
		}
		q := &j.quant[j.components[at].quant]
		set[j.components[at].quant] = true
		for i := range q.values {
			q.values[i] = t.raw[64*c+i&7*8+i>>3]
		}
	}
	for i := range j.quant {
		if !set[i] && i > 0 {
			j.quant[i].values = j.quant[i-1].values
		}
	}
}

// block takes over the coefficients of a color of a block. luma are those of
// the luma, or nil.
func (j *jpegFile) block(c, x, y int, q, luma *[64]int32, part int8, dc float32) {
	at := j.places[c]
	if at < 0 {
		return
	}
	p := &j.components[at]
	out := (*[64]int16)(p.coef[64*(y*p.width+x):])
	scale := int32(part) * 2048 / 84
	for i, v := range q {
		if luma != nil && scale != 0 {
			s := (j.scaled[c][i]*scale + 1024) >> 11
			v += (luma[i]*s + 1024) >> 11
		}
		if v < -4095 || v > 4095 {
			if i > 0 {
				fail("coefficient of a JPEG")
			}
			v = 0
		}
		out[i&7*8+i>>3] = int16(v)
	}
	out[0] = int16(max(-2047, min(dc-j.offset[c], 2047)))
}

var zigzag = [64]uint8{
	0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
}

// jpegWriter writes the file.
type jpegWriter struct {
	*jpegFile
	out []byte

	acc     uint64 // bits that are not written yet, at its end
	n       uint
	padding []byte

	dc, ac      [4]*jpegTable
	progressive bool
	restart     int

	// Blocks that end before their last coefficient, and bits for them.
	ends    int
	endCode *jpegTable
	refined []uint8

	work int // blocks
}

type jpegTable struct {
	length [256]uint8
	code   [256]uint16
}

func (w *jpegWriter) bits(v uint32, n uint) {
	w.acc = w.acc<<n | uint64(v)&(1<<n-1)
	for w.n += n; w.n >= 8; w.n -= 8 {
		b := byte(w.acc >> (w.n - 8))
		if w.out = append(w.out, b); b == 0xff {
			w.out = append(w.out, 0)
		}
	}
}

func (w *jpegWriter) symbol(t *jpegTable, v int) {
	n := t.length[v]
	if n == 0 {
		fail("code of a JPEG misses a symbol")
	}
	w.bits(uint32(t.code[v]), uint(n))
}

// pad fills the last byte.
func (w *jpegWriter) pad() {
	for w.n&7 != 0 {
		b := uint32(1)
		if w.zeroPads {
			if len(w.padding) == 0 {
				fail("padding of a JPEG")
			}
			b = uint32(w.padding[0])
			w.padding = w.padding[1:]
		}
		w.bits(b, 1)
	}
}

func (j *jpegFile) write() []byte {
	w := &jpegWriter{jpegFile: j, padding: j.padding}
	w.out = append(w.out, 0xff, 0xd8)
	app, comments, between, codes, quant, scan := j.app, j.comments, j.between, j.codes, j.quant, j.scans
	for _, m := range j.markers {
		switch {
		case m == 0xff:
			w.out = append(w.out, between[0]...)
			between = between[1:]
			continue
		case m&0xf0 == 0xe0:
			w.out = append(append(w.out, 0xff), app[0]...)
			app = app[1:]
			continue
		case m == 0xfe:
			w.out = append(append(w.out, 0xff), comments[0]...)
			comments = comments[1:]
			continue
		}
		w.out = append(w.out, 0xff, m)
		start := len(w.out)
		w.out = append(w.out, 0, 0)
		switch {
		case m == 0xc0 || m == 0xc1 || m == 0xc2 || m == 0xc9 || m == 0xca:
			if m <= 0xc2 {
				w.progressive = m == 0xc2
			}
			w.out = append(w.out, 8, byte(j.height>>8), byte(j.height), byte(j.width>>8), byte(j.width), byte(len(j.components)))
			for i := range j.components {
				c := &j.components[i]
				w.out = append(w.out, c.id, byte(c.h<<4|c.v), j.quant[c.quant].index)
			}
		case m == 0xc4:
			for {
				if len(codes) == 0 {
					fail("codes of a JPEG")
				}
				c := codes[0]
				codes = codes[1:]
				if len(c.values) == 0 {
					break
				}
				w.addCode(&c)
				if c.last {
					break
				}
			}
		case m >= 0xd0 && m < 0xd8:
			w.out = w.out[:start]
			continue
		case m == 0xd9:
			w.out = append(w.out[:start], j.tail...)
			return w.out
		case m == 0xda:
			s := &scan[0]
			scan = scan[1:]
			w.out = append(w.out, byte(len(s.components)))
			for _, c := range s.components {
				w.out = append(w.out, j.components[c.component].id, c.dc<<4|c.ac)
			}
			w.out = append(w.out, byte(s.from), byte(s.to), byte(s.high<<4|s.low))
			binary.BigEndian.PutUint16(w.out[start:], uint16(len(w.out)-start))
			w.scan(s)
			continue
		case m == 0xdb:
			for {
				if len(quant) == 0 {
					fail("quantizers of a JPEG")
				}
				q := &quant[0]
				quant = quant[1:]
				if !q.wide {
					w.out = append(w.out, q.index)
				} else {
					w.out = append(w.out, 16|q.index)
				}
				for _, i := range zigzag {
					if q.wide {
						w.out = append(w.out, byte(q.values[i]>>8))
					}
					w.out = append(w.out, byte(q.values[i]))
				}
				if q.last {
					break
				}
			}
		case m == 0xdd:
			w.restart = j.restart
			w.out = append(w.out, byte(j.restart>>8), byte(j.restart))
		default:
			fail("marker of a JPEG")
		}
		binary.BigEndian.PutUint16(w.out[start:], uint16(len(w.out)-start))
	}
	return w.out
}

// addCode writes a Huffman code and makes its table. The last of its symbols is
// one that no JPEG has, for the code of ones only.
func (w *jpegWriter) addCode(c *jpegCode) {
	w.out = append(w.out, c.slot)
	longest := 16
	for longest > 0 && c.counts[longest] == 0 {
		longest--
	}
	t := &jpegTable{}
	next, code := 0, uint32(0)
	for n := 1; n <= 16; n++ {
		count := c.counts[n]
		if n == longest {
			count--
		}
		w.out = append(w.out, byte(count))
		for range count {
			v := c.values[next]
			next++
			if code >= 1<<n {
				fail("code of a JPEG")
			}
			t.length[v], t.code[v] = uint8(n), uint16(code)
			code++
		}
		code <<= 1
	}
	if next != len(c.values)-1 {
		fail("code of a JPEG")
	}
	for _, v := range c.values[:next] {
		w.out = append(w.out, byte(v))
	}
	if c.slot >= 16 {
		w.ac[c.slot-16] = t
	} else {
		w.dc[c.slot] = t
	}
}

func (w *jpegWriter) scan(s *jpegScan) {
	from, to, high, low := 0, 63, 0, 0
	if w.progressive {
		from, to, high, low = s.from, s.to, s.high, s.low
	}
	sequential := !w.progressive || high == 0 && low == 0 && from == 0 && to == 63
	first := &w.components[s.components[0].component]
	mostH, mostV, groupH, groupV := 1, 1, first.h, first.v
	for i := range w.components {
		mostH, mostV = max(mostH, w.components[i].h), max(mostV, w.components[i].v)
	}
	if len(s.components) > 1 {
		groupH, groupV = 1, 1
	}
	across, down := divCeil(w.width*groupH, 8*mostH), divCeil(w.height*groupV, 8*mostV)
	for _, c := range s.components {
		if from == 0 && w.dc[c.dc] == nil || to != 0 && w.ac[c.ac] == nil {
			fail("scan of a JPEG without its code")
		}
	}

	blocks := 0
	for _, sc := range s.components {
		c := &w.components[sc.component]
		nx, ny := 1, 1
		if len(s.components) > 1 {
			nx, ny = c.h, c.v
		}
		if across*nx > c.width || down*ny > c.height {
			fail("size of a component of a JPEG")
		}
		blocks += across * nx * down * ny
	}
	// Files with many passes have 10 or so.
	if w.work += blocks; w.work > 1<<20+128*3*divCeil(w.width, 8)*divCeil(w.height, 8) {
		tooLarge("scans of a JPEG")
	}

	var last [4]int
	resets, runs := s.resets, s.runs
	left, mark := w.restart, byte(0)
	block := uint32(0)
	for my := range down {
		for mx := range across {
			if w.restart > 0 && left == 0 {
				w.flush()
				w.pad()
				w.out = append(w.out, 0xff, 0xd0+mark)
				mark = (mark + 1) & 7
				left = w.restart
				last = [4]int{}
			}
			for _, sc := range s.components {
				c := &w.components[sc.component]
				nx, ny := 1, 1
				if len(s.components) > 1 {
					nx, ny = c.h, c.v
				}
				for iy := range ny {
					for ix := range nx {
						if len(resets) > 0 && resets[0] == block {
							w.flush()
							resets = resets[1:]
						}
						zeros := 0
						if len(runs) > 0 && runs[0].block == block {
							zeros = int(runs[0].count)
							runs = runs[1:]
						}
						coef := (*[64]int16)(c.coef[64*((my*ny+iy)*c.width+mx*nx+ix):])
						dc, ac := w.dc[sc.dc], w.ac[sc.ac]
						switch {
						case sequential:
							w.block(coef, dc, ac, 0, 63, 0, zeros, true, &last[sc.component])
						case high == 0:
							w.block(coef, dc, ac, from, to, low, zeros, false, &last[sc.component])
						default:
							w.refine(coef, ac, from, to, low)
						}
						block++
					}
				}
			}
			left--
		}
	}
	w.flush()
	w.pad()
}

// signed writes a number with as many bits as it needs.
func (w *jpegWriter) signed(v int, n uint) {
	if v < 0 {
		v--
	}
	w.bits(uint32(v), n)
}

func bitsOf(v int) uint { return uint(bits.Len(uint(max(v, -v)))) }

// block writes the coefficients from to to of a block, without their low bits.
func (w *jpegWriter) block(coef *[64]int16, dc, ac *jpegTable, from, to, low, zeros int, sequential bool, last *int) {
	allowed := from > 0
	if from == 0 {
		v := int(coef[0]) >> low
		d := v - *last
		*last = v
		n := bitsOf(d)
		w.symbol(dc, int(n))
		w.signed(d, n)
		from = 1
	}
	if from > to {
		return
	}
	run := 0
	for k := from; k <= to; k++ {
		v := int(coef[zigzag[k]])
		if v < 0 {
			v = -(-v >> low)
		} else {
			v >>= low
		}
		if v == 0 {
			run++
			continue
		}
		w.flush()
		for ; run > 15; run -= 16 {
			w.symbol(ac, 0xf0)
		}
		n := bitsOf(v)
		w.symbol(ac, run<<4+int(n))
		w.signed(v, n)
		run = 0
	}
	if zeros > 0 {
		w.flush()
		for range zeros {
			w.symbol(ac, 0xf0)
			run -= 16
		}
	}
	switch {
	case run <= 0:
	case sequential:
		w.symbol(ac, 0)
	default:
		w.end(ac, nil)
		if !allowed {
			w.flush()
		}
	}
}

// end notes that a block has no more coefficients; such blocks are counted.
func (w *jpegWriter) end(t *jpegTable, refined []uint8) {
	if w.ends == 0 {
		w.endCode = t
	}
	w.ends++
	w.refined = append(w.refined, refined...)
	if w.ends == 0x7fff {
		w.flush()
	}
}

// flush writes the count of such blocks.
func (w *jpegWriter) flush() {
	if w.ends > 0 {
		n := log2Floor(w.ends)
		w.symbol(w.endCode, n<<4)
		w.bits(uint32(w.ends), uint(n))
		w.ends = 0
	}
	for _, b := range w.refined {
		w.bits(uint32(b), 1)
	}
	w.refined = w.refined[:0]
}

// refine writes a further bit of the coefficients of a block.
func (w *jpegWriter) refine(coef *[64]int16, ac *jpegTable, from, to, low int) {
	allowed := from > 0
	if from == 0 {
		w.bits(uint32(int(coef[0])>>low), 1)
		from = 1
	}
	if from > to {
		return
	}
	var values [64]int
	end := 0
	for k := from; k <= to; k++ {
		v := int(coef[zigzag[k]])
		if values[k] = max(v, -v) >> low; values[k] == 1 {
			end = k
		}
	}
	run := 0
	var buf [64]uint8
	pending := buf[:0]
	write := func() {
		for _, b := range pending {
			w.bits(uint32(b), 1)
		}
		pending = pending[:0]
	}
	for k := from; k <= to; k++ {
		v := values[k]
		if v == 0 {
			run++
			continue
		}
		for run > 15 && k <= end {
			w.flush()
			w.symbol(ac, 0xf0)
			run -= 16
			write()
		}
		if v > 1 {
			pending = append(pending, uint8(v&1))
			continue
		}
		w.flush()
		w.symbol(ac, run<<4+1)
		sign := uint32(1)
		if coef[zigzag[k]] < 0 {
			sign = 0
		}
		w.bits(sign, 1)
		write()
		run = 0
	}
	if run > 0 || len(pending) > 0 {
		w.end(ac, pending)
		if !allowed {
			w.flush()
		}
	}
}
