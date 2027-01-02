package theora

import (
	"fmt"
	"math/bits"

	"git.radon.win/radon/radgo/radlib/media"
)

// The pixel formats (section 4.4 of the specification).
const (
	pixels420 = 0
	pixels422 = 2
	pixels444 = 3
)

// info is the identification header (6.2).
type info struct {
	codedWidth, codedHeight int // whole macroblocks
	x, y, width, height     int // the part to show; y counts from the bottom
	aspectX, aspectY        int // of a pixel, 0 if unknown
	colorSpace, format      int
}

// table is a Huffman code. Each of its nodes is a token or the places of the
// nodes for the next bit. look has where the first bits of a code lead to.
type table struct {
	nodes [63]node
	n     int
	look  [256]look
}

type node struct {
	token int8     // -1 if the code goes on
	next  [2]uint8 // for the bits 0 and 1
}

// look is a token and the length of its code, or if that is longer than 8 bits
// the node to go on with.
type look struct {
	token  int8
	length uint8
	node   uint8
}

// setup is the setup header (6.4).
type setup struct {
	limits [64]uint8 // of the loop filter
	// The factors of quality index, type (intra and inter) and plane, in zigzag
	// order; nil until they are needed.
	factors [64][2][3]*[64]uint16
	tables  [80]table

	acScale, dcScale [64]uint16
	matrices         [][64]uint8
	ranges           [2][3][]quantRange
}

// quantRange goes from one quality index to another, with a matrix at each end.
type quantRange struct{ start, size, from, to int }

// header reads a header packet.
func (d *Decoder) header(data []byte) error {
	if len(data) < 7 || string(data[1:7]) != "theora" {
		return invalid("unknown header")
	}
	r := newBitReader(data[7:])
	switch data[0] {
	case 0x80:
		in, err := readInfo(&r)
		if err != nil {
			return err
		}
		if err := d.checkSize(in.codedWidth, in.codedHeight); err != nil {
			return err
		}
		if in != d.info {
			d.setRef(&d.golden, nil)
			d.setRef(&d.last, nil)
			d.layout = nil
		}
		d.info, d.setup = in, nil
	case 0x82:
		if d.info.width == 0 {
			return invalid("the first header is missing")
		}
		s, err := readSetup(&r)
		if err != nil {
			return err
		}
		d.setup = s
	}
	return nil // also for the comments, and headers of later versions
}

func readInfo(r *bitReader) (in info, err error) {
	major, minor := r.bits(8), r.bits(8)
	r.bits(8)
	if major != 3 || minor != 2 {
		return in, fmt.Errorf("%w: version %d.%d", ErrUnsupported, major, minor)
	}
	in.codedWidth, in.codedHeight = r.bits(16)*16, r.bits(16)*16
	in.width, in.height = r.bits(24), r.bits(24)
	in.x, in.y = r.bits(8), r.bits(8)
	r.bits(32) // the frame rate, which the container has too
	r.bits(32)
	in.aspectX, in.aspectY = r.bits(24), r.bits(24)
	in.colorSpace = r.bits(8)
	r.bits(24) // bit rate
	r.bits(6)  // quality
	r.bits(5)  // granule shift
	in.format = r.bits(2)
	reserved := r.bits(3)
	switch {
	case r.ended():
		return in, invalid("first header is too short")
	case in.width == 0 || in.height == 0 || in.x+in.width > in.codedWidth || in.y+in.height > in.codedHeight:
		return in, invalid("picture of %dx%d at %d,%d in a frame of %dx%d", in.width, in.height, in.x, in.y, in.codedWidth, in.codedHeight)
	case in.format == 1 || reserved != 0:
		return in, fmt.Errorf("%w: pixel format %d", ErrUnsupported, in.format)
	}
	return in, nil
}

func (in *info) subsampling() (x, y int) {
	switch in.format {
	case pixels420:
		return 1, 1
	case pixels422:
		return 1, 0
	}
	return 0, 0
}

func (in *info) color() media.ColorInfo {
	// Both are those of BT.601 but for the primaries; the camera's curve is
	// that of BT.709 (4.3).
	switch in.colorSpace {
	case 1:
		return media.ColorInfo{Primaries: 4, Transfer: 1, Matrix: 6, BitDepth: 8}
	case 2:
		return media.ColorInfo{Primaries: 5, Transfer: 1, Matrix: 5, BitDepth: 8}
	}
	return media.ColorInfo{BitDepth: 8}
}

func (in *info) renderSize() (w, h int) {
	x, y := int64(in.aspectX), int64(in.aspectY)
	if x == 0 || y == 0 || x == y {
		return in.width, in.height
	}
	// Make it larger, not smaller, and no more than a hostile shape allows.
	if x > y {
		return int(min((int64(in.width)*x+y/2)/y, 1<<20)), in.height
	}
	return in.width, int(min((int64(in.height)*y+x/2)/x, 1<<20))
}

func readSetup(r *bitReader) (*setup, error) {
	s := new(setup)
	n := r.bits(3)
	for i := range s.limits {
		s.limits[i] = uint8(r.bits(n))
	}
	// Quantization (6.4.2).
	n = r.bits(4) + 1
	for i := range s.acScale {
		s.acScale[i] = uint16(r.bits(n))
	}
	n = r.bits(4) + 1
	for i := range s.dcScale {
		s.dcScale[i] = uint16(r.bits(n))
	}
	count := r.bits(9) + 1
	if count > 384 {
		return nil, invalid("%d matrices", count)
	}
	s.matrices = make([][64]uint8, count)
	for i := range s.matrices {
		if r.ended() {
			return nil, invalid("setup header is too short")
		}
		for j := range 64 {
			s.matrices[i][j] = uint8(r.bits(8))
		}
	}
	for i := range 6 {
		typ, plane := i/3, i%3
		if i > 0 && r.bit() == 0 {
			from := i - 1
			if typ > 0 && r.bit() == 1 {
				from = i - 3
			}
			s.ranges[typ][plane] = s.ranges[from/3][from%3]
			continue
		}
		width := bits.Len(uint(count - 1))
		from := r.bits(width)
		var list []quantRange
		for at := 0; at < 63; {
			size := r.bits(bits.Len(uint(62-at))) + 1
			to := r.bits(width)
			if at+size > 63 || from >= count || to >= count {
				return nil, invalid("bad quantization ranges")
			}
			list = append(list, quantRange{at, size, from, to})
			at, from = at+size, to
		}
		s.ranges[typ][plane] = list
	}
	for i := range s.tables {
		t := &s.tables[i]
		tokens := 0
		if _, err := t.read(r, 0, &tokens); err != nil {
			return nil, err
		}
		t.fill()
	}
	if r.ended() {
		return nil, invalid("setup header is too short")
	}
	return s, nil
}

// read reads the node of a code after depth bits, and those after it, and
// returns its place (6.4.4).
func (t *table) read(r *bitReader, depth int, tokens *int) (uint8, error) {
	if depth > 32 || *tokens == 32 || t.n == len(t.nodes) {
		return 0, invalid("bad Huffman code")
	}
	at := t.n
	t.n++
	if r.bit() == 1 {
		*tokens++
		t.nodes[at].token = int8(r.bits(5))
		return uint8(at), nil
	}
	t.nodes[at].token = -1
	for i := range 2 {
		next, err := t.read(r, depth+1, tokens)
		if err != nil {
			return 0, err
		}
		t.nodes[at].next[i] = next
	}
	return uint8(at), nil
}

func (t *table) fill() {
	for i := range t.look {
		at, n := uint8(0), 0
		for ; n < 8 && t.nodes[at].token < 0; n++ {
			at = t.nodes[at].next[i>>(7-n)&1]
		}
		t.look[i] = look{t.nodes[at].token, uint8(n), at}
	}
}

// zigzag has the place of each coefficient, 8*row + column, in the order of
// the stream.
var zigzag = [64]uint8{
	0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
}

// quant returns the factors for a quality index (6.4.3), in zigzag order.
func (s *setup) quant(index, typ, plane int) *[64]uint16 {
	if f := s.factors[index][typ][plane]; f != nil {
		return f
	}
	list := s.ranges[typ][plane]
	i := 0
	for index > list[i].start+list[i].size {
		i++
	}
	q := list[i]
	f := new([64]uint16)
	for i, place := range zigzag {
		a, b := int(s.matrices[q.from][place]), int(s.matrices[q.to][place])
		m := (2*(q.start+q.size-index)*a + 2*(index-q.start)*b + q.size) / (2 * q.size)
		scale, least := int(s.acScale[index]), 8<<typ
		if i == 0 {
			scale, least = int(s.dcScale[index]), 16<<typ
		}
		f[i] = uint16(max(least, min(scale*m/100*4, 4096)))
	}
	s.factors[index][typ][plane] = f
	return f
}
