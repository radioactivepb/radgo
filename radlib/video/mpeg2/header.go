package mpeg2

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radgo/radlib/media"
)

// Start codes.
const (
	codePicture   = 0x00
	codeSliceMin  = 0x01
	codeSliceMax  = 0xaf
	codeSequence  = 0xb3
	codeExtension = 0xb5
	codeEnd       = 0xb7
	codeGroup     = 0xb8
)

// Kinds of extensions.
const (
	extSequence        = 1
	extSequenceDisplay = 2
	extQuantMatrix     = 3
	extScalable        = 5
	extPictureCoding   = 8
)

// Coding types of pictures.
const (
	pictureI = 1 + iota
	pictureP
	pictureB
	pictureD // of MPEG-1: DC coefficients only
)

// Picture structures.
const (
	topField = 1 + iota
	bottomField
	wholeFrame
)

// sequence is what the headers say of the frames that follow.
type sequence struct {
	mpeg1         bool
	width, height int
	aspect        uint32
	progressive   bool
	chroma        int // 1 for 4:2:0, 2 for 4:2:2, 3 for 4:4:4
	lowDelay      bool

	displayWidth, displayHeight int
	color                       media.ColorInfo
}

// sameFrames reports whether frames of both can refer to each other.
func (s *sequence) sameFrames(t *sequence) bool {
	return s.mpeg1 == t.mpeg1 && s.width == t.width && s.height == t.height &&
		s.progressive == t.progressive && s.chroma == t.chroma
}

// pictureHeader is what the headers of a picture say.
type pictureHeader struct {
	temporal     uint32
	typ          int
	fullPel      [2]bool   // forward and backward vectors, in MPEG-1
	fcode        [2][2]int // forward and backward, each horizontal and vertical
	dcPrecision  int
	structure    int
	topFirst     bool
	frameOnly    bool // frame_pred_frame_dct
	concealment  bool
	nonlinear    bool // q_scale_type
	intraTable   int
	alternate    bool
	repeatFirst  bool
	progressive  bool
	codingExtSet bool
}

// parser reads the headers of the stream.
type parser struct {
	seq       sequence
	seqSet    bool
	seqNew    bool // since the last picture
	seqPacket bool // since the packet began
	active    sequence
	// matrices are for intra and other blocks of luma, then the same of
	// chroma, in the order of the zigzag scan.
	matrices [4][64]uint8

	pic     pictureHeader
	picSet  bool // pic waits for its first slice
	skipped bool // the slices belong to a picture that isn't decoded

	closed bool // the group of pictures refers to none before it
}

// decode decodes a packet. Its frame may still be in work then.
func (d *Decoder) decode(data []byte, tag int64) error {
	var failed error
	fail := func(err error) {
		if err != nil && failed == nil {
			failed = err
		}
	}
	p := &d.parser
	p.seqPacket, d.started = false, 0
	at := bytes.Index(data, startCode)
	if at < 0 {
		return invalid("no start code in the packet")
	}
	// The slices are read after the call, when the caller may use its memory
	// again.
	data = append([]byte(nil), data[at:]...)
	for len(data) >= 4 {
		unit := data[4:]
		c := data[3]
		data = nil
		if n := bytes.Index(unit, startCode); n >= 0 {
			unit, data = unit[:n], unit[n:]
		}
		switch {
		case codeSliceMin <= c && c <= codeSliceMax:
			if p.picSet {
				p.picSet = false
				err := d.startPicture(tag)
				p.skipped = err != nil || d.current == nil
				fail(err)
			}
			if !p.skipped && d.current != nil {
				d.current.addSlice(int(c), unit)
			}
		case c == codePicture:
			p.skipped = true // until a slice comes
			fail(p.picture(unit))
		case c == codeSequence:
			d.launch()
			fail(p.sequence(unit))
		case c == codeExtension:
			fail(p.extension(unit))
		case c == codeGroup:
			d.launch()
			if len(unit) < 4 {
				fail(invalid("a cut group header"))
				break
			}
			p.closed = unit[3]&0x40 != 0
			if broken := unit[3]&0x20 != 0; broken && !p.closed {
				d.broken = 2
			}
		case c == codeEnd:
			d.launch()
			d.show()
		}
	}
	if d.current != nil && d.current.complete() {
		d.launch()
	}
	p.skipped = true
	return failed
}

var startCode = []byte{0, 0, 1}

func (p *parser) sequence(data []byte) error {
	var b bitReader
	b.init(data)
	p.seqSet = false
	s := sequence{mpeg1: true, progressive: true, chroma: 1}
	s.width, s.height = int(b.get(12)), int(b.get(12))
	s.aspect = b.get(4)
	b.get(4)  // frame rate
	b.get(18) // bit rate
	b.get(1)
	b.get(11) // buffer size, constrained parameters
	p.matrices[0], p.matrices[1] = [64]uint8{}, [64]uint8{}
	for i, pos := range zigzag {
		p.matrices[0][i], p.matrices[1][i] = defaultIntra[pos], 16
	}
	for i := range 2 {
		if b.flag() {
			readMatrix(&b, &p.matrices[i])
		}
	}
	p.matrices[2], p.matrices[3] = p.matrices[0], p.matrices[1]
	if b.over() {
		return invalid("a cut sequence header")
	}
	if s.width == 0 || s.height == 0 {
		return invalid("a frame of %dx%d", s.width, s.height)
	}
	s.color.BitDepth = 8
	p.seq, p.seqSet, p.seqNew, p.seqPacket = s, true, true, true
	return nil
}

func readMatrix(b *bitReader, m *[64]uint8) {
	for i := range m {
		m[i] = uint8(b.get(8))
	}
}

func (p *parser) extension(data []byte) error {
	var b bitReader
	b.init(data)
	s := &p.seq
	kind := b.get(4)
	switch kind {
	case extSequence:
		if !p.seqSet {
			return nil
		}
		s.mpeg1 = false
		b.get(8) // profile and level
		s.progressive = b.flag()
		s.chroma = int(b.get(2))
		s.width |= int(b.get(2)) << 12
		s.height |= int(b.get(2)) << 12
		b.get(21) // bit rate, buffer size
		s.lowDelay = b.flag()
		if s.chroma == 0 {
			p.seqSet = false
			return invalid("chroma format 0")
		}
	case extSequenceDisplay:
		b.get(3) // the television system it comes from
		if b.flag() {
			s.color.Primaries, s.color.Transfer, s.color.Matrix = colorCode(b.get(8)), colorCode(b.get(8)), colorCode(b.get(8))
		}
		s.displayWidth = int(b.get(14))
		b.get(1)
		s.displayHeight = int(b.get(14))
	case extQuantMatrix:
		for i := range 4 {
			if b.flag() {
				readMatrix(&b, &p.matrices[i])
				if i < 2 {
					p.matrices[i+2] = p.matrices[i]
				}
			}
		}
	case extScalable:
		p.seqSet = false
		return fmt.Errorf("%w: a scalable profile", ErrUnsupported)
	case extPictureCoding:
		if !p.picSet {
			return nil
		}
		h := &p.pic
		for i := range h.fcode {
			h.fcode[i] = [2]int{int(b.get(4)), int(b.get(4))}
		}
		h.dcPrecision = int(b.get(2))
		h.structure = int(b.get(2))
		h.topFirst = b.flag()
		h.frameOnly = b.flag()
		h.concealment = b.flag()
		h.nonlinear = b.flag()
		h.intraTable = int(b.get(1))
		h.alternate = b.flag()
		h.repeatFirst = b.flag()
		b.get(1)
		h.progressive = b.flag()
		h.codingExtSet = true
	}
	if b.over() {
		return invalid("a cut extension of kind %d", kind)
	}
	return nil
}

// colorCode returns a code of H.273 with 0 for unknown.
func colorCode(v uint32) int {
	if v == 2 {
		return 0
	}
	return int(v)
}

func (p *parser) picture(data []byte) error {
	var b bitReader
	b.init(data)
	p.picSet = false
	h := pictureHeader{structure: wholeFrame, frameOnly: true, progressive: true}
	h.temporal = b.get(10)
	h.typ = int(b.get(3))
	b.get(16) // buffer delay
	if h.typ < pictureI || h.typ > pictureD {
		return invalid("picture type %d", h.typ)
	}
	for i := range 2 {
		if h.typ == pictureB || h.typ == pictureP && i == 0 {
			h.fullPel[i] = b.flag()
			f := int(b.get(3))
			h.fcode[i] = [2]int{f, f}
		}
	}
	if b.over() {
		return invalid("a cut picture header")
	}
	p.pic, p.picSet = h, true
	return nil
}

// check looks for what no picture may have.
func (p *parser) check() error {
	h, s := &p.pic, &p.seq
	if !p.seqSet {
		return invalid("no sequence header before the picture")
	}
	if s.mpeg1 {
		if h.codingExtSet {
			return invalid("an MPEG-2 picture in an MPEG-1 sequence")
		}
		return nil
	}
	if !h.codingExtSet {
		return invalid("a picture without its coding extension")
	}
	if h.typ == pictureD {
		return invalid("a D picture in an MPEG-2 sequence")
	}
	if h.structure == 0 || s.progressive && h.structure != wholeFrame {
		return invalid("picture structure %d", h.structure)
	}
	h.fullPel = [2]bool{}
	return nil
}
