package jxl

import (
	"bytes"
	"errors"
	"math/bits"
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/radlib/compress/brotli"
)

// The files here are tiny and ask for as much as they can. Numbers that take no
// bits, which random damage does not find, make that possible.

// bw writes bits, the lowest first.
type bw struct {
	b []byte
	n uint
}

func (w *bw) bits(v uint64, n uint) {
	for i := range n {
		if w.n&7 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.n>>3] |= byte(v>>i&1) << (w.n & 7)
		w.n++
	}
}
func (w *bw) bool(v bool) {
	if v {
		w.bits(1, 1)
	} else {
		w.bits(0, 1)
	}
}
func (w *bw) align() { w.n = uint(8 * len(w.b)) }

// 4 bits of split for all codes: numbers below 16 are tokens, others are 12+log.
func tok(v int) int {
	if v < 16 {
		return v
	}
	return 12 + bits.Len(uint(v)) - 1
}
func (w *bw) extra(v int) {
	if v >= 16 {
		n := uint(bits.Len(uint(v)) - 1)
		w.bits(uint64(v)&(1<<n-1), n)
	}
}

// code writes a code where each context always gives one token, without a bit.
// values has one number for each context.
func (w *bw) code(values ...int) {
	w.bool(false) // no LZ77
	var tokens []int
	index := map[int]int{}
	var of []int
	for _, v := range values {
		t := tok(v)
		if _, ok := index[t]; !ok {
			index[t] = len(tokens)
			tokens = append(tokens, t)
		}
		of = append(of, index[t])
	}
	if len(values) > 1 {
		n := uint(bits.Len(uint(len(tokens) - 1)))
		w.bool(true)
		w.bits(uint64(n), 2)
		if n > 0 {
			for _, k := range of {
				w.bits(uint64(k), n)
			}
		}
	}
	w.bool(false) // ANS
	w.bits(3, 2)  // log 8
	for range tokens {
		w.bits(4, 4)
		w.bits(0, 3)
		w.bits(0, 3)
	}
	for _, t := range tokens {
		w.bits(1, 2)
		w.varLen8(t)
	}
}
func (w *bw) varLen8(t int) {
	w.bool(t > 0)
	if t > 0 {
		n := uint(bits.Len(uint(t)) - 1)
		w.bits(uint64(n), 3)
		w.bits(uint64(t)-1<<n, n)
	}
}
func (w *bw) state() { w.bits(signature, 32) }

func header(width, height, extra int) *bw { return fullHeader(width, height, extra, false) }

func fullHeader(width, height, extra int, animated bool) *bw {
	w := &bw{}
	w.bits(0x0aff, 16)
	w.bool(false)
	w.bits(3, 2)
	w.bits(uint64(height-1), 30)
	w.bits(0, 3)
	w.bits(3, 2)
	w.bits(uint64(width-1), 30)
	if extra == 0 && !animated {
		w.bool(true)
	} else {
		w.bool(false)
		w.bool(animated)
		if animated {
			w.bits(0, 3)
			w.bits(0, 2)
			w.bool(true)
			w.bits(0, 2)
			w.bits(0, 2)
			w.bits(0, 2)
			w.bool(false)
		}
		w.bool(false)
		w.bits(0, 2)
		w.bool(true)
		if extra == 0 {
			w.bits(0, 2)
		} else {
			w.bits(3, 2)
			w.bits(uint64(extra-1), 12)
		}
		for range extra {
			w.bool(true)
		}
		w.bool(true) // xyb
		w.bool(true) // color
		if animated {
			w.bool(true)
		}
		w.bits(0, 2)
	}
	w.bool(true)
	w.align()
	return w
}

type fh struct {
	kind   frameType
	flags  uint64
	w, h   int // custom
	add    bool
	last   bool
	shift  uint64
	extra  int
	before bool
	anim   bool
	save   uint64
}

func (w *bw) side(v int)  { w.bits(3, 2); w.bits(uint64(v-18688)&(1<<30-1), 30) }
func (w *bw) small(v int) { w.bits(0, 2); w.bits(uint64(v), 8) }

func (w *bw) frame(f fh) {
	w.bool(false)
	w.bits(uint64(f.kind), 2)
	w.bool(true)
	if f.flags == 0 {
		w.bits(0, 2)
	} else if f.flags <= 16 {
		w.bits(1, 2)
		w.bits(f.flags-1, 4)
	}
	w.bits(0, 2)
	for range f.extra {
		w.bits(0, 2)
	}
	w.bits(f.shift, 2)
	if f.kind != frameReference {
		w.bits(0, 2)
	}
	w.bool(f.w > 0)
	shown := f.kind == frameRegular
	if f.w > 0 {
		if shown {
			w.small(0)
			w.small(0)
		}
		w.small(f.w)
		w.small(f.h)
	}
	if shown {
		for range 1 + f.extra {
			if f.add {
				w.bits(1, 2)
			} else {
				w.bits(0, 2)
			}
			if f.add || f.w > 0 {
				w.bits(0, 2)
			}
		}
		if f.anim {
			w.bits(1, 2)
		}
		w.bool(f.last)
	}
	if !f.last {
		w.bits(f.save, 2)
	}
	if f.kind == frameReference {
		w.bool(f.before)
	} else if !f.last && !f.add && f.w == 0 {
		w.bool(f.before)
	}
	w.bits(0, 2)
	w.bool(false)
	w.bool(false)
	w.bits(0, 2)
	w.bits(0, 2)
	w.bits(0, 2)
}

func (w *bw) sections(s ...[]byte) {
	w.bool(false)
	w.align()
	for _, b := range s {
		if len(b) < 1024 {
			w.bits(0, 2)
			w.bits(uint64(len(b)), 10)
		} else if len(b) < 17408 {
			w.bits(1, 2)
			w.bits(uint64(len(b)-1024), 14)
		} else {
			w.bits(2, 2)
			w.bits(uint64(len(b)-17408), 22)
		}
	}
	w.align()
	for _, b := range s {
		w.b = append(w.b, b...)
	}
	w.align()
}

// plain writes the modular part of a frame of nothing but zeros.
func (w *bw) plain() {
	w.bool(true) // quantizers
	w.bool(true) // a tree
	w.code(0, 0, 0, 0, 0, 0)
	w.state()
	w.code(0)
	w.stream()
}
func (w *bw) stream() {
	w.bool(true)
	w.bool(true)
	w.bits(0, 2)
	w.state()
}

// flat writes the header of a code with copies (LZ77) for n contexts: numbers
// below 32 and lengths of 19 and more, each in 6 bits.
func (w *bw) flat(n int) {
	w.bool(true)
	w.bits(0, 2) // lengths from 224 on
	w.bits(0, 2) // at least 3
	w.bits(4, 4)
	w.bits(0, 3)
	w.bits(0, 3)
	w.bool(true) // one code for all contexts
	w.bits(0, 2)
	w.bool(true) // a prefix code
	w.bits(5, 4)
	w.bits(0, 3)
	w.bits(0, 3)
	w.bool(true)
	w.bits(8, 4)
	w.bits(271-256, 8)
	w.bits(0, 2)
	w.bits(0, 8)
	w.bits(3, 3) // length 0 in 2 bits
	w.bits(0, 2)
	w.bits(3, 3) // repeats in 2 bits
	w.bits(7, 4) // length 6 in 1 bit
	for range 32 {
		w.bits(0, 1)
	}
	for range 208 {
		w.bits(1, 2)
	}
	for range 32 {
		w.bits(0, 1)
	}
}
func (w *bw) sym(i int)     { w.bits(uint64(bits.Reverse8(uint8(i))>>2), 6) }
func (w *bw) literal(v int) { w.sym(v) }
func (w *bw) copies(distance, n int) {
	for n > 0 {
		if n < 19 {
			panic("short copy")
		}
		k := n
		if k > 1<<21 {
			k = 1 << 21
		}
		v := k - 3
		log := bits.Len(uint(v)) - 1
		w.sym(32 + 12 + log - 16)
		w.bits(uint64(v)&(1<<log-1), uint(log))
		w.literal(distance - 1)
		n -= k
	}
}

// bigTree writes a tree of 2^(depth+1)-1 nodes in few bytes.
func (w *bw) bigTree(depth int) {
	w.flat(6)
	for k := range depth {
		n := 1 << k
		first := min(n, 16)
		for range first {
			w.literal(k + 3)
			w.literal(0)
		}
		if n > first {
			w.copies(2, 2*(n-first))
		}
	}
	w.literal(0)
	w.copies(1, 5<<depth-1)
	w.code1(1 << depth)
}

// code1 is code for any number of contexts that all give 0.
func (w *bw) code1(n int) {
	w.bool(false)
	w.bool(true)
	w.bits(0, 2)
	w.bool(false)
	w.bits(3, 2)
	w.bits(4, 4)
	w.bits(0, 3)
	w.bits(0, 3)
	w.bits(1, 2)
	w.varLen8(0)
}

// chain writes a tree that pixels of 0 go down by 16 steps for each of depth
// properties.
func (w *bw) chain(depth int) {
	leaf := func() {
		for range 5 {
			w.literal(0)
		}
	}
	w.flat(6)
	for p := range depth {
		for i := range 16 {
			w.literal([]int{6, 7, 8, 10, 11, 12, 13, 14}[p] + 1)
			w.literal(2*(16-i) - 1) // i-16
			if p+i > 0 {
				leaf()
			}
		}
	}
	leaf()
	leaf()
	w.code1(16*depth + 1)
}

func (w *bw) number(v int) { w.sym(tok(v)); w.extra(v) }

// chains writes a tree that ends in 2^top chains of nodes that look at the
// channel.
func (w *bw) chains(top, long int) {
	w.bool(true)
	w.bool(true)
	f := &bw{}
	f.flat(6)
	// numbers from 16 on have bits of their own
	for i := range f.n {
		w.bits(uint64(f.b[i>>3]>>(i&7)&1), 1)
	}
	const at = 2 + 1 + 2 + 2 + 4 + 3 + 3 + 1 + 2 + 1 // config of the numbers
	for i, v := range []byte{0, 0, 1, 0} {
		k := at + i
		w.b[k>>3] = w.b[k>>3]&^(1<<(k&7)) | v<<(k&7)
	}
	for k := range top {
		n := 1 << k
		first := min(n, 16)
		for range first {
			w.number(k + 3)
			w.number(0)
		}
		if n > first {
			w.copies(2, 2*(n-first))
		}
	}
	for k := long; k > 0; k-- {
		if k == long {
			w.number(1)
			w.number(2*k - 1)
			w.copies(2, 2*(1<<top-1))
			continue
		}
		w.number(1)
		w.number(2*k - 1)
		for range 5 {
			w.number(0)
		}
		w.copies(7, 7*(1<<top-1))
	}
	w.number(0)
	w.copies(1, 5*2<<top-1)
	w.code1(1<<top + long<<top)
}

func TestHostile(t *testing.T) {
	zeros := func() []byte {
		w := &bw{}
		w.plain()
		return w.b
	}
	empty := func(n int) [][]byte { return make([][]byte, n) }
	for _, test := range []struct {
		name  string
		max   int // megabytes that decoding may take in all
		want  error
		parse bool
		file  func() []byte
	}{
		{name: "plain", max: 2, file: func() []byte {
			w := header(64, 64, 0)
			w.frame(fh{last: true})
			w.sections(zeros())
			return w.b
		}},
		// Each makes a whole picture.
		{name: "small frames on a large picture", max: 300, want: ErrTooLarge, file: func() []byte {
			w := header(2048, 1024, 0)
			for i := range 300 {
				w.frame(fh{w: 1, h: 1, add: true, last: i == 299})
				w.sections(zeros())
			}
			return w.b
		}},
		{name: "small frames of an animation", max: 300, want: ErrTooLarge, file: func() []byte {
			w := fullHeader(2048, 1024, 0, true)
			for i := range 300 {
				w.frame(fh{w: 1, h: 1, add: true, anim: true, last: i == 299})
				w.sections(zeros())
			}
			return w.b
		}},
		{name: "patches", max: 10, want: ErrTooLarge, file: func() []byte {
			const count = 1 << 20
			w := header(1024, 1024, 0)
			w.frame(fh{kind: frameReference, w: 8, h: 8, before: true})
			w.sections(zeros())
			w.frame(fh{flags: flagPatches, last: true, shift: 3})
			s := &bw{}
			s.code(1, 0, 0, 0, 0, 0, 0, count-1, 0, 0)
			s.state()
			s.extra(count - 1)
			s.plain()
			w.sections(s.b)
			return w.b
		}},
		{name: "splines", max: 10, want: ErrTooLarge, file: func() []byte {
			const count = 1<<19 - 8
			w := header(1024, 1024, 0)
			w.frame(fh{flags: flagSplines, last: true, shift: 3})
			s := &bw{}
			s.code(0, 0, count-1, 0, 0, 0)
			s.state()
			s.extra(count - 1)
			s.plain()
			w.sections(s.b)
			return w.b
		}},
		{name: "packed metadata without an end", max: 400, want: ErrTooLarge, parse: true, file: func() []byte {
			var b bytes.Buffer
			z, err := brotli.NewWriter(&b, nil)
			if err != nil {
				t.Fatal(err)
			}
			z.Write(make([]byte, 40<<20))
			z.Close()
			body := b.Bytes()[:b.Len()-1]
			data := []byte(signatureBox)
			for range 10 {
				size := 12 + len(body)
				data = append(data, byte(size>>24), byte(size>>16), byte(size>>8), byte(size))
				data = append(append(data, "brobxml "...), body...)
			}
			h := header(64, 64, 0).b
			data = append(data, 0, 0, 0, byte(8+len(h)))
			return append(append(data, "jxlc"...), h...)
		}},
		{name: "many channels", max: 10, want: ErrTooLarge, file: func() []byte {
			w := header(240, 224, 4096)
			w.frame(fh{last: true, extra: 4096, shift: 1})
			w.sections(zeros())
			return w.b
		}},
		{name: "many channels of tiny frames", max: 400, want: ErrTooLarge, file: func() []byte {
			w := header(8, 8, 4096)
			for i := range 100 {
				w.frame(fh{last: i == 99, extra: 4096})
				w.sections(zeros())
			}
			return w.b
		}},
		// 1024 groups with a tree of half a million nodes. One copy is enough.
		{name: "large tree", max: 300, file: func() []byte {
			w := header(2048, 2048, 0)
			w.frame(fh{last: true})
			s := &bw{}
			s.bool(true)
			s.bool(true)
			s.bigTree(18)
			s.stream()
			all := append([][]byte{s.b}, empty(4+1)...)
			for range 256 {
				g := &bw{}
				g.stream()
				all = append(all, g.b)
			}
			w.sections(all...)
			return w.b
		}},
		{name: "deep tree", max: 50, want: ErrTooLarge, file: func() []byte {
			w := header(1000, 1000, 0)
			w.frame(fh{last: true, shift: 3})
			s := &bw{}
			s.bool(true)
			s.bool(true)
			s.chain(8)
			s.stream()
			w.sections(s.b)
			return w.b
		}},
		// The nodes of a chain are looked at for each channel, and not copied.
		{name: "long chains in a tree", max: 200, want: ErrTooLarge, file: func() []byte {
			w := header(2048, 2048, 0)
			w.frame(fh{last: true})
			s := &bw{}
			s.chains(8, 1000)
			s.stream()
			all := append([][]byte{s.b}, empty(4+1)...)
			for range 256 {
				g := &bw{}
				g.stream()
				all = append(all, g.b)
			}
			w.sections(all...)
			return w.b
		}},
		// The area is 2^32.
		{name: "large patches", max: 50, want: ErrTooLarge, file: func() []byte {
			const count = 1 << 16
			w := header(600, 600, 0)
			w.frame(fh{kind: frameReference, before: true, shift: 3})
			w.sections(zeros())
			w.frame(fh{flags: flagPatches, last: true, shift: 3})
			s := &bw{}
			s.code(1, 0, 255, 0, 0, 0, 0, count-1, 0, 0)
			s.state()
			s.extra(255)
			s.extra(255)
			s.extra(count - 1)
			s.plain()
			w.sections(s.b)
			return w.b
		}},
		{name: "patches with many channels", max: 200, want: ErrTooLarge, file: func() []byte {
			const extra, count = 1000, 10000
			w := header(100, 100, extra)
			w.frame(fh{kind: frameReference, w: 8, h: 8, before: true, extra: extra})
			w.sections(zeros())
			w.frame(fh{flags: flagPatches, last: true, shift: 1, extra: extra})
			s := &bw{}
			s.code(1, 0, 0, 0, 0, 0, 0, count-1, 0, 0)
			s.state()
			s.extra(count - 1)
			s.plain()
			w.sections(s.b)
			return w.b
		}},
		{name: "kept frames", max: 300, want: ErrTooLarge, file: func() []byte {
			w := header(1000, 1000, 2)
			for i := range 4 {
				w.frame(fh{kind: frameReference, save: uint64(i), extra: 2, shift: 3})
				w.sections(zeros())
			}
			w.frame(fh{last: true, extra: 2, shift: 3})
			w.sections(zeros())
			return w.b
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := test.file()
			d := &Decoder{MaxPixels: 1 << 22, MaxTotalPixels: 1 << 24}
			if test.name == "kept frames" {
				d.MaxPixels = 1000 * 1000
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			var err error
			if test.parse {
				_, err = d.Parse(data)
			} else {
				_, _, err = d.DecodeAll(data)
			}
			runtime.ReadMemStats(&after)
			used := int((after.TotalAlloc - before.TotalAlloc) >> 20)
			t.Logf("%d bytes took %d MB: %v", len(data), used, err)
			if !errors.Is(err, test.want) || test.want == nil && err != nil {
				t.Errorf("error %v, want %v", err, test.want)
			}
			if used > test.max {
				t.Errorf("%d MB for %d bytes", used, len(data))
			}
		})
	}
}
