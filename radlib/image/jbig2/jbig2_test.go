package jbig2

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
)

// The picture of these tests: 199 x 143 pixels with lines, a dashed ring,
// marks of 9 x 11 pixels in rows and some dirt, or the marks only.
const testW, testH = 199, 143

// decode returns the pixels of a page of w x h.
func decode(data, globals []byte, w, h int) ([]uint8, error) {
	m, err := Decode(data, &Options{Globals: globals, Width: w, Height: h})
	if m == nil {
		return nil, err
	}
	if m.Rect != image.Rect(0, 0, w, h) || m.Stride != w || m.ColorIndexAt(0, 0) != m.Pix[0] {
		panic("a wrong image")
	}
	return m.Pix, err
}

func newTestBitmap(w, h int) *bitmap { return &bitmap{w, h, make([]uint8, w*h)} }

func set(b *bitmap, x, y int) {
	if x >= 0 && y >= 0 && x < b.w && y < b.h {
		b.pix[y*b.w+x] = 1
	}
}

// marks are symbols of several sizes.
func marks() (out []*bitmap) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 11 {
		b := newTestBitmap(7+i%4, 9+i%3)
		for y := range b.h {
			for x := range b.w {
				if x == i%3 || y == b.h-1-i%5 || (x+y)%7 == i%7 || r.IntN(9) == 0 {
					set(b, x, y)
				}
			}
		}
		out = append(out, b)
	}
	return out
}

func testPicture() *bitmap {
	b := newTestBitmap(testW, testH)
	r := rand.New(rand.NewPCG(3, 4))
	for x := 5; x < testW-6; x++ {
		set(b, x, 6)
		set(b, x, 7)
		set(b, x, testH-9)
	}
	for y := 6; y < testH-8; y++ {
		set(b, 5, y)
		set(b, testW-7, y)
		set(b, 40+y/2, y)
	}
	for y := range testH {
		for x := range testW {
			if d := (x-140)*(x-140) + (y-80)*(y-80); d > 900 && d < 1030 && (x+y)%16 < 12 {
				set(b, x, y)
			}
		}
	}
	for range 60 {
		set(b, r.IntN(testW), r.IntN(testH))
	}
	for x := 90; x < 120; x++ { // to the right edge below
		set(b, x, 20)
	}
	for x := 150; x < testW; x++ {
		set(b, x, 30)
	}
	return b
}

type sample struct {
	name string
	data []byte
	want *bitmap
}

func defaultAT(tmpl int) [][2]int { return templates[tmpl].at }

func genericSegment(b *bitmap, x, y, op, tmpl int, at [][2]int, typical bool) []byte {
	e := newEncoder()
	e.generic(genericContexts(), b, tmpl, at, typical, nil)
	flags := byte(tmpl << 1)
	if typical {
		flags |= 8
	}
	d := append(regionInfo(b.w, b.h, x, y, op), flags)
	return append(append(d, atBytes(at)...), e.flush()...)
}

func onePage(name string, want *bitmap, add func(f *file)) sample {
	f := &file{}
	f.page(want.w, want.h, 0)
	add(f)
	return sample{name, f.b, want}
}

func genericSamples() (out []sample) {
	pic := testPicture()
	for tmpl := range 4 {
		for _, typical := range []bool{false, true} {
			out = append(out, onePage(fmt.Sprintf("generic %d %v", tmpl, typical), pic, func(f *file) {
				f.add(38, genericSegment(pic, 0, 0, opOr, tmpl, defaultAT(tmpl), typical))
			}))
		}
		at := append([][2]int{{-6, 0}, {4, -3}, {-9, -2}, {-3, -5}}[:0:0], [][2]int{{-6, 0}, {4, -3}, {-9, -2}, {-3, -5}}[:len(defaultAT(tmpl))]...)
		out = append(out, onePage(fmt.Sprintf("generic %d moved", tmpl), pic, func(f *file) {
			f.add(38, genericSegment(pic, 0, 0, opOr, tmpl, at, true))
		}))
	}
	out = append(out, onePage("mmr", pic, func(f *file) {
		w := &bitWriter{}
		w.mmr(pic)
		f.add(38, append(append(regionInfo(testW, testH, 0, 0, opOr), 1), w.b...))
	}))

	// Regions laid over each other in every way, one of them half outside.
	for op := range 5 {
		want := newTestBitmap(testW, testH)
		copy(want.pix, pic.pix)
		over := testPicture()
		for y := range testH {
			for x := range testW {
				if x < 30 || y < 20 {
					continue
				}
				p, q := &want.pix[y*testW+x], over.at(x-30, y-20)
				*p = [5]uint8{*p | q, *p & q, *p ^ q, 1 ^ *p ^ q, q}[op]
			}
		}
		out = append(out, onePage(fmt.Sprintf("laid over %d", op), want, func(f *file) {
			f.add(39, genericSegment(pic, 0, 0, opOr, 0, defaultAT(0), false))
			f.add(39, genericSegment(over, 30, 20, op, 2, defaultAT(2), false))
		}))
	}
	return out
}

// near is b with some pixels changed.
func near(b *bitmap, seed uint64) *bitmap {
	r := rand.New(rand.NewPCG(seed, 1))
	out := newTestBitmap(b.w, b.h)
	copy(out.pix, b.pix)
	for range len(b.pix)/25 + 1 {
		out.pix[r.IntN(len(out.pix))] ^= 1
	}
	return out
}

func refineSamples() (out []sample) {
	pic := testPicture()
	want := near(pic, 5)
	for tmpl := range 2 {
		for _, typical := range []bool{false, true} {
			at := [][2]int{{-1, -1}, {-1, -1}}
			if typical {
				at = [][2]int{{-3, -1}, {2, 1}}
			}
			flags := byte(tmpl)
			if typical {
				flags |= 2
			}
			head := append(regionInfo(testW, testH, 0, 0, opReplace), flags)
			if tmpl == 0 {
				head = append(head, atBytes(at)...)
			}
			e := newEncoder()
			e.refine(refineContexts(), want, pic, 0, 0, tmpl, at, typical)
			data := append(head, e.flush()...)
			out = append(out, onePage(fmt.Sprintf("refinement %d %v", tmpl, typical), want, func(f *file) {
				k := f.add(36, genericSegment(pic, 0, 0, opOr, 0, defaultAT(0), false))
				f.add(42, data, k)
			}), onePage(fmt.Sprintf("refinement of the page %d %v", tmpl, typical), want, func(f *file) {
				f.add(38, genericSegment(pic, 0, 0, opOr, 0, defaultAT(0), false))
				f.add(42, data)
			}))
		}
	}
	return out
}

// instance is a symbol on a text region: where its corner is, along the line
// and across.
type instance struct {
	id, s, t int
	refined  *bitmap // nil: as it is
	dx, dy   int
}

type textCase struct {
	name       string
	logStrips  int
	corner     int
	transposed bool
	offset     int
	refine     bool
	rtmpl      int
	huff       bool
	choice     int // of the Huffman tables
	symHuff    int // the symbols: 0 arithmetic, 1 Huffman with MMR, 2 without
	symRefine  bool
	kept       bool // the second dictionary goes on with the contexts of the first
}

var textCases = []textCase{
	{name: "text"},
	{name: "text with kept contexts", kept: true, corner: 1},
	{name: "text strips", logStrips: 2, corner: 1, offset: 3},
	{name: "text right", logStrips: 1, corner: 2, offset: -4},
	{name: "text upper right", corner: 3},
	{name: "text down", transposed: true, corner: 1, logStrips: 3},
	{name: "text down lower left", transposed: true, corner: 0},
	{name: "text down lower right", transposed: true, corner: 2, logStrips: 1},
	{name: "text down upper right", transposed: true, corner: 3},
	{name: "text refined", refine: true, corner: 1},
	{name: "text refined 1", refine: true, rtmpl: 1, logStrips: 1},
	{name: "text of refined symbols", symRefine: true, corner: 1},
	{name: "huffman", huff: true, symHuff: 1, corner: 1},
	{name: "huffman plain", huff: true, symHuff: 2, logStrips: 2, choice: 1},
	{name: "huffman refined", huff: true, symHuff: 1, refine: true, choice: 1, corner: 1},
	{name: "huffman refined 1", huff: true, symHuff: 2, refine: true, rtmpl: 1, logStrips: 1, corner: 3},
	{name: "huffman symbols, arithmetic text", symHuff: 1, corner: 1},
}

// size is the size of symbol i along the line, and across it.
func (c *textCase) advance(b *bitmap) int {
	if c.transposed {
		return b.h - 1
	}
	return b.w - 1
}

func textSample(c textCase) sample {
	syms := marks()
	r := rand.New(rand.NewPCG(7, 9))
	want := newTestBitmap(testW, testH)
	rat := [][2]int{{-2, -1}, {1, 1}}

	// Lines of symbols: strips, each with instances along s.
	along, across := testW, testH
	if c.transposed {
		along, across = across, along
	}
	strips := 1 << c.logStrips
	type line struct {
		t    int
		syms []instance
	}
	var lines []line
	n := 0
	for t := 20 / strips * strips; t+20 < across; t += 24 / strips * strips {
		l := line{t: t}
		for s := 4 + r.IntN(9); s+14 < along; {
			in := instance{id: r.IntN(len(syms)), t: r.IntN(strips)}
			b := syms[in.id]
			if c.refine && r.IntN(3) > 0 {
				ref := b
				b = newTestBitmap(ref.w+r.IntN(3)-1, ref.h+r.IntN(3)-1)
				in.dx, in.dy = r.IntN(3)-1, r.IntN(3)-1
				for y := range b.h {
					for x := range b.w {
						if ref.at(x-in.dx, y-in.dy) == 1 != (r.IntN(20) == 0) {
							set(b, x, y)
						}
					}
				}
				in.refined = b
			}
			in.s = s // of its corner on the side the line starts
			x, y := s, t+in.t
			if c.transposed {
				x, y = y, x
			}
			// The other corners lie on the far side of the symbol.
			if c.corner >= 2 && c.transposed {
				x -= b.w - 1
			}
			if c.corner&1 == 0 && !c.transposed {
				y -= b.h - 1
			}
			for j := range b.h {
				for i := range b.w {
					if b.at(i, j) == 1 {
						set(want, x+i, y+j)
					}
				}
			}
			l.syms = append(l.syms, in)
			n++
			s += c.advance(b) + 1 + r.IntN(12)
		}
		lines = append(lines, l)
	}

	return onePage(c.name, want, func(f *file) {
		dict := c.dict(f, syms, rat)
		flags := c.logStrips<<2 | c.corner<<4 | (c.offset&31)<<10 | c.rtmpl<<15
		if c.huff {
			flags |= 1
		}
		if c.refine {
			flags |= 2
		}
		if c.transposed {
			flags |= 64
		}
		d := append(regionInfo(testW, testH, 0, 0, opOr), byte(flags>>8), byte(flags))
		tab := textTables{fs: standard(6 + c.choice), ds: standard(8 + 2*c.choice), dt: standard(11 + 2*c.choice), rdw: standard(14 + c.choice),
			rdh: standard(14 + c.choice), rdx: standard(15), rdy: standard(15), rsize: standard(1)}
		if c.huff {
			k := c.choice
			d = binary.BigEndian.AppendUint16(d, uint16(k|2*k<<2|2*k<<4|k<<6|k<<8|1<<10|1<<12))
		}
		if c.refine && c.rtmpl == 0 {
			d = append(d, atBytes(rat)...)
		}
		d = append(d, u32(n)...)

		e, w := newEncoder(), &bitWriter{}
		codeLen := lenOf(len(syms))
		cx := newTextContexts(codeLen)
		put := func(cx *intContext, t *huffTable, v int) {
			if c.huff {
				w.integer(t, int64(v))
			} else {
				e.integer(cx, int64(v))
			}
		}
		if c.huff { // the codes of the symbols: lengths 3 and 4, and 5
			lengths := []int{3, 3, 3, 3, 3, 4, 4, 5, 5, 5, 4}
			for i := range 35 { // codes for the lengths 3, 4, 5, all of 2 bits, and the repeat
				switch i {
				case 3, 4, 5, 32:
					w.bits(2, 4)
				default:
					w.bits(0, 4)
				}
			}
			code := map[int]uint64{3: 0, 4: 1, 5: 2, 32: 3}
			w.bits(code[3], 2)
			w.bits(code[32], 2)
			w.bits(4-3, 2) // four times more
			for _, l := range lengths[5:] {
				w.bits(code[l], 2)
			}
			w.align()
			var hl []huffLine
			for i, l := range lengths {
				hl = append(hl, huffLine{l, 0, int64(i), inRange})
			}
			tab.id = newHuffTable(hl)
		}
		strip := -8 * strips
		put(&cx.dt, tab.dt, 8)
		first := 0
		for _, l := range lines {
			put(&cx.dt, tab.dt, (l.t-strip)/strips)
			strip = l.t
			pen := 0
			for i, in := range l.syms {
				b := syms[in.id]
				if in.refined != nil {
					b = in.refined
				}
				if i == 0 {
					put(&cx.fs, tab.fs, in.s-first)
					first = in.s
				} else {
					put(&cx.ds, tab.ds, in.s-pen-c.offset)
				}
				if strips > 1 {
					if c.huff {
						w.bits(uint64(in.t), c.logStrips)
					} else {
						e.integer(&cx.it, int64(in.t))
					}
				}
				if c.huff {
					w.symbolCode(tab.id, in.id)
				} else {
					e.id(cx.id, codeLen, in.id)
				}
				pen = in.s + c.advance(b)
				if !c.refine {
					continue
				}
				ri := b2i(in.refined != nil)
				if c.huff {
					w.bits(uint64(ri), 1)
				} else {
					e.integer(&cx.ri, int64(ri))
				}
				if ri == 0 {
					continue
				}
				ref := syms[in.id]
				dw, dh := b.w-ref.w, b.h-ref.h
				put(&cx.rdw, tab.rdw, dw)
				put(&cx.rdh, tab.rdh, dh)
				put(&cx.rdx, tab.rdx, in.dx-dw>>1)
				put(&cx.rdy, tab.rdy, in.dy-dh>>1)
				re := e
				if c.huff {
					re = newEncoder()
				}
				re.refine(cx.refine, b, ref, in.dx, in.dy, c.rtmpl, rat, false)
				if c.huff {
					data := re.flush()
					w.integer(tab.rsize, int64(len(data)))
					w.bytes(data)
				}
			}
			put(&cx.ds, tab.ds, oob)
		}
		if c.huff {
			d = append(d, w.b...)
		} else {
			d = append(d, e.flush()...)
		}
		f.add(6, d, dict...)
	})
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// dict writes the symbols, in classes of their height.
func (c *textCase) dict(f *file, syms []*bitmap, rat [][2]int) []uint32 {
	if !c.symRefine && c.symHuff == 0 {
		// Two dictionaries.
		cx := genericContexts()
		if c.kept {
			k := f.add(0, arithDict(syms[:4], 2, 1<<9, 0, cx))
			return []uint32{k, f.add(0, arithDict(syms[4:], 2, 1<<8, 4, cx), k)}
		}
		return []uint32{f.add(0, arithDict(syms[:4], 0, 0, 0, cx)), f.add(0, arithDict(syms[4:], 2, 0, 0, genericContexts()))}
	}
	if c.symRefine {
		// The symbols of a first dictionary, changed: some from one, and
		// one put together from two.
		var olds []*bitmap
		for i, b := range syms {
			olds = append(olds, near(b, uint64(20+i)))
		}
		k := f.add(0, arithDict(olds, 1, 0, 0, genericContexts()))
		return []uint32{f.add(0, refinedDict(olds, syms, rat), k)}
	}
	w := &bitWriter{}
	h := 0
	for i := 0; i < len(syms); {
		w.integer(standard(5), int64(syms[i].h-h))
		h = syms[i].h
		width, total, j := 0, 0, i
		for ; j < len(syms) && syms[j].h == h; j++ {
			w.integer(standard(3), int64(syms[j].w-width))
			width = syms[j].w
			total += width
		}
		w.integer(standard(3), oob)
		row := newTestBitmap(total, h)
		x := 0
		for ; i < j; i++ {
			for y := range h {
				copy(row.row(y)[x:], syms[i].row(y))
			}
			x += syms[i].w
		}
		if c.symHuff == 1 {
			m := &bitWriter{}
			m.mmr(row)
			w.integer(standard(1), int64(len(m.b)))
			w.bytes(m.b)
		} else {
			w.integer(standard(1), 0)
			w.align()
			for y := range h {
				for _, v := range row.row(y) {
					w.bits(uint64(v), 1)
				}
				w.align()
			}
		}
	}
	w.integer(standard(1), 0)
	w.integer(standard(1), int64(len(syms)))
	d := []byte{0, 1 | 1<<2 | 1<<4}
	d = append(append(d, u32(len(syms))...), u32(len(syms))...)
	return []uint32{f.add(0, append(d, w.b...))}
}

// arithDict is a dictionary of syms, a class of height for each. It exports
// them, and not the old ones it refers to.
func arithDict(syms []*bitmap, tmpl, flags, olds int, cx []context) []byte {
	e := newEncoder()
	var dh, dw, ex intContext
	h := 0
	for _, b := range syms {
		e.integer(&dh, int64(b.h-h))
		h = b.h
		e.integer(&dw, int64(b.w))
		e.generic(cx, b, tmpl, defaultAT(tmpl), false, nil)
		e.integer(&dw, oob)
	}
	e.integer(&ex, int64(olds))
	e.integer(&ex, int64(len(syms)))
	d := append([]byte{byte(tmpl<<2 | flags>>8), 0}, atBytes(defaultAT(tmpl))...)
	d = append(append(d, u32(len(syms))...), u32(len(syms))...)
	return append(d, e.flush()...)
}

// refinedDict makes syms from olds, and exports only them.
func refinedDict(olds, syms []*bitmap, rat [][2]int) []byte {
	e := newEncoder()
	var dh, dw, ai, ex intContext
	n := lenOf(len(olds) + len(syms))
	cx := newTextContexts(n)
	h := 0
	for i, b := range syms {
		e.integer(&dh, int64(b.h-h))
		h = b.h
		e.integer(&dw, int64(b.w))
		if i%3 != 2 {
			e.integer(&ai, 1)
			e.id(cx.id, n, i)
			e.integer(&cx.rdx, 1)
			e.integer(&cx.rdy, -1)
			e.refine(cx.refine, b, olds[i], 1, -1, 0, rat, false)
			e.integer(&dw, oob)
			continue
		}
		// Two: the old one refined to all of the new one, and an old one
		// put over it that is all covered. Its first is a part of b.
		e.integer(&ai, 2)
		e.integer(&cx.dt, 0)
		e.integer(&cx.dt, 0)
		e.integer(&cx.fs, 0)
		e.id(cx.id, n, i)
		e.integer(&cx.ri, 1)
		for _, v := range []*intContext{&cx.rdw, &cx.rdh, &cx.rdx, &cx.rdy} {
			e.integer(v, 0)
		}
		e.refine(cx.refine, b, olds[i], 0, 0, 0, rat, false)
		e.integer(&cx.ds, int64(-(b.w - 1))) // back to the start
		e.id(cx.id, n, len(olds)+i-1)        // a new one, refined to the same
		e.integer(&cx.ri, 1)
		p := syms[i-1]
		dw2, dh2 := b.w-p.w, b.h-p.h
		e.integer(&cx.rdw, int64(dw2))
		e.integer(&cx.rdh, int64(dh2))
		e.integer(&cx.rdx, 0)
		e.integer(&cx.rdy, 0)
		e.refine(cx.refine, b, p, dw2>>1, dh2>>1, 0, rat, false)
		e.integer(&cx.ds, oob)
		e.integer(&dw, oob)
	}
	e.integer(&ex, int64(len(olds)))
	e.integer(&ex, int64(len(syms)))
	d := append([]byte{0, 2}, atBytes(defaultAT(0))...)
	d = append(d, atBytes(rat)...)
	d = append(append(d, u32(len(syms))...), u32(len(syms))...)
	return append(d, e.flush()...)
}

// halftoneSamples lay patterns of 4 x 4 pixels on a slanted grid.
func halftoneSamples() (out []sample) {
	const grays, pw, ph = 17, 4, 5
	var pats []*bitmap
	all := newTestBitmap(grays*pw, ph)
	for g := range grays {
		p := newTestBitmap(pw, ph)
		for i := range g {
			k := i * 7 % (pw * ph)
			set(p, k%pw, k/pw)
			set(all, g*pw+k%pw, k/pw)
		}
		pats = append(pats, p)
	}
	const gw, gh = 50, 30
	const gx, gy, rx, ry = 3 << 8, 20 << 8, 1000, 130
	for _, c := range []struct {
		name string
		tmpl int
		mmr  bool
		skip bool
	}{{"halftone", 0, false, false}, {"halftone 1 skip", 1, false, true}, {"halftone 2", 2, false, false}, {"halftone 3 skip", 3, false, true}, {"halftone mmr", 0, true, false}} {
		want := newTestBitmap(testW, testH)
		values := make([]int, gw*gh)
		skip := newTestBitmap(gw, gh)
		for m := range gh {
			for n := range gw {
				x, y := (gx+m*ry+n*rx)>>8, (gy+m*rx-n*ry)>>8
				v := (m*m/9 + n) % grays
				if x+pw <= 0 || x >= testW || y+ph <= 0 || y >= testH {
					set(skip, n, m)
					if c.skip {
						v = 0
					}
				}
				values[m*gw+n] = v
				for j := range ph {
					for i := range pw {
						if pats[v].at(i, j) == 1 {
							set(want, x+i, y+j)
						}
					}
				}
			}
		}
		if !c.skip {
			skip = nil
		}
		out = append(out, onePage(c.name, want, func(f *file) {
			flags := byte(c.tmpl << 1)
			if c.mmr {
				flags = 1
			}
			d := append([]byte{flags, pw, ph}, u32(grays-1)...)
			w := &bitWriter{}
			at := append([][2]int{{-pw, 0}}, defaultAT(0)[1:]...)[:len(defaultAT(c.tmpl))]
			if c.mmr {
				w.mmr(all)
			} else {
				e := newEncoder()
				e.generic(genericContexts(), all, c.tmpl, at, false, nil)
				w.b = e.flush()
			}
			k := f.add(16, append(d, w.b...))

			if c.skip {
				flags |= 8
			}
			d = append(regionInfo(testW, testH, 0, 0, opOr), flags)
			for _, v := range []int{gw, gh, gx, gy} {
				d = append(d, u32(v)...)
			}
			d = append(d, rx>>8, rx&255, ry>>8, ry&255)
			at = append([][2]int{{3, -1}}, defaultAT(0)[1:]...)[:len(defaultAT(c.tmpl))]
			if c.tmpl > 1 {
				at[0][0] = 2
			}
			e, cx := newEncoder(), genericContexts()
			w = &bitWriter{}
			for j := lenOf(grays) - 1; j >= 0; j-- {
				plane := newTestBitmap(gw, gh)
				for i, v := range values {
					plane.pix[i] = uint8((v>>j ^ v>>(j+1)) & 1)
				}
				if c.mmr {
					w.mmr(plane)
					w.bits(0x001001, 24)
					w.align()
				} else {
					e.generic(cx, plane, c.tmpl, at, false, skip)
				}
			}
			if !c.mmr {
				w.b = e.flush()
			}
			f.add(22, append(d, w.b...), k)
		}))
	}
	return out
}

func samples() []sample {
	out := append(genericSamples(), refineSamples()...)
	for _, c := range textCases {
		out = append(out, textSample(c))
	}
	return append(out, halftoneSamples()...)
}

// The samples cover every kind of segment. PDFium 5.15 (pypdfium2) reads all of
// them as the same pictures, and so does poppler but for its handling of typical
// refinement, MMR and some halftones (2026-12-25); set JBIG2_SAMPLES to a folder
// to try others.
func TestDecode(t *testing.T) {
	for _, s := range samples() {
		if dir := os.Getenv("JBIG2_SAMPLES"); dir != "" { // for a look at them with other programs
			writeSample(t, dir, s)
		}
		pix, err := decode(s.data, nil, s.want.w, s.want.h)
		if err != nil {
			t.Errorf("%s: %v", s.name, err)
		} else if !bytes.Equal(pix, s.want.pix) {
			n := 0
			for i, v := range pix {
				n += int(v ^ s.want.pix[i])
			}
			t.Errorf("%s: %d pixels differ", s.name, n)
		}
	}
}

func writeSample(t *testing.T, dir string, s sample) {
	t.Helper()
	pbm := &bitWriter{b: fmt.Appendf(nil, "P4\n%d %d\n", s.want.w, s.want.h)}
	pbm.align()
	for y := range s.want.h {
		for _, v := range s.want.row(y) {
			pbm.bits(uint64(v), 1)
		}
		pbm.align()
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	var offs []int
	obj := func(format string, a ...any) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n", len(offs))
		fmt.Fprintf(&b, format, a...)
		b.WriteString("\nendobj\n")
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj("<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Contents 5 0 R /Resources << /XObject << /I 4 0 R >> >> >>", s.want.w, s.want.h)
	obj("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /JBIG2Decode /Length %d >>\nstream\n%s\nendstream", s.want.w, s.want.h, len(s.data), s.data)
	c := fmt.Sprintf("q %d 0 0 %d 0 0 cm /I Do Q", s.want.w, s.want.h)
	obj("<< /Length %d >>\nstream\n%s\nendstream", len(c), c)
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, x)
	for ext, data := range map[string][]byte{".pdf": b.Bytes(), ".pbm": pbm.b} {
		if err := os.WriteFile(dir+"/"+string(bytes.ReplaceAll([]byte(s.name), []byte(" "), []byte("_")))+ext, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// What the pictures share stands in the globals. A page may not say how high
// it is, and a generic region not how long.
func TestDecodeParts(t *testing.T) {
	s := textSample(textCases[0])
	pageLen := 11 + 19
	f := &file{}
	f.page(testW, -1, 0)
	if len(f.b) != pageLen {
		t.Fatal(len(f.b))
	}
	// The dictionaries first, then the page and the text.
	seg := readSegments(s.data)
	at := pageLen
	for _, q := range seg[1:3] {
		at += 11 + len(q.data)
	}
	pix, err := decode(append(f.b, s.data[at:]...), s.data[pageLen:at], testW, testH)
	if err != nil || !bytes.Equal(pix, s.want.pix) {
		t.Errorf("with globals: %v", err)
	}

	pic := testPicture()
	f = &file{}
	f.page(testW, testH, 0)
	f.add(38, genericSegment(pic, 0, 0, opOr, 0, defaultAT(0), false))
	copy(f.b[pageLen+7:], []byte{255, 255, 255, 255})
	f.b = append(f.b, u32(testH)...)
	f.add(segEndOfPage, nil)
	if pix, err = decode(f.b, nil, testW, testH); err != nil || !bytes.Equal(pix, pic.pix) {
		t.Errorf("without a length: %v", err)
	}

	// Larger than the image, and smaller.
	if pix, err = decode(f.b, nil, 50, 60); err != nil || len(pix) != 50*60 || pix[6*50+20] != 1 {
		t.Errorf("a page larger than the image: %v", err)
	}
	if pix, err = decode(f.b, nil, 300, 200); err != nil || len(pix) != 300*200 || pix[6*300+20] != 1 || pix[6*300+250] != 0 {
		t.Errorf("a page smaller than the image: %v", err)
	}
}

// What came before a fault is given with the error.
func TestDecodeFault(t *testing.T) {
	pic := testPicture()
	s := onePage("", pic, func(f *file) {
		f.add(38, genericSegment(pic, 0, 0, opOr, 0, defaultAT(0), false))
		f.add(6, regionInfo(10, 10, 0, 0, opOr))
	})
	pix, err := decode(s.data, nil, testW, testH)
	if !errors.Is(err, ErrFormat) || !bytes.Equal(pix, pic.pix) {
		t.Error(err)
	}
	for name, b := range map[string][]byte{"nothing": nil, "no page": s.data[30:]} {
		if pix, err := decode(b, nil, testW, testH); !errors.Is(err, ErrFormat) || pix != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if m, err := Decode(s.data, &Options{MaxPixels: testW*testH - 1}); !errors.Is(err, ErrTooLarge) || m != nil {
		t.Errorf("over MaxPixels: %v", err)
	}
	if _, err := Decode(s.data, &Options{Width: -1}); !errors.Is(err, ErrFormat) {
		t.Errorf("a negative width: %v", err)
	}
}

// Table B.1 as a file would hold it.
func TestReadTable(t *testing.T) {
	w := &bitWriter{}
	w.bits(2<<1|4<<4, 8) // 3 bits for the prefixes, 5 for the ranges
	w.bits(0, 32)
	w.bits(65808, 32)
	for _, l := range [][2]uint64{{1, 4}, {2, 8}, {3, 16}} {
		w.bits(l[0], 3)
		w.bits(l[1], 5)
	}
	w.bits(0, 3)
	w.bits(3, 3)
	got, want := readTable(w.b), standard(1)
	if !slices.Equal(got.lines, want.lines) || got.count != want.count {
		t.Errorf("%v, want %v", got, want)
	}
}

// Every standard table has a code for each string of bits.
func TestStandardTablesAreFull(t *testing.T) {
	for i, h := range standardTables() {
		sum := int64(0)
		for n, k := range h.count {
			sum += int64(k) << (32 - n)
		}
		if sum != 1<<32 {
			t.Errorf("table B.%d is wrong: %x", i+1, sum)
		}
	}
}

// The MMR coding of the tests is, byte for byte, what libtiff makes of the same
// picture as fax group 4, so the decoder reads that of others too.
func TestMMRIsGroup4(t *testing.T) {
	w := &bitWriter{}
	w.mmr(testPicture())
	w.bits(0x001001, 24)
	if got := fmt.Sprintf("%x", sha256.Sum256(w.b)); got != "5521da8d8767c82d007d4e7d4c04307a25a214a94c94c4da56b9bcc34d23a627" {
		t.Error("not as libtiff codes it")
	}
}

// known reports whether err is nil or one of the errors that Decode has.
func known(err error) bool {
	return err == nil || errors.Is(err, ErrFormat) || errors.Is(err, ErrTooLarge) || errors.Is(err, ErrUnsupported)
}

// The page says how large it is, or its last stripe how high.
func TestPageSize(t *testing.T) {
	pic := testPicture()
	for _, h := range []int{testH, -1} {
		f := &file{}
		f.page(testW, h, 0)
		f.add(38, genericSegment(pic, 0, 0, opOr, 0, defaultAT(0), false))
		if h < 0 {
			f.add(segStripe, u32(70))
			f.add(segStripe, u32(testH-1))
		}
		f.add(segEndOfPage, nil)
		m, err := Decode(f.b, nil)
		if err != nil || m.Rect != image.Rect(0, 0, testW, testH) || !bytes.Equal(m.Pix, pic.pix) {
			t.Errorf("height %d: %v", h, err)
		}
		if r, _, _, _ := m.At(testW-1, 0).RGBA(); r != 0xFFFF {
			t.Error("paper is not white")
		}
	}
	f := &file{}
	f.page(testW, -1, 0)
	if m, err := Decode(f.b, nil); !errors.Is(err, ErrFormat) || m != nil {
		t.Errorf("no height at all: %v", err)
	}
	f = &file{}
	f.page(-1, -2, 0)
	if m, err := Decode(f.b, &Options{MaxPixels: -1}); !errors.Is(err, ErrTooLarge) || m != nil {
		t.Errorf("a page of 2^32 pixels squared: %v", err)
	}
}

func TestUnsupported(t *testing.T) {
	pic := testPicture()
	page := func(add func(f *file)) []byte { return onePage("", pic, add).data }
	colour := genericSegment(pic, 0, 0, opOr|8, 0, defaultAT(0), false)
	twelve := genericSegment(pic, 0, 0, opOr, 0, defaultAT(0), false)
	twelve[17] |= 16
	for name, b := range map[string][]byte{
		"a file":         append([]byte("\x97JB2\r\n\x1a\n\x01\x00\x00\x00\x01"), page(func(*file) {})...),
		"colour":         page(func(f *file) { f.add(38, colour) }),
		"twelve pixels":  page(func(f *file) { f.add(38, twelve) }),
		"two pages":      page(func(f *file) { f.page(8, 8, 0) }),
		"a page further": page(func(f *file) { f.add(segEndOfPage, nil); f.page(8, 8, 0) }),
	} {
		if _, err := Decode(b, nil); !errors.Is(err, errors.ErrUnsupported) || !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// What follows the end of the page is not looked at.
	b := page(func(f *file) { f.add(segEndOfPage, nil); f.add(38, []byte{1}) })
	if _, err := Decode(b, nil); err != nil {
		t.Error(err)
	}
}

// Damaged data never panics or takes long, and gives an error or a picture.
func TestDamaged(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	times := 40
	if testing.Short() {
		times = 5
	}
	for _, s := range samples() {
		for range times {
			b := bytes.Clone(s.data)
			for range 1 + r.IntN(3) {
				b[r.IntN(len(b))] = byte(r.IntN(256))
			}
			if r.IntN(3) == 0 {
				b = b[:r.IntN(len(b))]
			}
			pix, err := decode(b, nil, testW, testH)
			if !known(err) || err == nil && len(pix) != testW*testH {
				t.Fatalf("%s: %d pixels, %v", s.name, len(pix), err)
			}
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, s := range samples() {
		f.Add(s.data)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if pix, err := decode(b, nil, 64, 64); !known(err) || err == nil && len(pix) != 64*64 {
			t.Fatal(len(pix), err)
		}
		if m, err := Decode(b, &Options{MaxPixels: 1 << 16}); !known(err) || err == nil && len(m.Pix) != m.Rect.Dx()*m.Rect.Dy() {
			t.Fatal(err)
		}
	})
}

// Bitmaps with no pixels, and lists of the same symbols over and over, take
// time and memory too, and both are counted.
func TestEmptyBitmapsAreCounted(t *testing.T) {
	const work = 1 << 26
	at := atBytes(templates[0].at)
	for _, side := range [][2]int{{0, maxSide}, {maxSide, 0}} {
		for _, flags := range []byte{0, 8} {
			f := &file{}
			f.page(64, 64, 0)
			for range 20 {
				f.add(38, slices.Concat(regionInfo(side[0], side[1], 0, 0, 0), []byte{flags}, at))
			}
			if _, err := decode(f.b, nil, 64, 64); err == nil {
				t.Errorf("20 regions of %v pixels, flags %d: no error", side, flags)
			}
		}
	}
}

func TestSymbolsPassedOnAreCounted(t *testing.T) {
	const n = 1 << 16
	at := atBytes(templates[0].at)
	dict := func(flags, news int, runs ...int64) []byte {
		e := newEncoder()
		if news > 0 {
			var dh, dw intContext
			cx := genericContexts()
			e.integer(&dh, 1)
			for i := range news {
				e.integer(&dw, int64(max(0, 1-i))) // all are one wide
				e.generic(cx, &bitmap{1, 1, []uint8{0}}, 0, templates[0].at, false, nil)
			}
			e.integer(&dw, oob)
		}
		var ex intContext
		for _, r := range runs {
			e.integer(&ex, r)
		}
		return slices.Concat([]byte{byte(flags >> 8), byte(flags)}, at, u32(int(runs[len(runs)-1])), u32(news), e.flush())
	}
	for name, more := range map[string]func(f *file, first uint32){
		"symbols":  func(f *file, first uint32) { f.add(segSymbols, dict(0, 0, 0, n), first) },
		"contexts": func(f *file, first uint32) { f.add(segSymbols, dict(1<<9, 0, 0, n), first) },
	} {
		f := &file{}
		f.page(64, 64, 0)
		first := f.add(segSymbols, dict(0, n, 0, n))
		if _, err := decode(f.b, nil, 64, 64); err != nil {
			t.Fatal(err)
		}
		for range 200 { // 100 MB of pointers, in 7 KB
			more(f, first)
		}
		if _, err := decode(f.b, nil, 64, 64); err == nil {
			t.Errorf("%s of 200 dictionaries: no error", name)
		}
	}
}
