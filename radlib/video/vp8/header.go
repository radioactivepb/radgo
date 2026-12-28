package vp8

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/internal/vp8data"
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// The reference frames of a macroblock.
const (
	intraFrame = iota
	lastFrame
	goldenFrame
	altrefFrame
)

// stream is what frames leave for those after them, apart from the pictures.
type stream struct {
	width, height  int
	scaleX, scaleY uint8
	segments       segmentation
	filter         filterHeader
	probs          probTables
	signBias       [4]bool // by reference frame
	mbCols, mbRows int
	segmentMap     []uint8
	haveKey        bool // a key frame was read
}

type segmentation struct {
	enabled, updateMap bool
	absolute           bool // the values replace those of the frame
	quantizer, level   [4]int
	probs              [3]uint8
}

type filterHeader struct {
	simple       bool
	level        int
	sharpness    int
	deltaEnabled bool
	refDeltas    [4]int
	modeDeltas   [4]int
}

type probTables struct {
	coef   [4][8][3][11]uint8
	mv     [2][mvProbs]uint8
	mode   [4]uint8
	uvMode [3]uint8
}

// frameHeader is the header of a frame (section 9 of RFC 6386).
type frameHeader struct {
	key     bool
	version int
	show    bool

	segments segmentation
	filter   filterHeader
	probs    probTables
	signBias [4]bool

	parts [][]byte // the partitions of the coefficients

	quantizer                     int
	y1DC, y2DC, y2AC, uvDC, uvAC  int
	refresh                       [4]bool // by reference frame
	copyGolden, copyAltref        int
	skipping                      bool // macroblocks say whether they have coefficients
	skipProb                      uint8
	interProb, lastProb, goldProb uint8
	modes                         codec.BoolDecoder // at the first macroblock
}

const (
	tagSize    = 3
	keyTagSize = 10
)

// readTag reads what comes before the first partition and returns the
// partition and what follows it. At a key frame it sets the size of the
// stream.
func (d *Decoder) readTag(data []byte, h *frameHeader) (first, rest []byte, err error) {
	if len(data) < tagSize {
		return nil, nil, invalid("a packet of %d bytes", len(data))
	}
	tag := int(data[0]) | int(data[1])<<8 | int(data[2])<<16
	h.key = tag&1 == 0
	h.version = tag >> 1 & 7
	h.show = tag>>4&1 != 0
	size := tag >> 5
	if h.version > 3 {
		return nil, nil, fmt.Errorf("%w: version %d", ErrUnsupported, h.version)
	}
	s := &d.stream
	rest = data[tagSize:]
	if h.key {
		if len(data) < keyTagSize {
			return nil, nil, invalid("a key frame of %d bytes", len(data))
		}
		if data[3] != 0x9d || data[4] != 0x01 || data[5] != 0x2a {
			return nil, nil, invalid("a key frame without its start code")
		}
		rest = data[keyTagSize:]
		w, ht := int(data[6])|int(data[7])<<8, int(data[8])|int(data[9])<<8
		width, height := w&0x3fff, ht&0x3fff
		if width == 0 || height == 0 {
			return nil, nil, invalid("size %dx%d", width, height)
		}
		if err := d.checkSize(width, height); err != nil {
			return nil, nil, err
		}
		cols, rows := (width+15)>>4, (height+15)>>4
		// The two flags that each macroblock has at least take more than 1.6
		// bits, so this many can't come out of the data. That is checked
		// before there is memory for them.
		if cols*rows > 8*size+16 {
			return nil, nil, invalid("%d bytes for a frame of %dx%d", size, width, height)
		}
		if cols*rows != len(s.segmentMap) {
			s.segmentMap = make([]uint8, cols*rows)
		}
		s.width, s.height, s.mbCols, s.mbRows = width, height, cols, rows
		s.scaleX, s.scaleY = uint8(w>>14), uint8(ht>>14)
		s.haveKey = true
	} else if !s.haveKey {
		return nil, nil, invalid("no key frame yet")
	}
	if size > len(rest) {
		return nil, nil, invalid("the first partition has %d of %d bytes", len(rest), size)
	}
	return rest[:size], rest[size:], nil
}

// readHeader reads the header of a frame from its first partition; rest is
// what follows that.
func (s *stream) readHeader(first, rest []byte, h *frameHeader) error {
	b := &h.modes
	b.Init(first)
	flag := func() bool { return b.Read(128) != 0 }
	// optional reads a number with a sign if a flag says that there is one.
	optional := func(bits int) int {
		if !flag() {
			return 0
		}
		v := b.Literal(bits)
		if flag() {
			v = -v
		}
		return v
	}
	if h.key {
		if flag() {
			return fmt.Errorf("%w: a reserved color space", ErrUnsupported)
		}
		flag() // whether samples need no clamping; they never lose by it
		s.segments = segmentation{}
		s.filter = filterHeader{}
		s.probs = probTables{coef: vp8data.CoefProbs, mv: defaultMvProbs, mode: defaultModeProbs, uvMode: defaultUVModeProbs}
		s.signBias = [4]bool{}
	}

	seg := &s.segments
	seg.enabled, seg.updateMap = flag(), false
	if seg.enabled {
		seg.updateMap = flag()
		if flag() {
			seg.absolute = flag()
			for i := range seg.quantizer {
				seg.quantizer[i] = optional(7)
			}
			for i := range seg.level {
				seg.level[i] = optional(6)
			}
		}
		if seg.updateMap {
			for i := range seg.probs {
				seg.probs[i] = 255
				if flag() {
					seg.probs[i] = uint8(b.Literal(8))
				}
			}
		}
	}

	f := &s.filter
	f.simple = flag()
	f.level = b.Literal(6)
	f.sharpness = b.Literal(3)
	f.deltaEnabled = flag()
	if f.deltaEnabled && flag() {
		for _, deltas := range []*[4]int{&f.refDeltas, &f.modeDeltas} {
			for i := range deltas {
				if flag() {
					deltas[i] = b.Literal(6)
					if flag() {
						deltas[i] = -deltas[i]
					}
				}
			}
		}
	}

	if err := h.splitPartitions(rest, 1<<b.Literal(2)); err != nil {
		return err
	}

	h.quantizer = b.Literal(7)
	h.y1DC, h.y2DC, h.y2AC, h.uvDC, h.uvAC = optional(4), optional(4), optional(4), optional(4), optional(4)

	h.refresh = [4]bool{lastFrame: true, goldenFrame: true, altrefFrame: true}
	h.copyGolden, h.copyAltref = 0, 0
	if !h.key {
		h.refresh[goldenFrame] = flag()
		h.refresh[altrefFrame] = flag()
		if !h.refresh[goldenFrame] {
			h.copyGolden = b.Literal(2)
		}
		if !h.refresh[altrefFrame] {
			h.copyAltref = b.Literal(2)
		}
		if h.copyGolden == 3 || h.copyAltref == 3 {
			return invalid("a copy of no reference frame")
		}
		s.signBias[goldenFrame] = flag()
		s.signBias[altrefFrame] = flag()
	}
	saved := s.probs
	keep := flag()
	if !h.key {
		h.refresh[lastFrame] = flag()
	}

	p := &s.probs
	for i := range p.coef {
		for j := range p.coef[i] {
			for k := range p.coef[i][j] {
				for l := range p.coef[i][j][k] {
					if b.Read(vp8data.CoefUpdates[i][j][k][l]) != 0 {
						p.coef[i][j][k][l] = uint8(b.Literal(8))
					}
				}
			}
		}
	}
	h.skipping = flag()
	if h.skipping {
		h.skipProb = uint8(b.Literal(8))
	}
	if !h.key {
		h.interProb = uint8(b.Literal(8))
		h.lastProb = uint8(b.Literal(8))
		h.goldProb = uint8(b.Literal(8))
		if flag() {
			for i := range p.mode {
				p.mode[i] = uint8(b.Literal(8))
			}
		}
		if flag() {
			for i := range p.uvMode {
				p.uvMode[i] = uint8(b.Literal(8))
			}
		}
		for i := range p.mv {
			for j := range p.mv[i] {
				if b.Read(mvUpdates[i][j]) != 0 {
					p.mv[i][j] = uint8(max(1, b.Literal(7)<<1))
				}
			}
		}
	}

	h.segments, h.filter, h.probs, h.signBias = s.segments, s.filter, s.probs, s.signBias
	if !keep {
		s.probs = saved
	}
	return nil
}

// splitPartitions finds the n partitions of the coefficients.
func (h *frameHeader) splitPartitions(data []byte, n int) error {
	sizes := 3 * (n - 1)
	if len(data) < sizes {
		return invalid("%d bytes for %d partitions", len(data), n)
	}
	h.parts = h.parts[:0]
	rest := data[sizes:]
	for i := range n - 1 {
		size := int(data[3*i]) | int(data[3*i+1])<<8 | int(data[3*i+2])<<16
		if size > len(rest) {
			return invalid("partition %d has %d of %d bytes", i, len(rest), size)
		}
		h.parts = append(h.parts, rest[:size])
		rest = rest[size:]
	}
	h.parts = append(h.parts, rest)
	return nil
}
