package jbig2

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math/bits"
	"math/rand/v2"
	"os"
	"runtime"
	"slices"
	"strings"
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
	// A part of the page. What lies around it on the page is not looked at.
	const px, py = 30, 20
	old, part := newTestBitmap(90, 70), newTestBitmap(90, 70)
	for y := range old.h {
		copy(old.row(y), pic.row(y + py)[px:])
	}
	copy(part.pix, near(old, 6).pix)
	all := newTestBitmap(testW, testH)
	copy(all.pix, pic.pix)
	for y := range part.h {
		copy(all.row(y + py)[px:], part.row(y))
	}
	for tmpl := range 2 {
		e := newEncoder()
		at := [][2]int{{-1, -1}, {-1, -1}}
		e.refine(refineContexts(), part, old, 0, 0, tmpl, at, false)
		head := append(regionInfo(part.w, part.h, px, py, opReplace), byte(tmpl))
		if tmpl == 0 {
			head = append(head, atBytes(at)...)
		}
		out = append(out, onePage(fmt.Sprintf("refinement of a part %d", tmpl), all, func(f *file) {
			f.add(38, genericSegment(pic, 0, 0, opOr, 0, defaultAT(0), false))
			f.add(42, append(head, e.flush()...))
		}))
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
	choice     int // of the Huffman tables: 0 and 1, 2 for the rest of them, 3 for own ones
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
	{name: "huffman other tables", huff: true, symHuff: 1, refine: true, choice: 2, corner: 1},
	{name: "huffman own tables", huff: true, symHuff: 2, refine: true, choice: 3, corner: 1, logStrips: 1},
	{name: "huffman refined symbols", huff: true, symHuff: 1, symRefine: true, corner: 1},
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
	if c.choice == 2 { // tables B.2 and B.4 are for symbols in the order of their size
		slices.SortStableFunc(syms, func(a, b *bitmap) int { return cmp.Or(a.h-b.h, a.w-b.w) })
	}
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
		// The numbers of the tables, and how the flags name them.
		nums, choice := [...]int{6, 8, 11, 14, 14, 15, 15, 1}, []int{0, 0, 0, 0, 0, 1, 1, 0}
		switch c.choice {
		case 1:
			nums, choice = [...]int{7, 10, 13, 15, 15, 15, 15, 1}, []int{1, 2, 2, 1, 1, 1, 1, 0}
		case 2:
			nums, choice = [...]int{7, 9, 12, 14, 14, 15, 15, 1}, []int{1, 1, 1, 0, 0, 1, 1, 0}
		case 3:
			nums, choice = [...]int{7, 10, 12, 14, 15, 14, 15, 1}, []int{3, 3, 3, 3, 3, 3, 3, 1}
			for _, n := range nums {
				dict = append(dict, f.add(segTables, tableSegment(standardLines[n-1])))
			}
		}
		std := func(i int) *huffTable { return standard(nums[i]) }
		tab := textTables{fs: std(0), ds: std(1), dt: std(2), rdw: std(3), rdh: std(4), rdx: std(5), rdy: std(6), rsize: std(7)}
		if c.huff {
			k := 0
			for i, v := range choice {
				k |= v << (2 * i)
			}
			d = binary.BigEndian.AppendUint16(d, uint16(k))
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
	if c.symRefine && c.symHuff > 0 {
		var olds []*bitmap
		for i, b := range syms {
			olds = append(olds, near(b, uint64(40+i)))
		}
		k := f.add(0, arithDict(olds, 1, 0, 0, genericContexts()))
		cx := newTextContexts(0) // the second goes on with those of the first
		first := f.add(0, huffRefinedDict(olds, syms[:5], 0, 1<<9, rat, cx), k)
		all := append(slices.Clone(olds), syms[:5]...)
		return []uint32{first, f.add(0, huffRefinedDict(all, syms[5:], 5, 1<<8, rat, cx), k, first)}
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
	flags, tabH, tabW, tabSize := 1|1<<2|1<<4, standard(5), standard(3), standard(1)
	var refs []uint32
	switch c.choice {
	case 2:
		flags, tabH, tabW = 1, standard(4), standard(2)
	case 3:
		flags = 1 | 3<<2 | 3<<4 | 1<<6
		for _, n := range []int{5, 3, 1} {
			refs = append(refs, f.add(segTables, tableSegment(standardLines[n-1])))
		}
		// A height with no symbols, one more than the first and taken back.
		w.integer(tabH, 1)
		w.integer(tabW, oob)
		w.integer(tabSize, 0)
		w.align()
		h = 1
	}
	for i := 0; i < len(syms); {
		w.integer(tabH, int64(syms[i].h-h))
		h = syms[i].h
		width, total, j := 0, 0, i
		for ; j < len(syms) && syms[j].h == h; j++ {
			w.integer(tabW, int64(syms[j].w-width))
			width = syms[j].w
			total += width
		}
		w.integer(tabW, oob)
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
			w.integer(tabSize, int64(len(m.b)))
			w.bytes(m.b)
		} else {
			w.integer(tabSize, 0)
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
	d := []byte{0, byte(flags)}
	d = append(append(d, u32(len(syms))...), u32(len(syms))...)
	return []uint32{f.add(0, append(d, w.b...), refs...)}
}

// tableSegment holds a table whose ranges follow on each other, B.2.
func tableSegment(lines []huffLine) []byte {
	var ranges []huffLine
	low, high, out := huffLine{}, huffLine{}, huffLine{}
	for _, l := range lines {
		switch {
		case l.kind == below:
			low = l
		case l.kind == outOfBand:
			out = l
		case l.bits == 32:
			high = l
		default:
			ranges = append(ranges, l)
		}
	}
	last := ranges[len(ranges)-1]
	w := &bitWriter{}
	w.bits(uint64(3<<1|4<<4|b2i(out.prefix > 0)), 8) // 4 bits for the prefixes, 5 for the ranges
	w.bits(uint64(uint32(ranges[0].low)), 32)
	w.bits(uint64(uint32(last.low+1<<last.bits)), 32)
	for _, l := range ranges {
		w.bits(uint64(l.prefix), 4)
		w.bits(uint64(l.bits), 5)
	}
	w.bits(uint64(low.prefix), 4)
	w.bits(uint64(high.prefix), 4)
	if out.prefix > 0 {
		w.bits(uint64(out.prefix), 4)
	}
	return w.b
}

// huffRefinedDict makes syms from olds in Huffman coding, symbol i from
// olds[from+i], and exports only them.
func huffRefinedDict(olds, syms []*bitmap, from, flags int, rat [][2]int, cx *textContexts) []byte {
	w := &bitWriter{}
	n := lenOf(len(olds) + len(syms))
	refined := func(b, ref *bitmap, dx, dy int) {
		e := newEncoder()
		e.refine(cx.refine, b, ref, dx, dy, 0, rat, false)
		data := e.flush()
		w.integer(standard(1), int64(len(data)))
		w.bytes(data)
	}
	h := 0
	for i, b := range syms {
		w.integer(standard(5), int64(b.h-h))
		h = b.h
		w.integer(standard(3), int64(b.w))
		if i%2 == 0 {
			w.integer(standard(1), 1)
			w.bits(uint64(from+i), n)
			w.integer(standard(15), 1)
			w.integer(standard(15), -1)
			refined(b, olds[from+i], 1, -1)
			w.integer(standard(3), oob)
			continue
		}
		// Two: the old one refined to all of the new one, and once more.
		w.integer(standard(1), 2)
		w.integer(standard(11), 1) // starts a line above
		w.integer(standard(11), 1)
		w.integer(standard(6), 0)
		for k := range 2 {
			if k > 0 {
				w.integer(standard(8), int64(-(b.w - 1)))
			}
			w.bits(uint64(from+i), n)
			w.bits(1, 1)
			for range 4 {
				w.integer(standard(15), 0)
			}
			refined(b, olds[from+i], 0, 0)
		}
		w.integer(standard(8), oob)
		w.integer(standard(3), oob)
	}
	w.integer(standard(1), int64(len(olds)))
	w.integer(standard(1), int64(len(syms)))
	flags |= 1 | 2 | 1<<2 | 1<<4
	d := append([]byte{byte(flags >> 8), byte(flags)}, atBytes(rat)...)
	d = append(append(d, u32(len(syms))...), u32(len(syms))...)
	return append(d, w.b...)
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

// The samples cover every kind of segment. PDFium 5.15 (pypdfium2) reads
// them as the same pictures (TestSamplesAsChecked), and so does poppler but for its handling of typical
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
	seg := (&decoder{}).readSegments(s.data)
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
	got, want := (&decoder{work: 1 << 20, room: 1 << 20}).readTable(w.b), standard(1)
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
	const n = 1 << 13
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
		for range 200 { // 13 MB of pointers, in 7 KB
			more(f, first)
		}
		if _, err := decode(f.b, nil, 64, 64); err == nil {
			t.Errorf("%s of 200 dictionaries: no error", name)
		}
	}
}

// The encoder of these tests uses the tables of the decoder, so an error in
// them would not show. PDFium (pypdfium2 5.15) decodes the samples of this
// sum to the same pictures, but for "refinement of a part": there it looks at
// some of the page around the region, and not at all of it. If the sum changes,
// have PDFium decode them again (JBIG2_SAMPLES).
func TestSamplesAsChecked(t *testing.T) {
	h := sha256.New()
	for _, s := range samples() {
		h.Write(s.data)
		h.Write(s.want.pix)
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != samplesSum {
		t.Errorf("the samples have changed: %s", got)
	}
}

const samplesSum = "ef21a67b17ffb455d5955ffcc02e25134b5870d37a6a2778216cbbbdebd3c70a"

// Data that is cut short is never taken for whole.
func TestCutShort(t *testing.T) {
	for _, s := range samples() {
		ends := map[int]bool{}
		at := 0
		for _, q := range (&decoder{}).readSegments(s.data) {
			if at += 11 + len(q.refs) + len(q.data); len(q.refs) > 4 {
				at += 3 + (len(q.refs)+8)/8
			}
			for i := range 4 { // the next one starts with three zeros
				ends[at+i] = true
			}
		}
		if at != len(s.data) {
			t.Fatalf("%s: segments of %d bytes, not %d", s.name, at, len(s.data))
		}
		step := 7
		if testing.Short() {
			step = 97
		}
		for n := 1; n < len(s.data); n += step {
			if _, err := decode(s.data[:n], nil, testW, testH); err == nil && !ends[n] {
				t.Errorf("%s: %d of %d bytes: no error", s.name, n, len(s.data))
			}
		}
	}

	// The segment is as long as it says, but the coded data is not.
	pic := testPicture()
	for _, cut := range []int{20, 100, 200} {
		d := genericSegment(pic, 0, 0, opOr, 0, defaultAT(0), false)
		s := onePage("", pic, func(f *file) { f.add(38, d[:len(d)-cut]); f.add(segEndOfPage, nil) })
		pix, err := decode(s.data, nil, testW, testH)
		if !errors.Is(err, ErrFormat) || !bytes.Equal(pix[:20*testW], pic.pix[:20*testW]) {
			t.Errorf("%d bytes less: %v", cut, err)
		}
	}
	// MMR coding: the rows before the end are there.
	w := &bitWriter{}
	w.mmr(pic)
	s := onePage("", pic, func(f *file) {
		f.add(38, append(append(regionInfo(testW, testH, 0, 0, opOr), 1), w.b[:len(w.b)-5]...))
	})
	pix, err := decode(s.data, nil, testW, testH)
	if !errors.Is(err, ErrFormat) || !bytes.Equal(pix[:110*testW], pic.pix[:110*testW]) {
		t.Errorf("MMR: %v", err)
	}
}

// What a region would show after the end of its data is noise: it is left out.
func TestCutShortIsNoNoise(t *testing.T) {
	const w, h = 400, 300
	r := rand.New(rand.NewPCG(5, 6))
	pic := newTestBitmap(w, h)
	for range 400 { // lines, some of them ragged
		x, y, dx, n := r.IntN(w), r.IntN(h), r.IntN(2), r.IntN(80)
		for k := range n {
			if n > 40 || r.IntN(2) == 0 {
				set(pic, min(w-1, x+k*dx), min(h-1, y+k*(1-dx)))
			}
		}
	}
	old := near(pic, 7)
	black := func(pix []uint8) int { return bytes.Count(pix, []byte{1}) }

	type region struct {
		name  string
		add   func(f *file, cut int)
		size  int
		below []uint8 // what stands where rows are missing
	}
	var regions []region
	for tmpl := range 4 {
		for _, typical := range []bool{false, true} {
			d := genericSegment(pic, 0, 0, opOr, tmpl, defaultAT(tmpl), typical)
			regions = append(regions, region{fmt.Sprintf("generic %d %v", tmpl, typical), func(f *file, cut int) {
				f.add(38, d[:len(d)-cut])
			}, len(d), make([]uint8, w*h)})
		}
	}
	for tmpl := range 2 {
		e := newEncoder()
		e.refine(refineContexts(), pic, old, 0, 0, tmpl, refineAT, false)
		d := append(regionInfo(w, h, 0, 0, opReplace), byte(tmpl))
		if tmpl == 0 {
			d = append(d, atBytes(refineAT)...)
		}
		d = append(d, e.flush()...)
		regions = append(regions, region{fmt.Sprintf("refined %d", tmpl), func(f *file, cut int) {
			f.add(38, genericSegment(old, 0, 0, opOr, 0, defaultAT(0), false))
			f.add(42, d[:len(d)-cut])
		}, len(d), old.pix})
	}
	for _, c := range regions {
		for cut := 1; cut < c.size-40; cut += c.size/25 + 1 {
			short := &file{} // the data of the region is, or the file
			short.page(w, h, 0)
			c.add(short, cut)
			short.add(segEndOfPage, nil)
			file := &file{}
			file.page(w, h, 0)
			c.add(file, 0)
			for i, data := range [][]byte{short.b, file.b[:len(file.b)-cut]} {
				pix, err := decode(data, nil, w, h)
				if err == nil && cut > 40 || !known(err) || len(pix) != w*h {
					t.Fatalf("%s, %d bytes less: %v", c.name, cut, err)
				}
				wrong := 0
				for y := range h {
					row := pix[y*w:][:w]
					if !bytes.Equal(row, pic.row(y)) && !bytes.Equal(row, c.below[y*w:][:w]) {
						wrong++
					}
				}
				if wrong > 3 || cut <= 2 && !bytes.Equal(pix, pic.pix) {
					t.Errorf("%s, %d of %d bytes less (%d): %d wrong rows, %d black, not %d", c.name, cut, c.size, i, wrong, black(pix), black(pic.pix))
				}
			}
		}
	}
}

// The letters before the end of a text region that is cut short stay, and no more
// than a few wrong ones come after them.
func TestCutShortText(t *testing.T) {
	const w, h, rows, columns, size = 1000, 800, 35, 60, 12 * 16
	r := rand.New(rand.NewPCG(1, 2))
	var syms []*bitmap
	for range 20 {
		b := newTestBitmap(12, 16)
		for range 90 {
			set(b, r.IntN(12), r.IntN(16))
		}
		syms = append(syms, b)
	}
	e, cx := newEncoder(), newTextContexts(codeLen(len(syms)))
	want := newTestBitmap(w, h)
	d := &decoder{work: 1 << 40}
	var until []int // the bytes that are out after each letter
	e.integer(&cx.dt, 0)
	for row := range rows {
		e.integer(&cx.dt, 22)
		e.integer(&cx.fs, int64(b2i(row == 0)*10))
		for k := range columns {
			if k > 0 {
				e.integer(&cx.ds, 4)
			}
			id := r.IntN(len(syms))
			e.id(cx.id, codeLen(len(syms)), id)
			d.lay(want, syms[id], 10+15*k, 22*(row+1), opOr)
			until = append(until, len(e.out))
		}
		e.integer(&cx.ds, oob)
	}
	data := e.flush()
	for n := 10; n < len(data); n += 7 {
		f := &file{}
		f.page(w, h, 0)
		dict := f.add(segSymbols, arithDict(syms, 0, 0, 0, genericContexts()))
		text := append(append(regionInfo(w, h, 0, 0, opOr), 0, 1<<4), u32(rows*columns)...)
		f.add(6, append(text, data[:n]...), dict)
		f.add(segEndOfPage, nil)
		pix, err := decode(f.b, nil, w, h)
		if !known(err) || err == nil && n < len(data)-20 {
			t.Fatalf("%d of %d bytes: %v", n, len(data), err)
		}
		wrong := 0
		for i, v := range pix {
			wrong += b2i(v > want.pix[i])
		}
		if wrong > 12*size {
			t.Errorf("%d of %d bytes: %d pixels too many", n, len(data), wrong)
		}
		for i, last := range until {
			if last > n-3 {
				break
			}
			x, y := 10+15*(i%columns), 22*(i/columns+1)
			for j := y; j < y+16; j++ {
				if row := want.row(j)[x : x+12]; !slices.EqualFunc(pix[j*w+x:][:12], row, func(got, w uint8) bool { return got >= w }) {
					t.Fatalf("%d of %d bytes: letter %d is lost, %v", n, len(data), i, err)
				}
			}
		}
	}
}

// What may follow the last segment, and what not.
func TestAfterTheSegments(t *testing.T) {
	pic := testPicture()
	s := onePage("", pic, func(f *file) { f.add(38, genericSegment(pic, 0, 0, opOr, 0, defaultAT(0), false)) })
	for tail, good := range map[string]bool{"": true, "\r\n": true, "\x00\x00\x00": true, strings.Repeat("\x00", 500): true,
		"abc": false, strings.Repeat("\x00", 20) + "abc": false, "not a segment at all": false} {
		pix, err := decode(append(bytes.Clone(s.data), tail...), nil, testW, testH)
		if (err == nil) != good || !known(err) || !bytes.Equal(pix, pic.pix) {
			t.Errorf("%q: %v", tail, err)
		}
	}
}

// Regions of unknown length whose data holds what looks like the end, and one
// in MMR coding.
func TestOpenLength(t *testing.T) {
	pic := testPicture()
	at := [][2]int{{3, -1}, {-84, -1}, {2, -2}, {-2, -2}} // the bytes FF AC
	w := &bitWriter{}
	w.mmr(pic)
	for name, d := range map[string][]byte{
		"adaptive pixels": genericSegment(pic, 0, 0, opOr, 0, at, false),
		"MMR":             append(append(append(regionInfo(testW, testH, 0, 0, opOr), 1), w.b...), 0, 0),
	} {
		f := &file{}
		f.page(testW, testH, 0)
		start := len(f.b)
		f.add(38, d)
		copy(f.b[start+7:], []byte{255, 255, 255, 255})
		f.b = append(f.b, u32(testH)...)
		f.add(segEndOfPage, nil)
		if pix, err := decode(f.b, nil, testW, testH); err != nil || !bytes.Equal(pix, pic.pix) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Of a region of unknown length whose end is missing the rows before that stay.
func TestOpenLengthCutShort(t *testing.T) {
	pic := testPicture()
	w := &bitWriter{}
	w.mmr(pic)
	for name, d := range map[string][]byte{
		"arithmetic": genericSegment(pic, 0, 0, opOr, 0, defaultAT(0), false),
		"MMR":        append(append(append(regionInfo(testW, testH, 0, 0, opOr), 1), w.b...), 0, 0),
	} {
		f := &file{}
		f.page(testW, testH, 0)
		start := len(f.b)
		f.add(38, d)
		copy(f.b[start+7:], []byte{255, 255, 255, 255})
		f.b = append(f.b, u32(testH)...)
		for _, less := range []int{1, 4, 5, 6, 20, 60, 120} { // the height, the mark and more
			pix, err := decode(f.b[:len(f.b)-less], nil, testW, testH)
			if !errors.Is(err, ErrFormat) || len(pix) != testW*testH {
				t.Fatalf("%s, %d bytes less: %v", name, less, err)
			}
			right := 0
			for right < testH && bytes.Equal(pix[right*testW:][:testW], pic.row(right)) {
				right++
			}
			if less <= 6 && right < testH || right < 20 {
				t.Errorf("%s, %d of %d bytes less: %d rows, %v", name, less, len(f.b), right, err)
			}
		}
	}
}

// Some coders leave out the end of the last strip.
func TestTextWithoutEnd(t *testing.T) {
	c := textCase{name: "text", huff: true, symHuff: 1, corner: 1}
	s := textSample(c)
	segs := (&decoder{}).readSegments(s.data)
	last := segs[len(segs)-1]
	// The end is the code 01 in the last byte, before zeros that fill it.
	b := bytes.Clone(s.data)
	end := b[len(b)-1]
	k := bits.TrailingZeros8(end)
	b[len(b)-1] = end &^ (1 << k) // now 00: no longer the end
	if len(last.data) == 0 {
		t.Fatal("no text")
	}
	if pix, err := decode(b, nil, testW, testH); err != nil || !bytes.Equal(pix, s.want.pix) {
		t.Errorf("%v", err)
	}
}

// Small data that asks for much memory or time is refused before it has it.
func TestBombs(t *testing.T) {
	table := make([]byte, 9+1<<14+1)
	table[0] = 0 // a bit for each prefix and range
	copy(table[5:], u32(1<<16))
	big := func(side int, add func(f *file)) []byte {
		f := &file{}
		f.page(side, side, 0)
		add(f)
		return f.b
	}
	symbols := func(f *file) { // of 5800 x 5800 pixels, each made of no others
		e := newEncoder()
		var dh, dw, ai intContext
		e.integer(&dh, 5800)
		for i := range 8 {
			e.integer(&dw, int64(b2i(i == 0)*5800))
			e.integer(&ai, 0)
			e.integer(&newTextContexts(0).dt, 0)
		}
		d := append([]byte{0, 2}, atBytes(defaultAT(0))...)
		d = append(append(d, atBytes(refineAT)...), u32(8)...)
		f.add(segSymbols, slices.Concat(d, u32(8), e.flush()))
	}
	cells := func(f *file) {
		k := f.add(segPatterns, append([]byte{1, 1, 1, 0, 0, 0, 1}, 0xFF))
		d := append(regionInfo(4096, 4096, 0, 0, 0), 0)
		for _, v := range []int{8192, 4096, 0, 0, 0} {
			d = append(d, u32(v)...)
		}
		f.add(22, append(d, 0xFF, 0xAC), k)
	}
	for _, c := range []struct {
		name, why string
		data      []byte
	}{
		{"tables", "", big(1, func(f *file) {
			for range 100 {
				f.add(segTables, table)
			}
		})},
		{"symbols of one height", "it takes too much memory", big(4096, symbols)},
		{"cells", "it takes too much memory", big(4096, cells)},
		{"a tiny page", "it takes too long to decode", big(1, func(f *file) {
			f.add(38, slices.Concat(regionInfo(1000, 1000, 0, 0, 0), []byte{0}, atBytes(defaultAT(0))))
		})},
	} {
		_, err := Decode(c.data, nil)
		if !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s, %d bytes: %v", c.name, len(c.data), err)
		}
	}
}

// A line may go to and fro between two changes above it for as long as there
// is data, which must not take memory each time.
func TestLineOfManyChanges(t *testing.T) {
	const side = 64
	b := &bitWriter{}
	white, black := splitCodes(whiteRuns+" "+longRuns), splitCodes(blackRuns+" "+longRuns)
	for _, run := range [][2]int{{1, 1}, {side - 2, 0}} { // the changes above are at 1 and 2
		b.code("001")
		b.run(white, run[0])
		b.run(black, run[1])
	}
	for range 1 << 20 {
		b.code("010")    // from the one above to its left
		b.code("000010") // and two to the left
	}
	f := &file{}
	f.page(side, side, 0)
	f.add(38, slices.Concat(regionInfo(side, side, 0, 0, 0), []byte{1}, b.b))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	img, err := Decode(f.b, nil)
	runtime.ReadMemStats(&after)
	if img == nil || !errors.Is(err, ErrFormat) || img.Pix[0] != 0 || img.Pix[1] != 1 {
		t.Errorf("%v", err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 4<<20 {
		t.Errorf("%d bytes were taken for a picture of %d x %d", n, side, side)
	}
}
