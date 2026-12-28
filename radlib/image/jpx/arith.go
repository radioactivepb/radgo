package jpx

// The arithmetic decoder of T.800 annex C. It is that of T.88 (image/jbig2),
// whose copy also tells apart the kinds of data that JBIG2 cuts short.

// A state of the probability estimator: its Qe value, the next states after
// the more and the less probable symbol, and whether the latter swaps them.
type qeState struct {
	qe         uint32
	nmps, nlps uint8
	swap       uint8
}

// Table C.2.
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

// mqState is the state of one context: its index in qeStates times 2, plus
// the more probable symbol.
type mqState uint8

type arithDecoder struct {
	b    []byte
	p    int
	c, a uint32
	ct   int
	past int // so many bytes were made up after the end
}

// newArith starts to decode b. Past its end there are only ones.
func newArith(b []byte) *arithDecoder {
	d := &arithDecoder{b: b}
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
			d.past++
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
func (d *arithDecoder) bit(cx *mqState) uint8 {
	s := &qeStates[*cx>>1]
	v := uint8(*cx & 1)
	d.a -= s.qe
	if d.c>>16 < s.qe { // the lower part
		if d.a < s.qe {
			*cx = mqState(s.nmps<<1 | v)
		} else {
			*cx = mqState(s.nlps<<1 | v ^ s.swap)
			v ^= 1
		}
		d.a = s.qe
	} else {
		d.c -= s.qe << 16
		if d.a&0x8000 != 0 {
			return v
		}
		if d.a < s.qe {
			*cx = mqState(s.nlps<<1 | v ^ s.swap)
			v ^= 1
		} else {
			*cx = mqState(s.nmps<<1 | v)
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
