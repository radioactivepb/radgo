package jbig2

import "math/bits"

// textContexts are the contexts of a text region, table 15. A symbol
// dictionary keeps one set for all of its aggregates.
type textContexts struct {
	dt, fs, ds, it, ri, rdw, rdh, rdx, rdy intContext

	id     []context
	refine []context
}

func newTextContexts(codeLen int) *textContexts {
	return &textContexts{id: make([]context, 1<<codeLen), refine: refineContexts()}
}

// The Huffman tables of a text region.
type textTables struct {
	fs, ds, dt, rdw, rdh, rdx, rdy, rsize *huffTable

	id *huffTable // nil: codeLen bits
}

// textRegion holds the parameters of a text region, table 9.
type textRegion struct {
	refine     bool
	w, h       int
	instances  int
	logStrips  int
	symbols    []*bitmap
	codeLen    int
	black      bool
	op         int
	transposed bool
	alone      bool // a segment: nothing follows its last instance
	corner     int  // 0 lower left, 1 upper left, 2 lower right, 3 upper right
	offset     int  // SBDSOFFSET
	template   int  // of refinements
	at         [][2]int

	// One of these is set.
	huff *bitReader
	tab  textTables
	a    *arithDecoder

	cx *textContexts
}

// codeLen is the number of bits to tell n symbols apart.
func codeLen(n int) int { return bits.Len(uint(max(n, 1) - 1)) }

func (t *textRegion) integer(cx *intContext, h *huffTable) (int, bool) {
	var v int64
	var ok bool
	if t.huff != nil {
		v, ok = h.integer(t.huff)
	} else {
		v, ok = t.a.integer(cx)
	}
	if v < -maxSide || v > maxSide {
		fail("a value is too large")
	}
	return int(v), ok
}

// must is integer where there is no out of band value.
func (t *textRegion) must(cx *intContext, h *huffTable) int {
	v, ok := t.integer(cx, h)
	if !ok {
		fail("a value is missing")
	}
	return v
}

// text decodes a text region. Of one that is cut short it gives the symbols
// before the end.
func (d *decoder) text(t *textRegion) (b *bitmap) {
	b = d.newBitmap(t.w, t.h)
	if t.black {
		b.fill()
	}
	defer func() {
		if t.a == nil || t.a.sure() {
			return
		}
		// What was read after the end makes no sense.
		if e := recover(); e != nil {
			f, ok := e.(failure)
			if !ok || f.kind != ErrFormat {
				panic(e)
			}
			d.note(f.what)
		}
	}()
	cx := t.cx
	place := func(v int) int {
		if v < -maxSide || v > maxSide {
			fail("a symbol lies too far away")
		}
		return v
	}
	strip := place(-t.must(&cx.dt, t.tab.dt) << t.logStrips)
	first, done := 0, 0
	for done < t.instances {
		d.spend(16)
		strip = place(strip + t.must(&cx.dt, t.tab.dt)<<t.logStrips)
		first = place(first + t.must(&cx.fs, t.tab.fs))
		s := first
		for n := 0; ; n++ {
			d.spend(64)
			if done == t.instances && t.alone {
				break // some coders leave out the end of the last strip
			}
			if t.a != nil && t.a.ended() {
				return b // what follows is noise
			}
			if n > 0 {
				ds, ok := t.integer(&cx.ds, t.tab.ds)
				if !ok {
					break
				}
				s = place(s + ds + t.offset)
			}
			if done == t.instances {
				fail("too many symbols")
			}
			done++
			at := strip
			if t.logStrips > 0 {
				if t.huff != nil {
					at += int(t.huff.bits(t.logStrips))
				} else {
					at += t.must(&cx.it, nil)
				}
			}
			sym, own := d.instance(t, cx)
			w, h := sym.w, sym.h
			left, upper := t.corner < 2, t.corner&1 == 1
			// The pen moves by the size of the symbol, before or after it is
			// set.
			size, after := w-1, left
			if t.transposed {
				size, after = h-1, upper
			}
			if !after {
				s = place(s + size)
			}
			x, y := s, at
			if t.transposed {
				x, y = at, s
			}
			if !left {
				x -= w - 1
			}
			if !upper {
				y -= h - 1
			}
			d.lay(b, sym, x, y, t.op)
			if own {
				d.drop(sym)
			}
			if after {
				s = place(s + size)
			}
		}
	}
	return b
}

// instance reads which symbol comes next, and how it differs; own is true for
// one that was made for this place.
func (d *decoder) instance(t *textRegion, cx *textContexts) (sym *bitmap, own bool) {
	id := 0
	switch {
	case t.huff == nil:
		id = t.a.id(cx.id, t.codeLen)
	case t.tab.id != nil:
		id = int(t.tab.id.line(t.huff).low)
	default:
		id = int(t.huff.bits(t.codeLen))
	}
	if id >= len(t.symbols) || t.symbols[id] == nil {
		fail("no such symbol")
	}
	sym = t.symbols[id]
	if !t.refine {
		return sym, false
	}
	if t.huff != nil {
		if t.huff.bits(1) == 0 {
			return sym, false
		}
	} else if t.must(&cx.ri, nil) == 0 {
		return sym, false
	}
	rdw, rdh := t.must(&cx.rdw, t.tab.rdw), t.must(&cx.rdh, t.tab.rdh)
	rdx, rdy := t.must(&cx.rdx, t.tab.rdx), t.must(&cx.rdy, t.tab.rdy)
	a := t.a
	if t.huff != nil {
		a = d.arith(t.huff.take(t.must(nil, t.tab.rsize)))
	}
	return d.refine(a, cx.refine, sym.w+rdw, sym.h+rdh, t.template, sym, rdw>>1+rdx, rdh>>1+rdy, t.at, false), true
}
