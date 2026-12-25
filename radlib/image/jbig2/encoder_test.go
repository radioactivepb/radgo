package jbig2

import (
	"encoding/binary"
	"math/bits"
)

// An encoder for the tests: it follows the same clauses of T.88 as the
// decoder, from the other side.

// arithEncoder is that of annex E.
type arithEncoder struct {
	out  []byte // out[0] stands before the data
	c, a uint32
	ct   int
}

func newEncoder() *arithEncoder { return &arithEncoder{out: []byte{0}, a: 0x8000, ct: 12} }

func (e *arithEncoder) byteOut() {
	last := &e.out[len(e.out)-1]
	if *last != 0xFF && e.c >= 0x8000000 {
		if *last++; *last == 0xFF {
			e.c &= 0x7FFFFFF
		}
	}
	if *last == 0xFF {
		e.out = append(e.out, byte(e.c>>20))
		e.c &= 0xFFFFF
		e.ct = 7
		return
	}
	e.out = append(e.out, byte(e.c>>19))
	e.c &= 0x7FFFF
	e.ct = 8
}

func (e *arithEncoder) bit(cx *context, v uint8) {
	s := &qeStates[*cx>>1]
	mps := uint8(*cx & 1)
	e.a -= s.qe
	if v == mps {
		if e.a&0x8000 != 0 {
			e.c += s.qe
			return
		}
		if e.a < s.qe {
			e.a = s.qe
		} else {
			e.c += s.qe
		}
		*cx = context(s.nmps<<1 | mps)
	} else {
		if e.a < s.qe {
			e.c += s.qe
		} else {
			e.a = s.qe
		}
		*cx = context(s.nlps<<1 | mps ^ s.swap)
	}
	for {
		e.a <<= 1
		e.c <<= 1
		if e.ct--; e.ct == 0 {
			e.byteOut()
		}
		if e.a&0x8000 != 0 {
			return
		}
	}
}

func (e *arithEncoder) flush() []byte {
	t := e.c + e.a
	if e.c |= 0xFFFF; e.c >= t {
		e.c -= 0x8000
	}
	e.c <<= e.ct
	e.byteOut()
	e.c <<= e.ct
	e.byteOut()
	if e.out[len(e.out)-1] != 0xFF {
		e.out = append(e.out, 0xFF)
	}
	return append(e.out, 0xAC)[1:]
}

const oob = 1 << 30 // stands for the out of band value

func (e *arithEncoder) integer(cx *intContext, v int64) {
	prev := 1
	put := func(b uint8) {
		e.bit(&cx[prev], b)
		if prev < 256 {
			prev = prev<<1 | int(b)
		} else {
			prev = (prev<<1|int(b))&511 | 256
		}
	}
	if v == oob {
		for _, b := range []uint8{1, 0, 0, 0} {
			put(b)
		}
		return
	}
	put(uint8(uint64(v) >> 63))
	if v < 0 {
		v = -v
	}
	r := 0
	for r < 5 && v >= intRanges[r+1].add {
		put(1)
		r++
	}
	if r < 5 {
		put(0)
	}
	v -= intRanges[r].add
	for i := intRanges[r].bits - 1; i >= 0; i-- {
		put(uint8(v >> i & 1))
	}
}

func (e *arithEncoder) id(cx []context, n, id int) {
	prev := 1
	for i := n - 1; i >= 0; i-- {
		b := id >> i & 1
		e.bit(&cx[prev], uint8(b))
		prev = prev<<1 | b
	}
}

// genericContext is the context of a pixel, looked up pixel by pixel.
func genericContext(b *bitmap, x, y, tmpl int, at [][2]int) int {
	var places [][2]int // the lowest bit first
	line := func(y, from, to int) {
		for x := from; x >= to; x-- {
			places = append(places, [2]int{x, y})
		}
	}
	switch tmpl {
	case 0:
		line(0, -1, -4)
		places = append(places, at[0])
		line(-1, 2, -2)
		places = append(places, at[1], at[2])
		line(-2, 1, -1)
		places = append(places, at[3])
	case 1:
		line(0, -1, -3)
		places = append(places, at[0])
		line(-1, 2, -2)
		line(-2, 2, -1)
	case 2:
		line(0, -1, -2)
		places = append(places, at[0])
		line(-1, 1, -2)
		line(-2, 1, -1)
	case 3:
		line(0, -1, -4)
		places = append(places, at[0])
		line(-1, 1, -3)
	}
	c := 0
	for i, p := range places {
		c |= int(b.at(x+p[0], y+p[1])) << i
	}
	return c
}

func (e *arithEncoder) generic(cx []context, b *bitmap, tmpl int, at [][2]int, typical bool, skip *bitmap) {
	was := uint8(0)
	for y := range b.h {
		if typical {
			same := uint8(1)
			for x := range b.w {
				if b.at(x, y) != b.at(x, y-1) {
					same = 0
				}
			}
			e.bit(&cx[templates[tmpl].same], same^was)
			if was = same; same == 1 {
				continue
			}
		}
		for x := range b.w {
			if skip == nil || skip.at(x, y) == 0 {
				e.bit(&cx[genericContext(b, x, y, tmpl, at)], b.at(x, y))
			}
		}
	}
}

func (e *arithEncoder) refine(cx []context, b, ref *bitmap, dx, dy, tmpl int, at [][2]int, typical bool) {
	was := uint8(0)
	even := func(x, y int) bool {
		for j := -1; j <= 1; j++ {
			for i := -1; i <= 1; i++ {
				if ref.at(x-dx+i, y-dy+j) != ref.at(x-dx, y-dy) {
					return false
				}
			}
		}
		return true
	}
	for y := range b.h {
		if typical {
			same, ltp := uint8(1), 1<<8
			if tmpl == 1 {
				ltp = 1 << 7
			}
			for x := range b.w {
				if even(x, y) && b.at(x, y) != ref.at(x-dx, y-dy) {
					same = 0
				}
			}
			e.bit(&cx[ltp], same^was)
			was = same
		}
		for x := range b.w {
			if was == 1 && even(x, y) {
				continue
			}
			type place struct {
				from *bitmap
				x, y int
			}
			rx, ry := x-dx, y-dy
			places := []place{{b, x - 1, y}, {b, x + 1, y - 1}, {b, x, y - 1}}
			if tmpl == 0 {
				places = append(places, place{b, x + at[0][0], y + at[0][1]}, place{ref, rx + 1, ry + 1}, place{ref, rx, ry + 1}, place{ref, rx - 1, ry + 1},
					place{ref, rx + 1, ry}, place{ref, rx, ry}, place{ref, rx - 1, ry}, place{ref, rx + 1, ry - 1}, place{ref, rx, ry - 1},
					place{ref, rx + at[1][0], ry + at[1][1]})
			} else {
				places = append(places, place{b, x - 1, y - 1}, place{ref, rx + 1, ry + 1}, place{ref, rx, ry + 1},
					place{ref, rx + 1, ry}, place{ref, rx, ry}, place{ref, rx - 1, ry}, place{ref, rx, ry - 1})
			}
			c := 0
			for i, p := range places {
				c |= int(p.from.at(p.x, p.y)) << i
			}
			e.bit(&cx[c], b.at(x, y))
		}
	}
}

// bitWriter writes bits, the highest of a byte first.
type bitWriter struct {
	b []byte
	n int // bits in use
}

func (w *bitWriter) bits(v uint64, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.n/8] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
}

func (w *bitWriter) code(s string) {
	for _, c := range s {
		w.bits(uint64(c-'0'), 1)
	}
}

func (w *bitWriter) align() { w.n = 8 * len(w.b) }

func (w *bitWriter) bytes(b []byte) {
	w.align()
	w.b = append(w.b, b...)
	w.align()
}

// integer writes v with the table t.
func (w *bitWriter) integer(t *huffTable, v int64) {
	code, k := uint64(0), 0
	for n := 1; n < len(t.count); n++ {
		code <<= 1
		for range t.count[n] {
			l := t.lines[k]
			k++
			in := false
			var more int64
			switch {
			case v == oob || l.kind == outOfBand:
				in = v == oob && l.kind == outOfBand
			case l.kind == below:
				more = l.low - v
				in = more >= 0
			default:
				more = v - l.low
				in = more >= 0 && more < 1<<l.bits
			}
			if in {
				w.bits(code, n)
				w.bits(uint64(more), l.bits)
				return
			}
			code++
		}
	}
	panic("no code")
}

// symbolCode writes the code of an ID.
func (w *bitWriter) symbolCode(t *huffTable, id int) { w.integer(t, int64(id)) }

func (w *bitWriter) run(codes []string, n int) {
	for n >= 64+2560 {
		w.code(codes[len(codes)-1])
		n -= 2560
	}
	if n >= 64 {
		w.code(codes[63+n/64])
	}
	w.code(codes[n%64])
}

// mmr writes b in group 4 coding.
func (w *bitWriter) mmr(b *bitmap) {
	runs := [2][]string{splitCodes(whiteRuns + " " + longRuns), splitCodes(blackRuns + " " + longRuns)}
	for y := range b.h {
		// next is the first change in line y to the right of x.
		next := func(x, y int, color uint8) int {
			for x = max(x, 0); x < b.w && b.at(x, y) == color; x++ {
			}
			return x
		}
		a0, color := -1, uint8(0)
		for a0 < b.w {
			a1 := next(a0, y, color)
			// b1: a change above, right of a0, to the other colour.
			b1 := a0 + 1
			for b1 < b.w && !(b.at(b1, y-1) != color && b.at(b1-1, y-1) == color) {
				b1++
			}
			b2 := next(b1, y-1, 1-color)
			switch d := a1 - b1; {
			case b2 < a1:
				w.code("0001")
				a0 = b2
			case d >= -3 && d <= 3:
				w.code([]string{"0000010", "000010", "010", "1", "011", "000011", "0000011"}[d+3])
				a0, color = a1, 1-color
			default:
				a2 := next(a1, y, 1-color)
				w.code("001")
				w.run(runs[color], a1-max(a0, 0))
				w.run(runs[1-color], a2-a1)
				a0 = a2
			}
		}
	}
}

// Codes for runs, T.4 tables 2 and 3: runs of 0 to 63, then of 64 to 1728 in
// steps of 64, and those from 1792 on, which both colours share.
const (
	whiteRuns = `00110101 000111 0111 1000 1011 1100 1110 1111 10011 10100 00111 01000 001000 000011 110100 110101
101010 101011 0100111 0001100 0001000 0010111 0000011 0000100 0101000 0101011 0010011 0100100 0011000 00000010 00000011 00011010
00011011 00010010 00010011 00010100 00010101 00010110 00010111 00101000 00101001 00101010 00101011 00101100 00101101 00000100 00000101 00001010
00001011 01010010 01010011 01010100 01010101 00100100 00100101 01011000 01011001 01011010 01011011 01001010 01001011 00110010 00110011 00110100
11011 10010 010111 0110111 00110110 00110111 01100100 01100101 01101000 01100111 011001100 011001101 011010010 011010011
011010100 011010101 011010110 011010111 011011000 011011001 011011010 011011011 010011000 010011001 010011010 011000 010011011`
	blackRuns = `0000110111 010 11 10 011 0011 0010 00011 000101 000100 0000100 0000101 0000111 00000100 00000111 000011000
0000010111 0000011000 0000001000 00001100111 00001101000 00001101100 00000110111 00000101000 00000010111 00000011000 000011001010 000011001011 000011001100 000011001101 000001101000 000001101001
000001101010 000001101011 000011010010 000011010011 000011010100 000011010101 000011010110 000011010111 000001101100 000001101101 000011011010 000011011011 000001010100 000001010101 000001010110 000001010111
000001100100 000001100101 000001010010 000001010011 000000100100 000000110111 000000111000 000000100111 000000101000 000001011000 000001011001 000000101011 000000101100 000001011010 000001100110 000001100111
0000001111 000011001000 000011001001 000001011011 000000110011 000000110100 000000110101 0000001101100 0000001101101 0000001001010 0000001001011 0000001001100 0000001001101 0000001110010
0000001110011 0000001110100 0000001110101 0000001110110 0000001110111 0000001010010 0000001010011 0000001010100 0000001010101 0000001011010 0000001011011 0000001100100 0000001100101`
	longRuns = `00000001000 00000001100 00000001101 000000010010 000000010011 000000010100 000000010101
000000010110 000000010111 000000011100 000000011101 000000011110 000000011111`
)

func splitCodes(s string) (out []string) {
	last := ""
	for _, c := range s + " " {
		if c == '0' || c == '1' {
			last += string(c)
		} else if last != "" {
			out, last = append(out, last), ""
		}
	}
	return out
}

// file puts segments together.
type file struct {
	b []byte
	n uint32
}

func u32[T int | int64](v T) []byte { return binary.BigEndian.AppendUint32(nil, uint32(v)) }

func (f *file) add(kind int, data []byte, refs ...uint32) uint32 {
	n := f.n
	f.n++
	f.b = append(f.b, u32(int64(n))...)
	f.b = append(f.b, byte(kind))
	if len(refs) > 4 {
		f.b = append(f.b, u32(7<<29|int64(len(refs)))...)
		f.b = append(f.b, make([]byte, (len(refs)+8)/8)...)
	} else {
		f.b = append(f.b, byte(len(refs)<<5))
	}
	for _, r := range refs {
		switch {
		case n <= 256:
			f.b = append(f.b, byte(r))
		case n <= 65536:
			f.b = append(f.b, byte(r>>8), byte(r))
		default:
			f.b = append(f.b, u32(int64(r))...)
		}
	}
	f.b = append(f.b, 1)
	f.b = append(f.b, u32(len(data))...)
	f.b = append(f.b, data...)
	return n
}

func (f *file) page(w, h int, flags byte) {
	d := append(u32(w), u32(h)...)
	f.add(segPage, append(append(d, make([]byte, 8)...), flags, 0, 0))
}

func regionInfo(w, h, x, y, op int) []byte {
	b := append(u32(w), u32(h)...)
	b = append(append(b, u32(x)...), u32(y)...)
	return append(b, byte(op))
}

func atBytes(at [][2]int) (b []byte) {
	for _, p := range at {
		b = append(b, byte(p[0]), byte(p[1]))
	}
	return b
}

func lenOf(n int) int { return bits.Len(uint(max(n, 1) - 1)) }
