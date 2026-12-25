package jbig2

import (
	"slices"
	"sync"
)

// bitReader reads bits, the highest of a byte first.
type bitReader struct {
	b   []byte
	pos int // in bits
}

// peek returns the next n bits, at most 24, with zeros after the end.
func (r *bitReader) peek(n int) uint32 {
	v := uint32(0)
	for i := range 4 {
		v <<= 8
		if k := r.pos>>3 + i; k < len(r.b) {
			v |= uint32(r.b[k])
		}
	}
	return v << (r.pos & 7) >> (32 - n)
}

func (r *bitReader) skip(n int) {
	if r.pos += n; r.pos > 8*len(r.b) {
		fail("the data ends too early")
	}
}

func (r *bitReader) bits(n int) (v uint32) {
	for n > 0 {
		k := min(n, 16)
		v = v<<k | r.peek(k)
		r.skip(k)
		n -= k
	}
	return v
}

// size reads a count or a side of 32 bits. All of them have limits far below
// 1<<30, so what is more is given as that, also where an int has 32 bits.
func (r *bitReader) size() int { return int(min(r.bits(32), 1<<30)) }

func (r *bitReader) align() { r.pos = (r.pos + 7) &^ 7 }

// take returns the next n bytes.
func (r *bitReader) take(n int) []byte {
	r.align()
	p := r.pos >> 3
	if n < 0 || n > len(r.b)-p {
		fail("the data ends too early")
	}
	r.pos += 8 * n
	return r.b[p : p+n]
}

// rest returns the bytes that are left, without taking them.
func (r *bitReader) rest() []byte {
	r.align()
	return r.b[min(r.pos>>3, len(r.b)):]
}

// Kinds of the lines of a Huffman table.
const (
	inRange = iota
	below   // low and all under it
	outOfBand
)

// lineBytes is about what a line takes while its table is made.
const lineBytes = 64

type huffLine struct {
	prefix, bits int
	low          int64
	kind         int
}

// huffTable is a Huffman table: its lines with a code, in the order of the
// codes, and how many codes there are of each length.
type huffTable struct {
	lines []huffLine
	count [33]int
}

// newHuffTable gives the lines their codes as B.3 says.
func newHuffTable(lines []huffLine) *huffTable {
	t := &huffTable{}
	for _, l := range lines {
		if l.prefix >= len(t.count) {
			fail("a Huffman code is too long")
		}
		if l.prefix > 0 {
			t.lines = append(t.lines, l)
			t.count[l.prefix]++
		}
	}
	slices.SortStableFunc(t.lines, func(a, b huffLine) int { return a.prefix - b.prefix })
	return t
}

// line reads a code and returns its line.
func (t *huffTable) line(r *bitReader) *huffLine {
	code, first, k := int64(0), int64(0), int64(0)
	for n := 1; n < len(t.count); n++ {
		code = code<<1 | int64(r.bits(1))
		first <<= 1
		c := int64(t.count[n])
		if code-first < c {
			return &t.lines[k+code-first]
		}
		first += c
		k += c
	}
	fail("no such Huffman code")
	return nil
}

// integer reads a value; ok is false for the out of band one.
func (t *huffTable) integer(r *bitReader) (v int64, ok bool) {
	l := t.line(r)
	switch l.kind {
	case outOfBand:
		return 0, false
	case below:
		return l.low - int64(r.bits(l.bits)), true
	}
	return l.low + int64(r.bits(l.bits)), true
}

// standardLines are tables B.1 to B.15.
var standardLines = [15][]huffLine{
	{{1, 4, 0, 0}, {2, 8, 16, 0}, {3, 16, 272, 0}, {3, 32, 65808, 0}},
	{{1, 0, 0, 0}, {2, 0, 1, 0}, {3, 0, 2, 0}, {4, 3, 3, 0}, {5, 6, 11, 0}, {6, 32, 75, 0}, {6, 0, 0, outOfBand}},
	{{8, 8, -256, 0}, {1, 0, 0, 0}, {2, 0, 1, 0}, {3, 0, 2, 0}, {4, 3, 3, 0}, {5, 6, 11, 0}, {8, 32, -257, below}, {7, 32, 75, 0}, {6, 0, 0, outOfBand}},
	{{1, 0, 1, 0}, {2, 0, 2, 0}, {3, 0, 3, 0}, {4, 3, 4, 0}, {5, 6, 12, 0}, {5, 32, 76, 0}},
	{{7, 8, -255, 0}, {1, 0, 1, 0}, {2, 0, 2, 0}, {3, 0, 3, 0}, {4, 3, 4, 0}, {5, 6, 12, 0}, {7, 32, -256, below}, {6, 32, 76, 0}},
	{{5, 10, -2048, 0}, {4, 9, -1024, 0}, {4, 8, -512, 0}, {4, 7, -256, 0}, {5, 6, -128, 0}, {5, 5, -64, 0}, {4, 5, -32, 0}, {2, 7, 0, 0},
		{3, 7, 128, 0}, {3, 8, 256, 0}, {4, 9, 512, 0}, {4, 10, 1024, 0}, {6, 32, -2049, below}, {6, 32, 2048, 0}},
	{{4, 9, -1024, 0}, {3, 8, -512, 0}, {4, 7, -256, 0}, {5, 6, -128, 0}, {5, 5, -64, 0}, {4, 5, -32, 0}, {4, 5, 0, 0}, {5, 5, 32, 0},
		{5, 6, 64, 0}, {4, 7, 128, 0}, {3, 8, 256, 0}, {3, 9, 512, 0}, {3, 10, 1024, 0}, {5, 32, -1025, below}, {5, 32, 2048, 0}},
	{{8, 3, -15, 0}, {9, 1, -7, 0}, {8, 1, -5, 0}, {9, 0, -3, 0}, {7, 0, -2, 0}, {4, 0, -1, 0}, {2, 1, 0, 0}, {5, 0, 2, 0}, {6, 0, 3, 0},
		{3, 4, 4, 0}, {6, 1, 20, 0}, {4, 4, 22, 0}, {4, 5, 38, 0}, {5, 6, 70, 0}, {5, 7, 134, 0}, {6, 7, 262, 0}, {7, 8, 390, 0}, {6, 10, 646, 0},
		{9, 32, -16, below}, {9, 32, 1670, 0}, {2, 0, 0, outOfBand}},
	{{8, 4, -31, 0}, {9, 2, -15, 0}, {8, 2, -11, 0}, {9, 1, -7, 0}, {7, 1, -5, 0}, {4, 1, -3, 0}, {3, 1, -1, 0}, {3, 1, 1, 0}, {5, 1, 3, 0},
		{6, 1, 5, 0}, {3, 5, 7, 0}, {6, 2, 39, 0}, {4, 5, 43, 0}, {4, 6, 75, 0}, {5, 7, 139, 0}, {5, 8, 267, 0}, {6, 8, 523, 0}, {7, 9, 779, 0},
		{6, 11, 1291, 0}, {9, 32, -32, below}, {9, 32, 3339, 0}, {2, 0, 0, outOfBand}},
	{{7, 4, -21, 0}, {8, 0, -5, 0}, {7, 0, -4, 0}, {5, 0, -3, 0}, {2, 2, -2, 0}, {5, 0, 2, 0}, {6, 0, 3, 0}, {7, 0, 4, 0}, {8, 0, 5, 0},
		{2, 6, 6, 0}, {5, 5, 70, 0}, {6, 5, 102, 0}, {6, 6, 134, 0}, {6, 7, 198, 0}, {6, 8, 326, 0}, {6, 9, 582, 0}, {6, 10, 1094, 0},
		{7, 11, 2118, 0}, {8, 32, -22, below}, {8, 32, 4166, 0}, {2, 0, 0, outOfBand}},
	{{1, 0, 1, 0}, {2, 1, 2, 0}, {4, 0, 4, 0}, {4, 1, 5, 0}, {5, 1, 7, 0}, {5, 2, 9, 0}, {6, 2, 13, 0}, {7, 2, 17, 0}, {7, 3, 21, 0},
		{7, 4, 29, 0}, {7, 5, 45, 0}, {7, 6, 77, 0}, {7, 32, 141, 0}},
	{{1, 0, 1, 0}, {2, 0, 2, 0}, {3, 1, 3, 0}, {5, 0, 5, 0}, {5, 1, 6, 0}, {6, 1, 8, 0}, {7, 0, 10, 0}, {7, 1, 11, 0}, {7, 2, 13, 0},
		{7, 3, 17, 0}, {7, 4, 25, 0}, {8, 5, 41, 0}, {8, 32, 73, 0}},
	{{1, 0, 1, 0}, {3, 0, 2, 0}, {4, 0, 3, 0}, {5, 0, 4, 0}, {4, 1, 5, 0}, {3, 3, 7, 0}, {6, 1, 15, 0}, {6, 2, 17, 0}, {6, 3, 21, 0},
		{6, 4, 29, 0}, {6, 5, 45, 0}, {7, 6, 77, 0}, {7, 32, 141, 0}},
	{{3, 0, -2, 0}, {3, 0, -1, 0}, {1, 0, 0, 0}, {3, 0, 1, 0}, {3, 0, 2, 0}},
	{{7, 4, -24, 0}, {6, 2, -8, 0}, {5, 1, -4, 0}, {4, 0, -2, 0}, {3, 0, -1, 0}, {1, 0, 0, 0}, {3, 0, 1, 0}, {4, 0, 2, 0}, {5, 1, 3, 0},
		{6, 2, 5, 0}, {7, 4, 9, 0}, {7, 32, -25, below}, {7, 32, 25, 0}},
}

var standardTables = sync.OnceValue(func() (t [15]*huffTable) {
	for i, l := range standardLines {
		t[i] = newHuffTable(l)
	}
	return t
})

// standard is table B.n.
func standard(n int) *huffTable { return standardTables()[n-1] }

// readTable reads the table of a tables segment, B.2.
func (d *decoder) readTable(b []byte) *huffTable {
	r := &bitReader{b: b}
	flags := int(r.bits(8))
	low, high := int64(int32(r.bits(32))), int64(int32(r.bits(32)))
	ps, rs := flags>>1&7+1, flags>>4&7+1
	var lines []huffLine
	add := func(bits int, low int64, kind int) {
		d.spend(16)
		d.hold(lineBytes)
		lines = append(lines, huffLine{int(r.bits(ps)), bits, low, kind})
	}
	for at := low; at < high; {
		if len(lines) > 1<<16 {
			fail("a Huffman table is too long")
		}
		prefix, bits := int(r.bits(ps)), int(r.bits(rs))
		if bits > 32 {
			fail("a Huffman table is wrong")
		}
		d.spend(16)
		d.hold(lineBytes)
		lines = append(lines, huffLine{prefix, bits, at, inRange})
		at += 1 << bits
	}
	add(32, low-1, below)
	add(32, high, inRange)
	if flags&1 != 0 {
		add(0, 0, outOfBand)
	}
	return newHuffTable(lines)
}

// readSymbolCodes reads the codes of n symbol IDs, 7.4.3.1.7. The low value
// of a line is the ID.
func readSymbolCodes(r *bitReader, n int) *huffTable {
	runs := make([]huffLine, 35)
	for i := range runs {
		runs[i] = huffLine{int(r.bits(4)), 0, int64(i), inRange}
	}
	t := newHuffTable(runs)
	lines := make([]huffLine, 0, min(n, 1<<16))
	for len(lines) < n {
		v, _ := t.integer(r)
		prefix, times := 0, 1
		switch {
		case v < 32:
			prefix = int(v)
		case v == 32:
			if len(lines) == 0 {
				fail("a code length repeats nothing")
			}
			prefix, times = lines[len(lines)-1].prefix, 3+int(r.bits(2))
		case v == 33:
			times = 3 + int(r.bits(3))
		default:
			times = 11 + int(r.bits(7))
		}
		for range min(times, n-len(lines)) {
			lines = append(lines, huffLine{prefix, 0, int64(len(lines)), inRange})
		}
	}
	r.align()
	return newHuffTable(lines)
}
