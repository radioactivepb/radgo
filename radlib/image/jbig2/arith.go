package jbig2

// The arithmetic decoder of T.88 annex E, and the integer decoders of annex A
// on top of it.

// A state of the probability estimator: its Qe value, the next states after
// the more and the less probable symbol, and whether the latter swaps them.
type qeState struct {
	qe         uint32
	nmps, nlps uint8
	swap       uint8
}

// Table E.1.
var qeStates = [47]qeState{
	{0x5601, 1, 1, 1}, {0x3401, 2, 6, 0}, {0x1801, 3, 9, 0}, {0x0AC1, 4, 12, 0},
	{0x0521, 5, 29, 0}, {0x0221, 38, 33, 0}, {0x5601, 7, 6, 1}, {0x5401, 8, 14, 0},
	{0x4801, 9, 14, 0}, {0x3801, 10, 14, 0}, {0x3001, 11, 17, 0}, {0x2401, 12, 18, 0},
	{0x1C01, 13, 20, 0}, {0x1601, 29, 21, 0}, {0x5601, 15, 14, 1}, {0x5401, 16, 14, 0},
	{0x5101, 17, 15, 0}, {0x4801, 18, 16, 0}, {0x3801, 19, 17, 0}, {0x3401, 20, 18, 0},
	{0x3001, 21, 19, 0}, {0x2801, 22, 19, 0}, {0x2401, 23, 20, 0}, {0x2201, 24, 21, 0},
	{0x1C01, 25, 22, 0}, {0x1801, 26, 23, 0}, {0x1601, 27, 24, 0}, {0x1401, 28, 25, 0},
	{0x1201, 29, 26, 0}, {0x1101, 30, 27, 0}, {0x0AC1, 31, 28, 0}, {0x09C1, 32, 29, 0},
	{0x08A1, 33, 30, 0}, {0x0521, 34, 31, 0}, {0x0441, 35, 32, 0}, {0x02A1, 36, 33, 0},
	{0x0221, 37, 34, 0}, {0x0141, 38, 35, 0}, {0x0111, 39, 36, 0}, {0x0085, 40, 37, 0},
	{0x0049, 41, 38, 0}, {0x0025, 42, 39, 0}, {0x0015, 43, 40, 0}, {0x0009, 44, 41, 0},
	{0x0005, 45, 42, 0}, {0x0001, 45, 43, 0}, {0x5601, 46, 46, 0},
}

// context is the state of one context: its index in qeStates times 2, plus
// the more probable symbol.
type context uint8

type arithDecoder struct {
	b    []byte
	p    int
	c, a uint32
	ct   int

	past int    // bytes made up after the end
	most int    // so many are too many
	cut  func() // called once there are
}

// maxPast is how many bytes may be made up after the end. A coder writes all
// that count, but for a few at the very end that would be ones; the decoder
// reads two or three ahead.
const maxPast = 8

// shortPast is maxPast for data of which some is missing. That may be no more
// than the mark at its end, after which up to two bytes are made up.
const shortPast = 3

// lookAhead is how many of them are read before a pixel rests on them.
const lookAhead = 2

// sure reports whether no pixel decoded so far rests on made up bytes, and
// ended whether the data ended too early: the pixels that do are noise then.
func (d *arithDecoder) sure() bool  { return d.past < lookAhead }
func (d *arithDecoder) ended() bool { return d.past >= d.most }

// arith starts to decode b, and notes a fault if b ends much too early.
func (d *decoder) arith(b []byte) *arithDecoder {
	a := newArith(b)
	if d.short {
		a.most = shortPast
	}
	a.cut = func() { d.note("the data of a region ends too early") }
	return a
}

// newArith starts to decode b. Past its end there are only ones.
func newArith(b []byte) *arithDecoder {
	d := &arithDecoder{b: b, most: maxPast}
	d.c = uint32(d.byteAt(0)) << 16
	d.byteIn()
	d.c <<= 7
	d.ct -= 7
	d.a = 0x8000
	return d
}

func (d *arithDecoder) byteAt(i int) byte {
	if i < len(d.b) {
		return d.b[i]
	}
	return 0xFF
}

func (d *arithDecoder) byteIn() {
	if d.byteAt(d.p) == 0xFF {
		if next := d.byteAt(d.p + 1); next > 0x8F {
			d.c += 0xFF00
			d.ct = 8
			if d.past++; d.past == d.most && d.cut != nil {
				d.cut()
			}
		} else {
			d.p++
			d.c += uint32(next) << 9
			d.ct = 7
		}
		return
	}
	d.p++
	d.c += uint32(d.byteAt(d.p)) << 8
	d.ct = 8
}

// bit decodes one bit with the context cx.
func (d *arithDecoder) bit(cx *context) uint8 {
	s := &qeStates[*cx>>1]
	v := uint8(*cx & 1)
	d.a -= s.qe
	if d.c>>16 < s.qe { // the lower part
		if d.a < s.qe {
			*cx = context(s.nmps<<1 | v)
		} else {
			*cx = context(s.nlps<<1 | v ^ s.swap)
			v ^= 1
		}
		d.a = s.qe
	} else {
		d.c -= s.qe << 16
		if d.a&0x8000 != 0 {
			return v
		}
		if d.a < s.qe {
			*cx = context(s.nlps<<1 | v ^ s.swap)
			v ^= 1
		} else {
			*cx = context(s.nmps<<1 | v)
		}
	}
	for {
		if d.ct == 0 {
			d.byteIn()
		}
		d.a <<= 1
		d.c <<= 1
		d.ct--
		if d.a&0x8000 != 0 {
			return v
		}
	}
}

// intContext holds the contexts of one integer decoding procedure.
type intContext [512]context

// The ranges of table A.1: how many bits follow, and what is added to them.
var intRanges = [6]struct {
	bits int
	add  int64
}{{2, 0}, {4, 4}, {6, 20}, {8, 84}, {12, 340}, {32, 4436}}

// integer decodes an integer; ok is false for the out of band value.
func (d *arithDecoder) integer(cx *intContext) (v int64, ok bool) {
	prev := 1
	next := func() int64 {
		b := int(d.bit(&cx[prev]))
		if prev < 256 {
			prev = prev<<1 | b
		} else {
			prev = (prev<<1|b)&511 | 256
		}
		return int64(b)
	}
	neg := next() == 1
	r := 0
	for r < len(intRanges)-1 && next() == 1 {
		r++
	}
	for range intRanges[r].bits {
		v = v<<1 | next()
	}
	v += intRanges[r].add
	if neg {
		return -v, v != 0
	}
	return v, true
}

// id decodes a symbol ID of n bits; cx has 1<<n contexts.
func (d *arithDecoder) id(cx []context, n int) int {
	prev := 1
	for range n {
		prev = prev<<1 | int(d.bit(&cx[prev]))
	}
	return prev - 1<<n
}
