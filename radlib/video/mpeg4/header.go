package mpeg4

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radgo/radlib/media"
)

// Start codes.
const (
	codeLayerMin     = 0x20
	codeLayerMax     = 0x2f
	codeSequenceEnd  = 0xb1
	codeUserData     = 0xb2
	codeGroup        = 0xb3
	codeVisualObject = 0xb5
	codePicture      = 0xb6
)

// Coding types of pictures.
const (
	pictureI = iota
	pictureP
	pictureB
	pictureS // predicted with global motion
)

// Kinds of sprites.
const (
	spriteStatic = 1 + iota
	spriteGlobal
)

// layer is what the header of a video object layer says of the pictures that
// follow. It doesn't change once it was read.
type layer struct {
	width, height int
	mbW, mbH      int
	pixelW        int // the shape of a pixel
	pixelH        int
	lowDelay      bool
	control       bool // it says more than it must
	ticks         int  // in a second
	tickBits      int
	interlaced    bool
	sprite        int
	points        int // of warping
	accuracy      int // of warping: samples are divided in 2 << accuracy
	brightness    bool
	matrix        bool         // quantized with matrices
	matrices      [2][64]uint8 // for intra and other blocks, by rows
	quarter       bool         // motion in quarters of a sample
	noMarkers     bool         // pictures are one packet each
	partitioned   bool
	complexity    [4]int // bits that say how complex a picture is, by its type
	color         media.ColorInfo
}

// sameFrames reports whether pictures of both can refer to each other.
func (l *layer) sameFrames(o *layer) bool {
	return l != nil && o != nil && l.width == o.width && l.height == o.height
}

// pictureHeader is what the header of a picture says.
type pictureHeader struct {
	typ         int
	seconds     int // since the picture or group that counting starts from
	tick        int
	coded       bool
	down        bool // round down where two samples are averaged
	dcLimit     int32
	topFirst    bool
	alternate   bool // one scan for all blocks
	quant       int32
	fcode       [2]int
	trajectory  [3][2]int32
	markerBits  int // of the codes that begin a packet
	headerBytes int
}

// parser reads the headers of the stream.
type parser struct {
	version int // of the syntax, from the visual object
	color   media.ColorInfo
	layer   *layer
	raw     []byte // of layer
	encoder encoder
	fromAVI bool

	base  int64 // the second that the next reference picture counts from
	older int64 // and B pictures
}

// unit returns the next unit of data, which begins after a start code, and
// what follows. ok is false if there is none.
func unit(data []byte) (code byte, body, rest []byte, ok bool) {
	at := bytes.Index(data, startCode)
	if at < 0 || at+4 > len(data) {
		return 0, nil, nil, false
	}
	code, body = data[at+3], data[at+4:]
	if n := bytes.Index(body, startCode); n >= 0 {
		return code, body[:n], body[n:], true
	}
	return code, body, nil, true
}

var startCode = []byte{0, 0, 1}

// decode decodes a packet. Its frames may still be in work then.
func (d *Decoder) decode(data []byte, tag int64) error {
	var failed error
	fail := func(err error) {
		if err != nil && failed == nil {
			failed = err
		}
	}
	p := &d.parser
	p.fromAVI = d.FromAVI
	// Pictures are read after the call, when the caller may use its memory
	// again.
	data = bytes.Clone(data)
	rest, any, pictures := data, false, 0
	for {
		c, body, next, ok := unit(rest)
		if !ok {
			break
		}
		rest, any = next, true
		switch {
		case c == codePicture:
			if pictures++; pictures > maxPicturesInPacket {
				return invalid("more than %d pictures in a packet", maxPicturesInPacket)
			}
			fail(d.picture(body, tag, pictures > 1))
		case codeLayerMin <= c && c <= codeLayerMax:
			d.frameTicks = 0
			if p.layer != nil && bytes.Equal(body, p.raw) {
				break // the same again
			}
			l, err := p.readLayer(body)
			if err != nil {
				p.layer, p.raw = nil, nil
				fail(err)
				break
			}
			if err := d.checkSize(l.width, l.height); err != nil {
				p.layer, p.raw = nil, nil
				fail(err)
				break
			}
			if !l.sameFrames(p.layer) {
				d.show()
				d.setRef(&d.before, nil)
				d.setRef(&d.last, nil)
			}
			p.layer, p.raw = l, body
			d.reordered = false
		case c == codeVisualObject:
			p.visualObject(body)
		case c == codeUserData:
			p.encoder.read(body)
		case c == codeGroup:
			var b bitReader
			b.init(body)
			hours, minutes := b.get(5), b.get(6)
			b.get(1)
			p.base = int64(hours)*3600 + int64(minutes)*60 + int64(b.get(6))
			if closed, broken := b.flag(), b.flag(); broken && !closed {
				d.broken = 2
			}
		case c == codeSequenceEnd:
			d.show()
		}
	}
	switch {
	case failed != nil || pictures > 0:
	case d.owed > 0 && len(data) < placeholder:
		// It stands for a picture that came before its turn.
		d.owed--
		d.addTag(tag)
	case !any:
		return invalid("no start code in the packet")
	}
	return failed
}

const (
	// maxPicturesInPacket bounds the pictures of a packet, each of which takes the
	// memory of a frame however small it is. DivX puts two into
	// one.
	maxPicturesInPacket = 4
	// placeholder is more than the bytes of a packet that has nothing but
	// stands for a picture in an earlier one.
	placeholder = 20
)

func (p *parser) visualObject(data []byte) {
	var b bitReader
	b.init(data)
	p.version = 1
	if b.flag() {
		p.version = int(b.get(4))
		b.get(3)
	}
	if kind := b.get(4); kind != 1 {
		return
	}
	p.color = media.ColorInfo{}
	if b.flag() {
		b.get(3)
		p.color.FullRange = b.flag()
		if b.flag() {
			p.color.Primaries, p.color.Transfer, p.color.Matrix = colorCode(b.get(8)), colorCode(b.get(8)), colorCode(b.get(8))
		}
	}
}

// colorCode returns a code of H.273 with 0 for unknown.
func colorCode(v uint32) int {
	if v == 2 {
		return 0
	}
	return int(v)
}

func unsupported(what string) error { return fmt.Errorf("%w: %s", ErrUnsupported, what) }

// pixelShapes are those of table 6-12.
var pixelShapes = [6][2]int{1: {1, 1}, 2: {12, 11}, 3: {10, 11}, 4: {16, 11}, 5: {40, 33}}

// readLayer reads the header of a video object layer (6.2.3).
func (p *parser) readLayer(data []byte) (*layer, error) {
	var b bitReader
	b.init(data)
	l := &layer{pixelW: 1, pixelH: 1, color: p.color}
	l.color.BitDepth = 8
	b.get(1)
	kind := b.get(8)
	version := p.version
	if b.flag() {
		version = int(b.get(4))
		b.get(3)
	}
	later := version > 1
	if shape := b.get(4); shape == 15 {
		l.pixelW, l.pixelH = int(b.get(8)), int(b.get(8))
	} else if shape >= 1 && int(shape) < len(pixelShapes) {
		l.pixelW, l.pixelH = pixelShapes[shape][0], pixelShapes[shape][1]
	}
	if l.pixelW == 0 || l.pixelH == 0 {
		l.pixelW, l.pixelH = 1, 1
	}
	if b.flag() {
		l.control = true
		if chroma := b.get(2); chroma != 1 {
			return nil, unsupported("a chroma format other than 4:2:0")
		}
		l.lowDelay = b.flag()
		if b.flag() { // the rate and the buffer
			b.get(32)
			b.get(32)
			b.get(15)
		}
	}
	if shape := b.get(2); shape != 0 {
		return nil, unsupported("objects that are no rectangle")
	}
	b.get(1)
	l.ticks = int(b.get(16))
	if l.ticks == 0 {
		return nil, invalid("a clock of 0 ticks a second")
	}
	l.tickBits = bitsFor(l.ticks)
	b.get(1)
	if b.flag() {
		b.get(l.tickBits)
	}
	b.get(1)
	l.width = int(b.get(13))
	b.get(1)
	l.height = int(b.get(13))
	b.get(1)
	if b.over() {
		return nil, invalid("a cut layer header")
	}
	if l.width == 0 || l.height == 0 {
		return nil, invalid("a picture of %dx%d", l.width, l.height)
	}
	l.mbW, l.mbH = (l.width+15)/16, (l.height+15)/16
	l.interlaced = b.flag()
	if !b.flag() {
		return nil, unsupported("overlapped motion compensation")
	}
	if later {
		l.sprite = int(b.get(2))
	} else {
		l.sprite = int(b.get(1))
	}
	switch l.sprite {
	case 0:
	case spriteGlobal:
		l.points = int(b.get(6))
		l.accuracy = int(b.get(2))
		l.brightness = b.flag()
		if l.points > 3 {
			return nil, invalid("global motion with %d points", l.points)
		}
		if l.brightness {
			return nil, unsupported("sprites that change their brightness")
		}
	default:
		return nil, unsupported("static sprites")
	}
	if b.flag() {
		return nil, unsupported("samples of other than 8 bits")
	}
	if l.matrix = b.flag(); l.matrix {
		l.matrices = [2][64]uint8{defaultIntra, defaultInter}
		for i := range l.matrices {
			if b.flag() {
				readMatrix(&b, &l.matrices[i])
			}
		}
	}
	if later {
		l.quarter = b.flag()
	}
	if !b.flag() {
		l.readComplexity(&b)
	}
	l.noMarkers = b.flag()
	if l.partitioned = b.flag(); l.partitioned {
		if b.flag() {
			return nil, unsupported("codes that can be read backwards")
		}
	}
	if later {
		if b.flag() {
			return nil, unsupported("the choice of other reference pictures")
		}
		if b.flag() {
			return nil, unsupported("pictures of reduced resolution")
		}
	}
	if b.flag() && !b.over() {
		return nil, unsupported("scalable video")
	}
	if b.over() {
		return nil, invalid("a cut layer header")
	}
	// DivX 4 doesn't say what it is.
	p.encoder.silent = p.fromAVI && kind == 0 && !l.control
	return l, nil
}

// readMatrix reads a matrix, which ends with a zero where its last number goes
// on to the end.
func readMatrix(b *bitReader, m *[64]uint8) {
	last := uint8(8)
	for i, pos := range zigzag {
		v := uint8(b.get(8))
		if v == 0 {
			for _, pos := range zigzag[i:] {
				m[pos] = last
			}
			return
		}
		m[pos], last = v, v
	}
}

// readComplexity reads which numbers on its complexity each picture has: they
// are of no use here, but have to be skipped (6.2.3, 6.2.5).
func (l *layer) readComplexity(b *bitReader) {
	method := b.get(2)
	// Each number is there from a type of picture on: in all, in all but I
	// pictures, or in B pictures only.
	add := func(bits, from int) {
		if !b.flag() {
			return
		}
		for typ := range l.complexity {
			if from == pictureI || from == pictureP && typ != pictureI || from == typ {
				l.complexity[typ] += bits
			}
		}
	}
	group := func(numbers ...[2]int) {
		if b.flag() {
			return
		}
		for _, n := range numbers {
			add(n[0], n[1])
		}
	}
	group([2]int{8, pictureI}, [2]int{8, pictureI}, [2]int{8, pictureI}, [2]int{8, pictureI}, [2]int{8, pictureI}, [2]int{8, pictureI})
	group([2]int{8, pictureI}, [2]int{8, pictureP}, [2]int{8, pictureP}, [2]int{8, pictureI})
	b.get(1)
	group([2]int{8, pictureI}, [2]int{8, pictureI}, [2]int{8, pictureI}, [2]int{4, pictureI})
	group([2]int{8, pictureP}, [2]int{8, pictureP}, [2]int{8, pictureB}, [2]int{8, pictureP}, [2]int{8, pictureP}, [2]int{8, pictureP})
	b.get(1)
	if method == 1 {
		group([2]int{8, pictureI}, [2]int{8, pictureP})
	}
}

// readPicture reads the header of a picture (6.2.5).
func (p *parser) readPicture(data []byte, b *bitReader) (pictureHeader, error) {
	b.init(data)
	l := p.layer
	h := pictureHeader{typ: int(b.get(2))}
	for b.flag() {
		h.seconds++
	}
	b.get(1)
	h.tick = int(b.get(l.tickBits))
	b.get(1)
	h.coded = b.flag()
	if b.over() {
		return h, invalid("a cut picture header")
	}
	if !h.coded {
		return h, nil
	}
	if h.typ == pictureS && l.sprite != spriteGlobal {
		return h, invalid("a picture with global motion in a layer without")
	}
	if h.typ == pictureP || h.typ == pictureS {
		h.down = b.flag()
	}
	for n := l.complexity[h.typ]; n > 0; n -= 32 {
		b.get(min(n, 32))
	}
	h.dcLimit = dcLimits[b.get(3)]
	if l.interlaced {
		h.topFirst, h.alternate = b.flag(), b.flag()
	}
	if h.typ == pictureS {
		if err := p.readTrajectory(b, &h); err != nil {
			return h, err
		}
	}
	h.quant = int32(b.get(5))
	h.fcode = [2]int{1, 1}
	h.markerBits = 17
	if h.typ != pictureI {
		h.fcode[0] = int(b.get(3))
		if h.typ == pictureB {
			h.fcode[1] = int(b.get(3))
		}
		h.markerBits = 16 + max(h.fcode[0], h.fcode[1])
		if h.typ == pictureB {
			h.markerBits = max(18, h.markerBits)
		}
	}
	if b.over() {
		return h, invalid("a cut picture header")
	}
	if h.quant == 0 || h.fcode[0] == 0 || h.fcode[1] == 0 {
		return h, invalid("quantizer %d, ranges of motion %v", h.quant, h.fcode)
	}
	return h, nil
}

// dcLimits are the quantizers from which on intra blocks have no code of its
// own for the DC coefficient, by intra_dc_vlc_thr (table 6-21).
var dcLimits = [8]int32{99, 13, 15, 17, 19, 21, 23, 0}

// readTrajectory reads how far the corners of a picture moved.
func (p *parser) readTrajectory(b *bitReader, h *pictureHeader) error {
	table := getTables().sprite[:]
	for i := range p.layer.points {
		for k := range 2 {
			n, ok := b.next(table, spriteBits)
			if !ok {
				return invalid("a corner of global motion")
			}
			h.trajectory[i][k] = b.signed(n)
			if k == 1 || !p.encoder.ownTrajectory() {
				b.get(1)
			}
		}
	}
	return nil
}
