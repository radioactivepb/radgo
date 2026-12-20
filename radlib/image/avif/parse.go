package avif

import (
	"encoding/binary"
	"errors"
)

// This file parses the ISOBMFF/HEIF boxes of an AVIF file into an item
// model (meta) and a list of tracks (moov). It follows libavif's reader
// (src/read.c) in what it accepts and rejects, except for the checks
// libavif makes only in its "strict" mode, which browsers turn off.

var (
	errBox   = errors.New("avif: invalid box structure")
	errTrunc = errors.New("avif: truncated file")
)

// reader reads big-endian fields; a short read sets bad.
type reader struct {
	b   []byte
	bad bool
}

func (r *reader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		r.bad = true
		r.b = nil
		return nil
	}
	v := r.b[:n:n]
	r.b = r.b[n:]
	return v
}

func (r *reader) u8() uint8 {
	b := r.take(1)
	if b == nil {
		return 0
	}
	return b[0]
}

func (r *reader) u16() uint16 {
	b := r.take(2)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint16(b)
}

func (r *reader) u32() uint32 {
	b := r.take(4)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint32(b)
}

func (r *reader) u64() uint64 {
	b := r.take(8)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint64(b)
}

// uN reads an n-byte unsigned integer, n in {0, 4, 8}.
func (r *reader) uN(n int) uint64 {
	switch n {
	case 0:
		return 0
	case 4:
		return uint64(r.u32())
	}
	return r.u64()
}

// str reads a NUL-terminated string.
func (r *reader) str() string {
	for i, c := range r.b {
		if c == 0 {
			s := string(r.b[:i])
			r.b = r.b[i+1:]
			return s
		}
	}
	r.bad = true
	r.b = nil
	return ""
}

func (r *reader) fullBox() (version uint8, flags uint32) {
	v := r.u32()
	return uint8(v >> 24), v & 0xFFFFFF
}

type box struct {
	typ  string
	data []byte
	pos  int // file offset of data
}

// nextBox splits the first box off b. pos is b's file offset. A size of
// zero (box extends to the end) is accepted only when top is set.
func nextBox(b []byte, pos int, top bool) (bx box, n int, err error) {
	if len(b) < 8 {
		return box{}, 0, errBox
	}
	size := uint64(binary.BigEndian.Uint32(b))
	typ := string(b[4:8])
	hdr := 8
	switch size {
	case 1:
		if len(b) < 16 {
			return box{}, 0, errBox
		}
		size = binary.BigEndian.Uint64(b[8:])
		hdr = 16
	case 0:
		if !top {
			return box{}, 0, errBox
		}
		size = uint64(len(b))
	}
	if typ == "uuid" {
		hdr += 16
	}
	if size < uint64(hdr) {
		return box{}, 0, errBox
	}
	if size > uint64(len(b)) {
		return box{typ: typ}, 0, errTrunc
	}
	return box{typ, b[hdr:size], pos + hdr}, int(size), nil
}

// children splits a box's payload into boxes.
func children(b []byte, pos int) ([]box, error) {
	var bs []box
	for len(b) > 0 {
		bx, n, err := nextBox(b, pos, false)
		if err != nil {
			return nil, errBox
		}
		bs = append(bs, bx)
		b = b[n:]
		pos += n
	}
	return bs, nil
}

// av1Config is the av1C property.
type av1Config struct {
	profile, level, tier          uint8
	highBitdepth, twelveBit, mono uint8
	subX, subY, samplePos         uint8
}

func (c *av1Config) depth() int {
	switch {
	case c.twelveBit != 0:
		return 12
	case c.highBitdepth != 0:
		return 10
	}
	return 8
}

// property is one entry of ipco or of a sample entry.
type property struct {
	typ    string
	opaque bool

	w, h    uint32 // ispe
	auxType string // auxC/auxi

	// colr
	icc          []byte
	nclx         bool
	cp, tc, mc   uint16
	fullRange    bool
	av1C         av1Config
	angle, axis  uint8     // irot, imir
	clap         [8]uint32 // widthN, widthD, heightN, heightD, horizOffN, horizOffD, vertOffN, vertOffD
	pixi         []uint8
	opIndex      uint8  // a1op
	layerID      uint16 // lsel
	a1lx         [3]uint32
	hspace, vspc uint32 // pasp
}

func parseProperty(bx box, track bool) (*property, error) {
	p := &property{typ: bx.typ}
	r := &reader{b: bx.data}
	switch {
	case bx.typ == "ispe":
		if v, _ := r.fullBox(); v != 0 {
			return nil, errBox
		}
		p.w, p.h = r.u32(), r.u32()
	case bx.typ == "auxC" && !track, bx.typ == "auxi" && track:
		if v, _ := r.fullBox(); v != 0 {
			return nil, errBox
		}
		p.auxType = r.str()
	case bx.typ == "colr":
		switch string(r.take(4)) {
		case "rICC", "prof":
			if len(r.b) == 0 {
				return nil, errBox
			}
			p.icc = r.b
		case "nclx":
			p.cp, p.tc, p.mc = r.u16(), r.u16(), r.u16()
			f := r.u8()
			if f&0x7F != 0 {
				return nil, errBox
			}
			p.fullRange = f&0x80 != 0
			p.nclx = true
		}
	case bx.typ == "av1C":
		b := r.take(4)
		if b == nil || b[0] != 0x81 {
			return nil, errBox
		}
		c := &p.av1C
		c.profile, c.level = b[1]>>5, b[1]&31
		c.tier, c.highBitdepth, c.twelveBit = b[2]>>7, b[2]>>6&1, b[2]>>5&1
		c.mono, c.subX, c.subY, c.samplePos = b[2]>>4&1, b[2]>>3&1, b[2]>>2&1, b[2]&3
	case bx.typ == "pasp":
		p.hspace, p.vspc = r.u32(), r.u32()
	case bx.typ == "clap":
		for i := range p.clap {
			p.clap[i] = r.u32()
		}
	case bx.typ == "irot":
		v := r.u8()
		if v>>2 != 0 {
			return nil, errBox
		}
		p.angle = v & 3
	case bx.typ == "imir":
		v := r.u8()
		if v>>1 != 0 {
			return nil, errBox
		}
		p.axis = v & 1
	case bx.typ == "pixi":
		if v, _ := r.fullBox(); v != 0 {
			return nil, errBox
		}
		n := int(r.u8())
		if r.bad || n < 1 || n > 4 {
			return nil, errUnsupported("pixi channel count")
		}
		p.pixi = r.take(n)
		for _, d := range p.pixi {
			if d == 0 {
				return nil, errBox
			}
			if d > 16 || d != p.pixi[0] {
				return nil, errUnsupported("pixi depths")
			}
		}
	case bx.typ == "a1op":
		p.opIndex = r.u8()
		if p.opIndex > 31 {
			return nil, errBox
		}
	case bx.typ == "lsel":
		p.layerID = r.u16()
		if p.layerID != 0xFFFF && p.layerID >= 4 {
			return nil, errBox
		}
	case bx.typ == "a1lx":
		large := r.u8()
		if large&0xFE != 0 {
			return nil, errBox
		}
		for i := range p.a1lx {
			if large != 0 {
				p.a1lx[i] = r.u32()
			} else {
				p.a1lx[i] = uint32(r.u16())
			}
		}
	case bx.typ == "clli":
		r.take(4)
	default:
		p.opaque = true
	}
	if r.bad {
		return nil, errBox
	}
	return p, nil
}

func findProp(ps []*property, typ string) *property {
	for _, p := range ps {
		if p.typ == typ {
			return p
		}
	}
	return nil
}

type extent struct{ off, n uint64 }

type itemRef struct {
	typ string
	to  uint32
}

type item struct {
	id          uint32
	typ         string
	contentType string
	extents     []extent
	idat        bool
	size        uint64
	props       []*property
	ipmaSeen    bool
	refs        []itemRef // thmb, auxl, cdsc, prem
	dimg        []uint32
	hasDimgFrom bool

	unsupportedEssential bool
	width, height        uint32
}

func (it *item) refers(typ string, to uint32) bool {
	for _, r := range it.refs {
		if r.typ == typ && r.to == to {
			return true
		}
	}
	return false
}

func (it *item) hasRef(typ string) bool {
	for _, r := range it.refs {
		if r.typ == typ {
			return true
		}
	}
	return false
}

// skipped mirrors avifDecoderItemShouldBeSkipped.
func (it *item) skipped() bool {
	return it.size == 0 || it.unsupportedEssential || (it.typ != "av01" && it.typ != "grid") || it.hasRef("thmb")
}

type meta struct {
	primary uint32
	items   []*item
	byID    map[uint32]*item
	props   []*property
	idat    []byte
	// joined counts the bytes itemData has copied to join items of more
	// than one extent; it may not pass the file's size (#412).
	joined uint64
}

// maxItems bounds the number of items a file may declare.
const maxItems = 1 << 16

func (m *meta) item(id uint32) (*item, error) {
	if id == 0 {
		return nil, errBox
	}
	if it := m.byID[id]; it != nil {
		return it, nil
	}
	if len(m.items) >= maxItems {
		return nil, errUnsupported("too many items")
	}
	it := &item{id: id}
	m.items = append(m.items, it)
	m.byID[id] = it
	return it, nil
}

func parseHandler(b []byte) (string, error) {
	r := &reader{b: b}
	if v, _ := r.fullBox(); v != 0 {
		return "", errBox
	}
	if r.u32() != 0 {
		return "", errBox
	}
	h := string(r.take(4))
	r.take(12)
	r.str()
	if r.bad {
		return "", errBox
	}
	return h, nil
}

func parseMeta(bx box) (*meta, error) {
	m := &meta{byID: map[uint32]*item{}}
	r := &reader{b: bx.data}
	if v, _ := r.fullBox(); v != 0 || r.bad {
		return nil, errBox
	}
	bs, err := children(r.b, bx.pos+4)
	if err != nil {
		return nil, err
	}
	if len(bs) == 0 || bs[0].typ != "hdlr" {
		return nil, errBox
	}
	if h, err := parseHandler(bs[0].data); err != nil || h != "pict" {
		return nil, errBox
	}
	seen := map[string]bool{}
	for _, b := range bs[1:] {
		switch b.typ {
		case "hdlr":
			return nil, errBox
		case "iloc", "pitm", "idat", "iprp", "iinf", "iref", "grpl":
			if seen[b.typ] {
				return nil, errBox
			}
			seen[b.typ] = true
		}
		var err error
		switch b.typ {
		case "iloc":
			err = m.parseIloc(b.data)
		case "pitm":
			r := &reader{b: b.data}
			v, _ := r.fullBox()
			if v == 0 {
				m.primary = uint32(r.u16())
			} else {
				m.primary = r.u32()
			}
			if r.bad {
				err = errBox
			}
		case "idat":
			if len(b.data) == 0 {
				err = errBox
			}
			m.idat = b.data
		case "iprp":
			err = m.parseIprp(b)
		case "iinf":
			err = m.parseIinf(b.data)
		case "iref":
			err = m.parseIref(b.data)
		}
		if err != nil {
			return nil, err
		}
	}
	return m, nil
}

func (m *meta) parseIloc(b []byte) error {
	r := &reader{b: b}
	v, _ := r.fullBox()
	if v > 2 {
		return errBox
	}
	x := r.u8()
	offSize, lenSize := int(x>>4), int(x&15)
	x = r.u8()
	baseSize, idxSize := int(x>>4), 0
	if v >= 1 {
		idxSize = int(x & 15)
	}
	for _, s := range [...]int{offSize, lenSize, baseSize, idxSize} {
		if s != 0 && s != 4 && s != 8 {
			return errBox
		}
	}
	var count uint32
	if v < 2 {
		count = uint32(r.u16())
	} else {
		count = r.u32()
	}
	for i := uint32(0); i < count && !r.bad; i++ {
		var id uint32
		if v < 2 {
			id = uint32(r.u16())
		} else {
			id = r.u32()
		}
		if r.bad {
			break
		}
		it, err := m.item(id)
		if err != nil {
			return err
		}
		if len(it.extents) > 0 {
			return errBox
		}
		if v >= 1 {
			x := r.u16()
			if x>>4 != 0 {
				return errBox
			}
			switch x & 15 {
			case 0:
			case 1:
				it.idat = true
			default:
				return errUnsupported("iloc construction method")
			}
		}
		r.u16() // data_reference_index
		base := r.uN(baseSize)
		n := int(r.u16())
		// Each extent reads idxSize+offSize+lenSize bytes. When that is
		// zero an extent consumes no input, so more than one is
		// malformed; otherwise the count must fit in what is left.
		// Without this, 2 bytes of count could append 65535 extents.
		per := idxSize + offSize + lenSize // idxSize is 0 before v1
		if per == 0 && n > 1 || n*per > len(r.b) {
			return errBox
		}
		for e := 0; e < n && !r.bad; e++ {
			if v >= 1 && idxSize > 0 {
				r.uN(idxSize)
			}
			off, l := r.uN(offSize), r.uN(lenSize)
			if off > ^uint64(0)-base || l > ^uint64(0)-it.size {
				return errBox
			}
			it.extents = append(it.extents, extent{base + off, l})
			it.size += l
		}
	}
	if r.bad {
		return errBox
	}
	return nil
}

func (m *meta) parseIprp(bx box) error {
	bs, err := children(bx.data, bx.pos)
	if err != nil {
		return err
	}
	if len(bs) == 0 || bs[0].typ != "ipco" {
		return errBox
	}
	pc, err := children(bs[0].data, bs[0].pos)
	if err != nil {
		return err
	}
	for _, b := range pc {
		p, err := parseProperty(b, false)
		if err != nil {
			return err
		}
		m.props = append(m.props, p)
	}
	var seen []uint32
	for _, b := range bs[1:] {
		if b.typ != "ipma" {
			return errBox
		}
		vf, err := m.parseIpma(b.data)
		if err != nil {
			return err
		}
		for _, s := range seen {
			if s == vf {
				return errBox
			}
		}
		if len(seen) == 4 {
			return errBox
		}
		seen = append(seen, vf)
	}
	return nil
}

func (m *meta) parseIpma(b []byte) (uint32, error) {
	r := &reader{b: b}
	v, flags := r.fullBox()
	n := r.u32()
	var prev uint32
	for e := uint32(0); e < n && !r.bad; e++ {
		var id uint32
		if v < 1 {
			id = uint32(r.u16())
		} else {
			id = r.u32()
		}
		if r.bad {
			break
		}
		if id <= prev {
			return 0, errBox
		}
		prev = id
		it, err := m.item(id)
		if err != nil {
			return 0, err
		}
		if it.ipmaSeen {
			return 0, errBox
		}
		it.ipmaSeen = true
		k := int(r.u8())
		for a := 0; a < k && !r.bad; a++ {
			var essential bool
			var idx int
			if flags&1 != 0 {
				x := r.u16()
				essential, idx = x&0x8000 != 0, int(x&0x7FFF)
			} else {
				x := r.u8()
				essential, idx = x&0x80 != 0, int(x&0x7F)
			}
			if idx == 0 {
				if essential {
					return 0, errBox
				}
				continue
			}
			idx--
			if idx >= len(m.props) {
				return 0, errBox
			}
			p := m.props[idx]
			if !p.opaque {
				switch {
				case essential && p.typ == "a1lx":
					return 0, errBox
				case !essential && (p.typ == "a1op" || p.typ == "lsel" || p.typ == "clap" || p.typ == "irot" || p.typ == "imir"):
					return 0, errBox
				}
			} else if essential {
				it.unsupportedEssential = true
			}
			it.props = append(it.props, p)
		}
	}
	if r.bad {
		return 0, errBox
	}
	return uint32(v)<<24 | flags, nil
}

func (m *meta) parseIinf(b []byte) error {
	r := &reader{b: b}
	v, _ := r.fullBox()
	var n uint32
	switch v {
	case 0:
		n = uint32(r.u16())
	case 1:
		n = r.u32()
	default:
		return errBox
	}
	if r.bad {
		return errBox
	}
	rest := r.b
	for i := uint32(0); i < n; i++ {
		bx, k, err := nextBox(rest, 0, false)
		if err != nil || bx.typ != "infe" {
			return errBox
		}
		rest = rest[k:]
		r := &reader{b: bx.data}
		v, _ := r.fullBox()
		var id uint32
		switch v {
		case 2:
			id = uint32(r.u16())
		case 3:
			id = r.u32()
		default:
			return errBox
		}
		r.u16() // item_protection_index
		typ := string(r.take(4))
		r.str() // item_name
		var ct string
		if typ == "mime" {
			ct = r.str()
		}
		if r.bad {
			return errBox
		}
		it, err := m.item(id)
		if err != nil {
			return err
		}
		it.typ, it.contentType = typ, ct
	}
	return nil
}

func (m *meta) parseIref(b []byte) error {
	r := &reader{b: b}
	v, _ := r.fullBox()
	if r.bad {
		return errBox
	}
	if v > 1 {
		return nil
	}
	rest := r.b
	for len(rest) > 0 {
		bx, k, err := nextBox(rest, 0, false)
		if err != nil {
			return errBox
		}
		rest = rest[k:]
		r := &reader{b: bx.data}
		id := func() uint32 {
			if v == 0 {
				return uint32(r.u16())
			}
			return r.u32()
		}
		from := id()
		if r.bad {
			return errBox
		}
		it, err := m.item(from)
		if err != nil {
			return err
		}
		if bx.typ == "dimg" {
			if it.hasDimgFrom {
				return errBox
			}
			it.hasDimgFrom = true
		}
		n := int(r.u16())
		var seen map[uint32]struct{} // this box's dimg targets (#411)
		if bx.typ == "dimg" {
			seen = make(map[uint32]struct{}, min(n, 1024))
		}
		for j := 0; j < n; j++ {
			to := id()
			if r.bad {
				return errBox
			}
			if to == 0 {
				return errBox
			}
			switch bx.typ {
			case "thmb", "auxl", "cdsc", "prem":
				it.refs = append(it.refs, itemRef{bx.typ, to})
			case "dimg":
				if _, err := m.item(to); err != nil {
					return err
				}
				if _, dup := seen[to]; dup {
					return errGrid
				}
				seen[to] = struct{}{}
				it.dimg = append(it.dimg, to)
			}
		}
	}
	return nil
}

// track is one trak of a moov box.
type track struct {
	id            uint32
	handler       string
	refs          []itemRef // auxl, prem (to track IDs)
	timescale     uint32
	trackDuration uint64 // tkhd, in movie timescale; ^0 = indefinite
	edts          bool
	repeating     bool
	segment       uint64
	width, height uint32

	stbl     bool
	chunks   []uint64
	stsc     [][2]uint32 // first chunk, samples per chunk
	allSize  uint32
	sizes    []uint32
	stts     [][2]uint32 // count, delta
	descs    []sampleDesc
	meta     *meta
	repCount int // libavif repetitionCount: -1 infinite, -2 unknown
}

type sampleDesc struct {
	format string
	props  []*property
}

const (
	repInfinite = -1
	repUnknown  = -2
)

func parseMoov(bx box) ([]*track, error) {
	bs, err := children(bx.data, bx.pos)
	if err != nil {
		return nil, err
	}
	var ts []*track
	for _, b := range bs {
		if b.typ != "trak" {
			continue
		}
		t, err := parseTrak(b)
		if err != nil {
			return nil, err
		}
		if t.handler == "pict" || t.handler == "vide" || t.handler == "auxv" {
			if t.width == 0 || t.height == 0 {
				return nil, errBox
			}
		}
		ts = append(ts, t)
	}
	if len(ts) == 0 {
		return nil, errBox
	}
	return ts, nil
}

func parseTrak(bx box) (*track, error) {
	t := &track{}
	bs, err := children(bx.data, bx.pos)
	if err != nil {
		return nil, err
	}
	tkhd := false
	for _, b := range bs {
		switch b.typ {
		case "tkhd":
			if tkhd {
				return nil, errBox
			}
			tkhd = true
			r := &reader{b: b.data}
			v, _ := r.fullBox()
			switch v {
			case 1:
				r.take(16)
				t.id = r.u32()
				r.u32()
				t.trackDuration = r.u64()
			case 0:
				r.take(8)
				t.id = r.u32()
				r.u32()
				d := r.u32()
				t.trackDuration = uint64(d)
				if d == ^uint32(0) {
					t.trackDuration = ^uint64(0)
				}
			default:
				return nil, errBox
			}
			r.take(52)
			t.width, t.height = r.u32()>>16, r.u32()>>16
			if r.bad {
				return nil, errBox
			}
		case "meta":
			m, err := parseMeta(b)
			if err != nil {
				return nil, err
			}
			t.meta = m
		case "mdia":
			if err := t.parseMdia(b); err != nil {
				return nil, err
			}
		case "tref":
			rest := b.data
			for len(rest) > 0 {
				rb, k, err := nextBox(rest, 0, false)
				if err != nil {
					return nil, errBox
				}
				rest = rest[k:]
				if rb.typ != "auxl" && rb.typ != "prem" {
					continue
				}
				if len(rb.data) < 4 {
					return nil, errBox
				}
				for i := 0; i+4 <= len(rb.data); i += 4 {
					if id := binary.BigEndian.Uint32(rb.data[i:]); id != 0 {
						t.refs = append(t.refs, itemRef{rb.typ, id})
					}
				}
			}
		case "edts":
			if t.edts {
				return nil, errBox
			}
			t.edts = true
			if err := t.parseEdts(b); err != nil {
				return nil, err
			}
		}
	}
	if !tkhd {
		return nil, errBox
	}
	switch {
	case !t.edts:
		t.repCount = repUnknown
	case t.repeating:
		if t.trackDuration == ^uint64(0) {
			t.repCount = repInfinite
		} else {
			if t.trackDuration == 0 {
				return nil, errBox
			}
			n := t.trackDuration / t.segment
			if t.trackDuration%t.segment != 0 {
				n++
			}
			n--
			if n > 1<<31-1 {
				t.repCount = repInfinite
			} else {
				t.repCount = int(n)
			}
		}
	}
	return t, nil
}

func (t *track) parseEdts(bx box) error {
	bs, err := children(bx.data, bx.pos)
	if err != nil {
		return err
	}
	elst := false
	for _, b := range bs {
		if b.typ != "elst" {
			continue
		}
		if elst {
			return errBox
		}
		elst = true
		r := &reader{b: b.data}
		v, flags := r.fullBox()
		if r.bad {
			return errBox
		}
		if flags&1 == 0 {
			continue
		}
		t.repeating = true
		if r.u32() != 1 {
			return errBox
		}
		switch v {
		case 1:
			t.segment = r.u64()
		case 0:
			t.segment = uint64(r.u32())
		default:
			return errBox
		}
		if r.bad || t.segment == 0 {
			return errBox
		}
	}
	if !elst {
		return errBox
	}
	return nil
}

func (t *track) parseMdia(bx box) error {
	bs, err := children(bx.data, bx.pos)
	if err != nil {
		return err
	}
	for _, b := range bs {
		switch b.typ {
		case "mdhd":
			r := &reader{b: b.data}
			v, _ := r.fullBox()
			switch v {
			case 1:
				r.take(16)
				t.timescale = r.u32()
				r.u64()
			case 0:
				r.take(8)
				t.timescale = r.u32()
				r.u32()
			default:
				return errBox
			}
			if r.bad {
				return errBox
			}
		case "hdlr":
			h, err := parseHandler(b.data)
			if err != nil {
				return err
			}
			t.handler = h
		case "minf":
			ms, err := children(b.data, b.pos)
			if err != nil {
				return err
			}
			for _, m := range ms {
				if m.typ == "stbl" {
					if err := t.parseStbl(m); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// maxTableEntries bounds sample table sizes (libavif's image count limit
// is 12*3600*60 frames).
const maxTableEntries = 12 * 3600 * 60

func (t *track) parseStbl(bx box) error {
	if t.stbl {
		return errBox
	}
	t.stbl = true
	bs, err := children(bx.data, bx.pos)
	if err != nil {
		return err
	}
	for _, b := range bs {
		r := &reader{b: b.data}
		switch b.typ {
		case "stco", "co64":
			if v, _ := r.fullBox(); v != 0 {
				return errBox
			}
			n := r.u32()
			if n > maxTableEntries {
				return errUnsupported("sample table size")
			}
			for i := uint32(0); i < n && !r.bad; i++ {
				if b.typ == "co64" {
					t.chunks = append(t.chunks, r.u64())
				} else {
					t.chunks = append(t.chunks, uint64(r.u32()))
				}
			}
		case "stsc":
			if v, _ := r.fullBox(); v != 0 {
				return errBox
			}
			n := r.u32()
			if n > maxTableEntries {
				return errUnsupported("sample table size")
			}
			for i := uint32(0); i < n && !r.bad; i++ {
				first, per := r.u32(), r.u32()
				r.u32() // sample_description_index
				if (len(t.stsc) == 0 && first != 1) || (len(t.stsc) > 0 && first <= t.stsc[len(t.stsc)-1][0]) {
					return errBox
				}
				t.stsc = append(t.stsc, [2]uint32{first, per})
			}
		case "stsz":
			if v, _ := r.fullBox(); v != 0 {
				return errBox
			}
			all, n := r.u32(), r.u32()
			if all > 0 {
				t.allSize = all
			} else {
				if n > maxTableEntries {
					return errUnsupported("sample table size")
				}
				for i := uint32(0); i < n && !r.bad; i++ {
					t.sizes = append(t.sizes, r.u32())
				}
			}
		case "stts":
			if v, _ := r.fullBox(); v != 0 {
				return errBox
			}
			n := r.u32()
			if n > maxTableEntries {
				return errUnsupported("sample table size")
			}
			for i := uint32(0); i < n && !r.bad; i++ {
				t.stts = append(t.stts, [2]uint32{r.u32(), r.u32()})
			}
		case "stsd":
			v, _ := r.fullBox()
			if v > 1 {
				return errBox
			}
			n := r.u32()
			rest, pos := r.b, b.pos+8
			for i := uint32(0); i < n && !r.bad; i++ {
				eb, k, err := nextBox(rest, pos, false)
				if err != nil {
					return errBox
				}
				rest, pos = rest[k:], pos+k
				d := sampleDesc{format: eb.typ}
				if eb.typ == "av01" {
					const visualSampleEntry = 78
					if len(eb.data) < visualSampleEntry {
						return errBox
					}
					ps, err := children(eb.data[visualSampleEntry:], eb.pos+visualSampleEntry)
					if err != nil {
						return err
					}
					for _, pb := range ps {
						p, err := parseProperty(pb, true)
						if err != nil {
							return err
						}
						d.props = append(d.props, p)
					}
				}
				t.descs = append(t.descs, d)
			}
		}
		if r.bad {
			return errBox
		}
	}
	return nil
}

// av1Props returns the properties of the track's first av01 sample entry.
func (t *track) av1Props() ([]*property, bool) {
	for _, d := range t.descs {
		if d.format == "av01" {
			return d.props, true
		}
	}
	return nil, false
}

// chunkCounts returns the number of samples in each chunk, mirroring
// avifGetSampleCountOfChunk. The parser keeps stsc strictly ascending by
// first chunk, so one forward walk finds each chunk's entry (the last one
// whose first chunk is at most chunk+1) in O(len(chunks)+len(stsc)) total,
// where a per-chunk search would be quadratic (#268).
func (t *track) chunkCounts() []uint32 {
	out := make([]uint32, len(t.chunks))
	j := -1
	for c := range out {
		for j+1 < len(t.stsc) && uint64(t.stsc[j+1][0]) <= uint64(c)+1 {
			j++
		}
		if j >= 0 {
			out[c] = t.stsc[j][1]
		}
	}
	return out
}

type sample struct{ off, n uint64 }

// samples lists the track's samples (avifCodecDecodeInputFillFromSampleTable).
func (t *track) samples(fileLen int) ([]sample, error) {
	counts := t.chunkCounts()
	total := uint64(0)
	for _, n := range counts {
		if n == 0 {
			return nil, errBox
		}
		total += uint64(n)
		if total > maxTableEntries {
			return nil, errUnsupported("too many samples")
		}
	}
	var ss []sample
	si := 0
	for c, off := range t.chunks {
		n := counts[c]
		for i := uint32(0); i < n; i++ {
			size := t.allSize
			if size == 0 {
				if si >= len(t.sizes) {
					return nil, errBox
				}
				size = t.sizes[si]
			}
			if off+uint64(size) < off || off+uint64(size) > uint64(fileLen) {
				return nil, errTrunc
			}
			if size == 0 {
				return nil, errBox
			}
			ss = append(ss, sample{off, uint64(size)})
			off += uint64(size)
			si++
		}
	}
	return ss, nil
}

// deltas returns the durations of the first n samples in timescale units,
// mirroring avifSampleTableGetImageDelta for each index: past the end of
// stts the last entry's delta repeats, and with no stts every delta is 1.
// It walks stts once instead of once per sample (#268).
func (t *track) deltas(n int) []uint32 {
	out := make([]uint32, n)
	k, end := 0, 0
	if len(t.stts) > 0 {
		end = int(t.stts[0][0])
	}
	for i := range out {
		if len(t.stts) == 0 {
			out[i] = 1
			continue
		}
		for i >= end && k < len(t.stts)-1 {
			k++
			end += int(t.stts[k][0])
		}
		out[i] = t.stts[k][1]
	}
	return out
}
