package mpeg4

import (
	"bytes"

	"git.radon.win/radon/radgo/radlib/video/internal/mpegdct"
)

// Scans, as places in a block whose rows and columns are exchanged.
const (
	scanZigzag = iota
	scanAcross
	scanDown
)

// state is the state of decoding a picture.
type state struct {
	*coded
	tables   *codeTables
	scans    [3][64]uint8
	weights  [2][64]uint8 // of the layer's matrices, by such places
	bits     bitReader
	quant    int32
	dcScale  [2]int32 // for luma and chroma
	mbX, mbY int
	at       int  // the number of the macroblock
	first    int  // and of the first one of the packet
	split    bool // the packet is partitioned

	edges  [2][]edge  // of this row of macroblocks and the one above
	around [3]*edge   // to the left, above, and above that to the left
	used   [128]uint8 // places of the coefficients of an intra block
	block  mpegdct.Block

	// vectors are those that the next ones of a B picture are predicted
	// from, forward and backward, for both fields.
	vectors [2][2][2]int32
	mb      macroblock
	parts   []macroblock // of a partitioned packet

	outside [24 * 17]byte // samples around the picture, see fetch
	half    [2][16 * 17]byte
}

func (s *state) setQuant(q int32) {
	s.quant = q
	s.dcScale = [2]int32{dcScale(q, false), dcScale(q, true)}
}

func (s *state) moveTo(at int) {
	s.at, s.mbX, s.mbY = at, at%s.mbW, at/s.mbW
}

// decode decodes a picture.
func (s *state) decode(c *coded) {
	s.coded = c
	total := c.mbW * c.mbH
	s.moveTo(0)
	if !c.coded {
		s.fillTo(total, false)
		return
	}
	for i, scan := range [3]*[64]uint8{&zigzag, &acrossFirst, &downFirst} {
		for k, pos := range scan {
			s.scans[i][k] = exchange(pos)
		}
	}
	if c.matrix {
		for i := range s.weights {
			for pos, w := range c.matrices[i] {
				s.weights[i][exchange(uint8(pos))] = w
			}
		}
	}
	for i := range s.edges {
		if len(s.edges[i]) != c.mbW {
			s.edges[i] = make([]edge, c.mbW)
		}
		for x := range s.edges[i] {
			s.edges[i][x].at = -1
		}
	}
	s.split = c.partitioned && c.typ != pictureB
	s.bits = c.bits
	s.setQuant(c.quant)
	for start := 0; ; {
		// A packet has all macroblocks up to the first of the next one.
		next, end := s.nextPacket(start, total)
		rest := s.bits.data[end:]
		s.bits.data = s.bits.data[:end]
		s.first = start
		if s.split {
			s.partitions(next)
		} else {
			s.packet(next)
		}
		s.fillTo(next, true)
		if next == total {
			return
		}
		start = next
		s.packetHeader(rest)
	}
}

func exchange(pos uint8) uint8 { return pos&7<<3 | pos>>3 }

// nextPacket looks for the packet after the one that s.bits is at. It returns
// the number of its first macroblock and where its marker is in the data, or
// total and the end of the data.
func (s *state) nextPacket(start, total int) (number, end int) {
	data := s.bits.data
	if s.noMarkers {
		return total, len(data)
	}
	for from := (s.bits.at() + 7) / 8; from < len(data); from++ {
		n := bytes.Index(data[from:], []byte{0, 0})
		if n < 0 {
			break
		}
		from += n
		var b bitReader
		b.init(data[from:])
		if b.get(s.markerBits) != 1 {
			continue
		}
		at, quant := int(b.get(bitsFor(total))), b.get(5)
		if at > start && at < total && quant != 0 && !b.over() {
			return at, from
		}
	}
	return total, len(data)
}

// packetHeader goes on with a packet, which begins with its marker. What a
// packet can say again of the picture is known from there.
func (s *state) packetHeader(data []byte) {
	b := &s.bits
	b.init(data)
	b.get(s.markerBits)
	b.get(bitsFor(s.mbW * s.mbH))
	s.setQuant(int32(b.get(5)))
	if !b.flag() {
		return
	}
	for b.flag() {
	}
	b.get(1)
	b.get(s.tickBits)
	b.get(1)
	b.get(2)
	b.get(3)
	if s.typ == pictureS {
		// Of no use, but to be skipped.
		p := parser{layer: s.layer, encoder: s.encoder}
		p.readTrajectory(b, new(pictureHeader))
	}
	if s.typ != pictureI {
		b.get(3)
	}
	if s.typ == pictureB {
		b.get(3)
	}
}

// packet decodes the macroblocks before end, up to the first damage.
func (s *state) packet(end int) {
	s.vectors = [2][2][2]int32{}
	for s.at < end {
		// B pictures may end with macroblocks that take no bits.
		if s.typ != pictureB && s.bits.stuffed() {
			return
		}
		ok := false
		if s.typ == pictureB {
			ok = s.macroblockB()
		} else {
			ok = s.macroblock()
		}
		if !ok || s.bits.over() {
			return
		}
		s.finished()
	}
}

// finished goes on to the next macroblock.
func (s *state) finished() {
	s.at++
	if s.mbX++; s.mbX == s.mbW {
		s.mbX = 0
		s.mbY++
		s.out.job.Done(&s.out.rows, s.mbY)
	}
}

// fillTo gives the macroblocks before end the samples of the reference
// picture.
func (s *state) fillTo(end int, damage bool) {
	for s.at < end {
		if damage {
			s.out.damaged = true
		}
		s.pic.blocks[s.at] = blockInfo{flags: infoSkipped}
		s.conceal()
		s.finished()
	}
}

// conceal gives a macroblock the samples of the reference picture.
func (s *state) conceal() {
	if s.refs[0] != nil {
		s.predictWhole(0, [2]int16{}, false)
	} else {
		s.gray()
	}
}

// gray fills a macroblock.
func (s *state) gray() {
	for i := range 6 {
		dst, stride := s.blockAt(i, false)
		for y := range 8 {
			for x := range 8 {
				dst[y*stride+x] = 128
			}
		}
	}
}

// blockAt returns where a block goes.
func (s *state) blockAt(i int, fieldDCT bool) ([]byte, int) {
	if i >= 4 {
		stride := s.pic.strides[i-3]
		return s.pic.planes[i-3][8*(s.mbY*stride+s.mbX):], stride
	}
	stride := s.pic.strides[0]
	at := 16*s.mbY*stride + 16*s.mbX + i&1*8
	if fieldDCT {
		return s.pic.planes[0][at+i>>1*stride:], 2 * stride
	}
	return s.pic.planes[0][at+i>>1*8*stride:], stride
}
