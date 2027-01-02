package mjpeg

import (
	"bytes"
	"encoding/binary"
)

// The markers after a byte 0xff.
const (
	markSOF0 = 0xc0 // and those after it, but for DHT, JPG and DAC
	markDHT  = 0xc4
	markJPG  = 0xc8
	markDAC  = 0xcc
	markRST0 = 0xd0
	markRST7 = 0xd7
	markSOI  = 0xd8
	markEOI  = 0xd9
	markSOS  = 0xda
	markDQT  = 0xdb
	markDRI  = 0xdd
	markAPP0 = 0xe0
	markAPP1 = 0xe1
	markAdob = 0xee
	markCOM  = 0xfe
	markTEM  = 0x01
)

// maxScans bounds the scans of a progressive image: with little data each of
// them can make work for the whole picture.
const maxScans = 64

// tables are what one image says and the next may leave out, except for the
// interval, which counts for one.
type tables struct {
	ready    bool // the usual ones are in place
	quant    [4][64]uint16
	hasQuant [4]bool
	huff     [2][4]spec // of DC and AC
	hasHuff  [2][4]bool
	interval int // of restart markers
}

// jpegImage is one JPEG image of a packet: a frame, or a field.
type jpegImage struct {
	data []byte // all of it

	width, height int
	comps         []component // none before the frame header
	store         [3]component
	across, down  int // in units of all components
	progressive   bool

	scans     []scan
	scanStore [3]scan
	allScans  int

	jfif, adobe, avi, quickTime, limited bool
	transform                            uint8 // Adobe's: 0 is none
	polarity                             uint8 // of the AVI1 marker: 1 is odd, which is the upper field, 2 even
	aspectX, aspectY                     int
}

type component struct {
	id, h, v, quant uint8
	scanned         bool
}

// scan is a part of the image that has the coefficients of some components.
type scan struct {
	comps    []scanComponent
	store    [3]scanComponent
	interval int
	data     []byte // with restart markers, and a 0 after each 0xff
	plain    bool   // without those
}

type scanComponent struct {
	index  int
	quant  [64]int32
	dc, ac int // in job.specs
}

func (m *jpegImage) reset() {
	*m = jpegImage{}
	m.scans = m.scanStore[:0]
}

// parse reads the one or two images of a packet.
func (d *Decoder) parse(j *job) error {
	if !d.tables.ready {
		d.tables.ready = true
		for class := range usual {
			for i, s := range usual[class] {
				d.tables.huff[class][i], d.tables.hasHuff[class][i] = s, true
			}
		}
	}
	j.specs = j.specs[:0]
	for i := range j.images {
		j.images[i].reset()
	}
	first, second := &j.images[0], &j.images[1]
	j.fields, j.lost = 1, false
	var next []byte
	var err error
	formatB := isFormatB(j.data)
	if formatB {
		next, err = d.parseB(j, first, j.data)
	} else {
		next, err = d.parseImage(j, first, j.data)
	}
	if err != nil {
		return err
	}
	if err := d.checkSize(first.width, first.height); err != nil {
		return err
	}
	if first.progressive || d.Height > 0 && first.height >= d.Height/4*3 {
		return nil
	}
	if d.Height <= 0 && first.polarity == 0 && !first.quickTime {
		return nil
	}
	if formatB {
		if isFormatB(next) {
			_, err = d.parseB(j, second, next)
		}
	} else {
		_, err = d.parseImage(j, second, next)
	}
	switch {
	case err == nil && !second.progressive && second.sameShape(first):
		j.fields = 2
	case d.Height > 0:
		// It may be left out if it is the same.
		j.lost = formatB && len(next) > 0 || bytes.Contains(next, []byte{0xff, markSOI})
		second.scans = nil
		j.fields = 2
	default: // one of the files whose markers don't mean anything
		return nil
	}
	return d.checkSize(first.width, 2*first.height)
}

func (m *jpegImage) sameShape(o *jpegImage) bool {
	return m.width == o.width && m.height == o.height && len(m.comps) == len(o.comps) && m.store == o.store && m.rgb() == o.rgb()
}

// parseImage reads the image that begins at the first SOI marker of data and
// returns what comes after it.
func (d *Decoder) parseImage(j *job, m *jpegImage, data []byte) (rest []byte, err error) {
	at := bytes.Index(data, []byte{0xff, markSOI})
	if at < 0 {
		return nil, invalid("no JPEG image")
	}
	data = data[at:]
	at = 2
	d.tables.interval = 0
	for {
		i := bytes.IndexByte(data[at:], 0xff)
		if i < 0 {
			at = len(data)
			break
		}
		for at += i; at < len(data) && data[at] == 0xff; at++ {
		}
		if at == len(data) {
			break
		}
		mark := data[at]
		at++
		if mark == markEOI {
			break
		}
		if mark == markSOI { // the image before it had no end
			at -= 2
			break
		}
		if mark == 0 || mark == markTEM || mark >= markRST0 && mark <= markRST7 {
			continue
		}
		if at+2 > len(data) {
			at = len(data)
			break
		}
		n := int(binary.BigEndian.Uint16(data[at:]))
		if n < 2 {
			return nil, invalid("segment of %d bytes", n)
		}
		if at+n > len(data) {
			at = len(data)
			break
		}
		body := data[at+2 : at+n]
		at += n
		if mark == markSOS {
			coded := scanLength(data[at:])
			if err := d.scan(j, m, body, data[at:at+coded], false); err != nil {
				return nil, err
			}
			at += coded
			continue
		}
		if err := d.segment(m, mark, body); err != nil {
			return nil, err
		}
	}
	m.data = data[:at]
	return data[at:], m.complete()
}

func (m *jpegImage) complete() error {
	if m.comps == nil {
		return invalid("no frame header")
	}
	if m.allScans == 0 {
		return invalid("no scan")
	}
	return nil
}

// scanLength returns where the coded data at the start of b ends: at a marker
// that isn't one of restart.
func scanLength(b []byte) int {
	for at := 0; ; {
		i := bytes.IndexByte(b[at:], 0xff)
		if i < 0 || at+i+1 >= len(b) {
			return len(b)
		}
		at += i
		if c := b[at+1]; c == 0 || c >= markRST0 && c <= markRST7 {
			at += 2
		} else if c == 0xff {
			at++
		} else {
			return at
		}
	}
}

func (d *Decoder) segment(m *jpegImage, mark uint8, b []byte) error {
	switch {
	case mark == markDQT:
		return d.quantTables(b)
	case mark == markDHT:
		return d.huffTables(b)
	case mark == markDRI:
		if len(b) < 2 {
			return invalid("short restart interval")
		}
		d.tables.interval = int(binary.BigEndian.Uint16(b))
	case mark == markSOF0 || mark == markSOF0+1 || mark == markSOF0+2:
		m.progressive = mark == markSOF0+2
		return m.frameHeader(b)
	case mark > markSOF0 && mark < markRST0 && mark != markJPG:
		return unsupported("JPEG of kind %#x", mark)
	case mark == markAPP0 && bytes.HasPrefix(b, []byte("JFIF\x00")):
		m.jfif = true
		if len(b) >= 12 {
			m.aspectX, m.aspectY = int(binary.BigEndian.Uint16(b[8:])), int(binary.BigEndian.Uint16(b[10:]))
		}
	case mark == markAPP0 && bytes.HasPrefix(b, []byte("AVI1")):
		m.avi = true
		if len(b) > 4 && b[4] <= 2 {
			m.polarity = b[4]
		}
	case mark == markAPP1 && len(b) >= 8 && string(b[4:8]) == "mjpg":
		m.quickTime = true
	case mark == markAdob && len(b) >= 12 && bytes.HasPrefix(b, []byte("Adobe")):
		m.adobe, m.transform = true, b[11]
	case mark == markCOM && bytes.HasPrefix(b, []byte("CS=ITU601")):
		m.limited = true
	}
	return nil
}

func (d *Decoder) quantTables(b []byte) error {
	for len(b) > 0 {
		wide, i := b[0]>>4, b[0]&15
		b = b[1:]
		n := 64
		if wide == 1 {
			n = 128
		}
		if wide > 1 || i > 3 || len(b) < n {
			return invalid("bad quantization table")
		}
		for k := range 64 {
			if wide == 1 {
				d.tables.quant[i][k] = binary.BigEndian.Uint16(b[2*k:])
			} else {
				d.tables.quant[i][k] = uint16(b[k])
			}
		}
		d.tables.hasQuant[i] = true
		b = b[n:]
	}
	return nil
}

func (d *Decoder) huffTables(b []byte) error {
	for len(b) > 0 {
		class, i := b[0]>>4, b[0]&15
		if class > 1 || i > 3 || len(b) < 17 {
			return invalid("bad Huffman table")
		}
		s := spec{dc: class == 0}
		n := 0
		for k := range s.counts {
			s.counts[k] = b[1+k]
			n += int(b[1+k])
		}
		if n > 256 || len(b) < 17+n {
			return invalid("bad Huffman table")
		}
		copy(s.symbols[:], b[17:17+n])
		d.tables.huff[class][i], d.tables.hasHuff[class][i] = s, true
		b = b[17+n:]
	}
	return nil
}

func (m *jpegImage) frameHeader(b []byte) error {
	if m.comps != nil {
		return invalid("two frame headers")
	}
	if len(b) < 6 {
		return invalid("short frame header")
	}
	if b[0] != 8 {
		return unsupported("%d bits for a sample", b[0])
	}
	m.height, m.width = int(binary.BigEndian.Uint16(b[1:])), int(binary.BigEndian.Uint16(b[3:]))
	n := int(b[5])
	if m.width == 0 || n == 0 || len(b) < 6+3*n {
		return invalid("bad frame header")
	}
	if m.height == 0 {
		return unsupported("height after the image")
	}
	if n != 1 && n != 3 {
		return unsupported("%d components", n)
	}
	m.comps = m.store[:n]
	for i := range m.comps {
		c := b[6+3*i:]
		m.comps[i] = component{id: c[0], h: c[1] >> 4, v: c[1] & 15, quant: c[2]}
		if c := m.comps[i]; c.h < 1 || c.h > 4 || c.v < 1 || c.v > 4 || c.quant > 3 {
			return invalid("bad component")
		}
	}
	if n == 1 {
		m.comps[0].h, m.comps[0].v = 1, 1 // nothing to compare it with
	} else {
		y, u, v := m.comps[0], m.comps[1], m.comps[2]
		if u.h != v.h || u.v != v.v || y.h%u.h != 0 || y.v%u.v != 0 || y.h/u.h == 3 || y.v/u.v > 2 {
			return unsupported("sampling %dx%d, %dx%d, %dx%d", y.h, y.v, u.h, u.v, v.h, v.v)
		}
		if u.id == y.id || v.id == y.id || v.id == u.id {
			return invalid("two components of one name")
		}
	}
	y := m.comps[0]
	m.across, m.down = divUp(m.width, 8*int(y.h)), divUp(m.height, 8*int(y.v))
	return nil
}

func divUp(a, b int) int { return (a + b - 1) / b }

// rgb reports whether the components are red, green and blue.
func (m *jpegImage) rgb() bool {
	if len(m.comps) != 3 || m.jfif || m.comps[1].h != m.comps[0].h || m.comps[1].v != m.comps[0].v {
		return false
	}
	if m.adobe {
		return m.transform == 0
	}
	return m.comps[0].id == 'R' && m.comps[1].id == 'G' && m.comps[2].id == 'B'
}

// scan reads the header of a scan, whose coded data is data.
func (d *Decoder) scan(j *job, m *jpegImage, b, data []byte, plain bool) error {
	if m.comps == nil {
		return invalid("scan before the frame header")
	}
	if m.allScans++; m.allScans > maxScans {
		return invalid("more than %d scans", maxScans)
	}
	if m.progressive {
		return nil // image/jpeg reads them
	}
	if len(b) < 1 || int(b[0]) < 1 || int(b[0]) > len(m.comps) || len(b) < 4+2*int(b[0]) {
		return invalid("bad scan header")
	}
	// No component is in two scans, so there are never more scans than those.
	if len(m.scans) == len(m.comps) {
		return invalid("component of a scan")
	}
	m.scans = m.scans[:len(m.scans)+1]
	s := &m.scans[len(m.scans)-1]
	*s = scan{interval: d.tables.interval, data: data, plain: plain}
	s.comps = s.store[:b[0]]
	for i := range s.comps {
		id, dc, ac := b[1+2*i], b[2+2*i]>>4, b[2+2*i]&15
		index := 0
		for index < len(m.comps) && m.comps[index].id != id {
			index++
		}
		if index == len(m.comps) || m.comps[index].scanned {
			m.scans = m.scans[:len(m.scans)-1]
			return invalid("component of a scan")
		}
		c := &m.comps[index]
		if dc > 3 || ac > 3 || !d.tables.hasHuff[0][dc] || !d.tables.hasHuff[1][ac] || !d.tables.hasQuant[c.quant] {
			return invalid("a table is missing")
		}
		c.scanned = true
		to := &s.comps[i]
		to.index = index
		for k, q := range d.tables.quant[c.quant] {
			to.quant[k] = int32(q)
		}
		to.dc, to.ac = j.spec(&d.tables.huff[0][dc]), j.spec(&d.tables.huff[1][ac])
	}
	return nil
}

// spec returns the number of a table in j.specs, where it puts it.
func (j *job) spec(s *spec) int {
	for i := range j.specs {
		if j.specs[i] == *s {
			return i
		}
	}
	j.specs = append(j.specs, *s)
	return len(j.specs) - 1
}

// isFormatB reports whether b begins with the header of QuickTime's format B.
func isFormatB(b []byte) bool {
	return len(b) >= 40 && string(b[4:8]) == "mjpg" && (b[0] != 0xff || b[1] != markSOI)
}

// parseB reads an image of QuickTime's format B: a list of where its parts are,
// which are those of a JPEG image without their markers.
func (d *Decoder) parseB(j *job, m *jpegImage, data []byte) (rest []byte, err error) {
	m.quickTime = true
	at := func(i int) int { return int(min(binary.BigEndian.Uint32(data[i:]), 1<<31-1)) }
	size, next := at(8), at(16)
	part := func(i int) []byte {
		from := at(i)
		if from == 0 || from > len(data)-2 {
			return nil
		}
		n := int(binary.BigEndian.Uint16(data[from:]))
		if n < 2 || from+n > len(data) {
			return nil
		}
		return data[from+2 : from+n]
	}
	d.tables.interval = 0
	for _, p := range []struct {
		at   int
		mark uint8
	}{{20, markDQT}, {24, markDHT}, {28, markSOF0}} {
		if b := part(p.at); b != nil {
			if err := d.segment(m, p.mark, b); err != nil {
				return nil, err
			}
		}
	}
	from, to := at(36), len(data)
	if size > from && size < to {
		to = size
	}
	if next > from && next < to {
		to = next
	}
	if head := part(32); head != nil && from > 0 && from < to {
		if err := d.scan(j, m, head, data[from:to], true); err != nil {
			return nil, err
		}
	}
	if next > 0 && next < len(data) {
		rest = data[next:]
	}
	m.data = data[:to]
	return rest, m.complete()
}
