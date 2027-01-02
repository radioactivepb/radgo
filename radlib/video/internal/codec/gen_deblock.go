//go:build ignore

// This program is part of gen_neon.go. It writes the deblocking filters of
// edges.go for 4 or 2 pieces of an edge at once.
package main

import (
	"fmt"
	"strings"
)

// none jumps over f unless x has no bit set. f ends the function.
func (c *vec) ifNone(x v, f func()) {
	next := c.label()
	if c.arm {
		sum := c.two("", "addp", "8h", x, x)
		c.emit("@ fmov x20, d{a#}", none, sum)
		c.raw("CBNZ R20, %s", next)
	} else {
		c.emit("VPTEST {a}, {a}", none, x)
		c.raw("JNE %s", next)
	}
	c.raw("fork")
	f()
	c.ret()
	c.raw("join")
	c.place(next)
}

// choose is a where mask is set and b elsewhere.
func (c *vec) choose(mask, a, b v) v {
	if c.arm {
		d := c.op("", "orr {d}.16b, {a}.16b, {a}.16b", mask)
		c.ops = append(c.ops, vecOp{text: "@ bsl {d}.16b, {a}.16b, {b}.16b", d: d, src: []v{a, b}, keep: true})
		return d
	}
	return c.op("VPBLENDVB {c}, {a}, {b}, {d}", "", a, b, mask)
}

// shuffle moves bytes in each lane.
func (c *vec) shuffle(a v, to [16]int) v {
	return c.op("VPSHUFB {b}, {a}, {d}", "tbl {d}.16b, {a}.16b, {b}.16b", a, c.k8s(to))
}

// transpose8 makes the columns of 8 vectors of 8 words, in each lane, rows.
func (c *vec) transpose8(x [8]v) [8]v {
	lo := func(amd, arrangement string, a, b v) v { return c.two(amd, "zip1", arrangement, a, b) }
	hi := func(amd, arrangement string, a, b v) v { return c.two(amd, "zip2", arrangement, a, b) }
	var y, z, out [8]v
	for i := 0; i < 8; i += 2 {
		y[i] = lo("VPUNPCKLWD", "8h", x[i], x[i+1])
		y[i+1] = hi("VPUNPCKHWD", "8h", x[i], x[i+1])
	}
	for i := 0; i < 8; i += 4 {
		for k := range 2 {
			z[i+2*k] = lo("VPUNPCKLDQ", "4s", y[i+k], y[i+k+2])
			z[i+2*k+1] = hi("VPUNPCKHDQ", "4s", y[i+k], y[i+k+2])
		}
	}
	for k := range 4 {
		out[2*k] = c.op("VPUNPCKLQDQ {b}, {a}, {d}", "trn1 {d}.2d, {a}.2d, {b}.2d", z[k], z[k+4])
		out[2*k+1] = c.op("VPUNPCKHQDQ {b}, {a}, {d}", "trn2 {d}.2d, {a}.2d, {b}.2d", z[k], z[k+4])
	}
	return out
}

// edgeFamily is the filters of a standard for one sort of plane. They are of
// three widths: narrow, wide and, for luma, wider.
type edgeFamily struct {
	name   string
	near   bool // narrow filters look at two samples to each side, not four
	chroma bool // wide filters look at three, with 6 taps
	wider  int  // the samples on each side that wider filters look at, or 0
}

// edgeKernels are for one direction each: V for a vertical edge, H for a
// horizontal one.
func edgeKernels(amd, arm *strings.Builder) {
	for _, f := range []edgeFamily{
		{name: "av1Luma", near: true, wider: 7},
		{name: "av1Chroma", near: true, chroma: true},
		{name: "vp9", wider: 8},
	} {
		for _, down := range []bool{false, true} {
			name := f.name + "EdgeH"
			if down {
				name = f.name + "EdgeV"
			}
			define(amd, arm, name, "q0 *uint16, stride int, edges *Edge, e *EdgeDepth", func(c *vec) { f.write(c, down) })
		}
	}
}

// columns reads 16 or 8 rows of 8 samples as vectors of one column each. Row
// k is made of the samples at left and, if apart is set, 4 from there and 4
// from right.
func (c *vec) columns(q0, stride g, left, right int, apart bool) [8]v {
	p, far := c.copyg(q0, "p"), g("")
	if !c.arm {
		far = c.gp("far")
		c.raw("LEAQ (%s)(%s*8), %s", q0, stride, far)
	}
	var rows [8]v
	for i := range rows {
		switch {
		case c.arm && !apart:
			rows[i] = c.load(p, left)
		case c.arm:
			a, b := c.halfAt(p, left), c.halfAt(p, right)
			rows[i] = c.op("", "trn1 {d}.2d, {a}.2d, {b}.2d", a, b)
		case !apart:
			d := c.new()
			c.emit(fmt.Sprintf("VMOVDQU %d(%s), {d:x}", left, p), d)
			c.ops = append(c.ops, vecOp{text: fmt.Sprintf("VINSERTI128 $1, %d(%s), {d}, {d}", left, far), d: d, keep: true})
			rows[i] = d
		default:
			d, e := c.new(), c.new()
			c.emit(fmt.Sprintf("VMOVQ %d(%s), {d:x}", left, p), d)
			c.ops = append(c.ops, vecOp{text: fmt.Sprintf("VMOVHPS %d(%s), {d:x}, {d:x}", right, p), d: d, keep: true})
			c.emit(fmt.Sprintf("VMOVQ %d(%s), {d:x}", left, far), e)
			c.ops = append(c.ops, vecOp{text: fmt.Sprintf("VMOVHPS %d(%s), {d:x}, {d:x}", right, far), d: e, keep: true})
			rows[i] = c.op("VINSERTI128 $1, {b:x}, {a}, {d}", "", d, e)
		}
		if i < 7 {
			c.addg(p, stride)
			if !c.arm {
				c.addg(far, stride)
			}
		}
	}
	c.drop(p)
	if !c.arm {
		c.drop(far)
	}
	return c.transpose8(rows)
}

// halfAt loads 4 words.
func (c *vec) halfAt(p g, offset int) v {
	return c.op("", fmt.Sprintf("ldur d{d#}, [%s, #%d]", lower(p), offset))
}

// storeColumns is the reverse of columns.
func (c *vec) storeColumns(x [8]v, q0, stride g, left, right int, apart bool) {
	rows := c.transpose8(x)
	p := c.copyg(q0, "p")
	for lane := range c.words() / 8 {
		for i, r := range rows {
			if lane == 1 {
				r = c.op("VEXTRACTI128 $1, {a}, {d:x}", "", r)
			}
			switch {
			case c.arm && !apart:
				c.emit(fmt.Sprintf("@ stur q{a#}, [%s, #%d]", lower(p), left), none, r)
			case c.arm:
				c.emit(fmt.Sprintf("@ stur d{a#}, [%s, #%d]", lower(p), left), none, r)
				c.emit(fmt.Sprintf("@ stur d{a#}, [%s, #%d]", lower(p), right), none, c.op("", "trn2 {d}.2d, {a}.2d, {a}.2d", r))
			case !apart:
				c.store(r, p, left, 16)
			default:
				c.store(r, p, left, 8)
				c.emit(fmt.Sprintf("VMOVHPS {a:x}, %d(%s)", right, p), none, r)
			}
			if i < 7 || lane+1 < c.words()/8 {
				c.addg(p, stride)
			}
		}
	}
	c.drop(p)
}

// storeFour writes the columns next to an edge: p1, p0, q0 and q1.
func (c *vec) storeFour(x [4]v, q0, stride g) {
	a, b := c.zip(x[0], x[1]), c.zip(x[2], x[3])
	p := c.copyg(q0, "p")
	var rows [4]v
	for k := range 2 {
		rows[2*k] = c.two("VPUNPCKLDQ", "zip1", "4s", a[k], b[k])
		rows[2*k+1] = c.two("VPUNPCKHDQ", "zip2", "4s", a[k], b[k])
	}
	for lane := range c.words() / 8 {
		for i, r := range rows {
			if lane == 1 {
				r = c.op("VEXTRACTI128 $1, {a}, {d:x}", "", r)
			}
			if c.arm {
				c.emit(fmt.Sprintf("@ stur d{a#}, [%s, #-4]", lower(p)), none, r)
				c.addg(p, stride)
				c.emit(fmt.Sprintf("@ stur d{a#}, [%s, #-4]", lower(p)), none, c.op("", "trn2 {d}.2d, {a}.2d, {a}.2d", r))
			} else {
				c.store(r, p, -4, 8)
				c.addg(p, stride)
				c.emit(fmt.Sprintf("VMOVHPS {a:x}, -4(%s)", p), none, r)
			}
			if i < 3 || lane+1 < c.words()/8 {
				c.addg(p, stride)
			}
		}
	}
	c.drop(p)
}

func (f edgeFamily) write(c *vec, down bool) {
	q0, stride := c.arg("q0", 0), c.arg("stride", 8)
	edges, e := c.arg("edges", 16), c.arg("e", 24)
	// The edges: their limits, and how wide the filters may be.
	packed := c.load(edges, 0)
	part := func(n int) v {
		l, h := 2*n, 2*n+1
		return c.shuffle(packed, [16]int{l, h, l, h, l, h, l, h, l + 8, h + 8, l + 8, h + 8, l + 8, h + 8, l + 8, h + 8})
	}
	limit, blimit, thresh, width := part(0), part(1), part(2), part(3)
	c.drop(edges)
	one := c.all16(e, 0)
	lo, hi, top := c.all16(e, 2), c.all16(e, 4), c.all16(e, 6)
	c.drop(e)

	// Samples by distance from the edge: p[0] and q[0] are next to it.
	var p, q [8]v
	var back g // the sample 4, and then 8, above a horizontal edge
	if down {
		x := c.columns(q0, stride, -8, 0, false)
		for i := range 4 {
			p[i], q[i] = x[3-i], x[4+i]
		}
	} else {
		at := c.copyg(q0, "at")
		for i := range 4 {
			q[i] = c.load(at, 0)
			if i < 3 {
				c.addg(at, stride)
			}
		}
		c.setg(at, q0)
		for i := range 4 {
			c.subg(at, stride)
			p[i] = c.load(at, 0)
		}
		back = at
	}
	far := func(a, b v) v { return c.or(c.subu16(a, b), c.subu16(b, a)) }
	if c.arm {
		far = func(a, b v) v { return c.op("", "uabd {d}.8h, {a}.8h, {b}.8h", a, b) }
	}
	not := func(a, b v) v { return c.andnot(a, b) } // b where a is not
	nothing := c.zero()

	near := c.max16(far(p[1], p[0]), far(q[1], q[0]))
	uneven := c.gt16(near, thresh)
	more := c.max16(far(p[2], p[1]), far(q[2], q[1]))
	if !f.chroma {
		more = c.max16(more, c.max16(far(p[3], p[2]), far(q[3], q[2])))
	}
	if f.near {
		more = c.and(more, c.gt16(width, c.k16(1)))
	}
	over := c.gt16(c.max16(near, more), limit)
	step := far(p[0], q[0])
	step = c.add16(c.add16(step, step), c.srl16(far(p[1], q[1]), 1))
	over = c.or(over, c.gt16(step, blimit))
	on := not(over, c.gt16(width, nothing))
	c.ifNone(on, func() {})

	// Where the samples near the edge are even, the filters are wide.
	rough := c.max16(near, c.max16(far(p[2], p[0]), far(q[2], q[0])))
	if !f.chroma {
		rough = c.max16(rough, c.max16(far(p[3], p[0]), far(q[3], q[0])))
	}
	flat := not(c.gt16(rough, one), c.and(on, c.gt16(width, c.k16(1))))

	clip := func(x, lo, hi v) v { return c.min16(c.max16(x, lo), hi) }
	a := c.and(clip(c.sub16(p[1], q[1]), lo, hi), uneven)
	d := c.sub16(q[0], p[0])
	a = clip(c.add16(a, c.add16(d, c.add16(d, d))), lo, hi)
	a = c.and(a, on)
	a1 := c.sra16(c.min16(c.add16(a, c.k16(4)), hi), 3)
	a2 := c.sra16(c.min16(c.add16(a, c.k16(3)), hi), 3)
	a3 := not(uneven, c.sra16(c.add16(a1, c.k16(1)), 1))
	np, nq := p, q
	np[0] = clip(c.add16(p[0], a2), nothing, top)
	nq[0] = clip(c.sub16(q[0], a1), nothing, top)
	np[1] = clip(c.add16(p[1], a3), nothing, top)
	nq[1] = clip(c.sub16(q[1], a3), nothing, top)

	// put writes n samples to each side.
	put := func(n int) {
		if !down {
			at := c.copyg(q0, "put")
			for i := range n {
				c.store(nq[i], at, 0, c.bytes())
				if i < n-1 {
					c.addg(at, stride)
				}
			}
			c.setg(at, q0)
			for i := range n {
				c.subg(at, stride)
				c.store(np[i], at, 0, c.bytes())
			}
			c.drop(at)
			return
		}
		if n == 2 {
			c.storeFour([4]v{np[1], np[0], nq[0], nq[1]}, q0, stride)
			return
		}
		c.storeColumns([8]v{np[3], np[2], np[1], np[0], nq[0], nq[1], nq[2], nq[3]}, q0, stride, -8, 0, false)
		if n > 4 {
			c.storeColumns([8]v{np[7], np[6], np[5], np[4], nq[4], nq[5], nq[6], nq[7]}, q0, stride, -16, 8, true)
		}
	}
	c.ifNone(flat, func() { put(2) })

	// side is the sample i across the edge from -n to n-1, or the last one
	// that a filter looks at.
	side := func(i, last int) v {
		if i < 0 {
			return p[min(-i-1, last)]
		}
		return q[min(i, last)]
	}
	// average puts a mean in place of the n samples on each side where mask
	// is set: of those up to reach from each, and itself once more, or with
	// twice those next to it too. last is the last one that it looks at.
	average := func(mask v, n, last, reach, bits int, twice bool) {
		terms := func(i int) map[v]int {
			m := map[v]int{}
			for k := i - reach; k <= i+reach; k++ {
				m[side(k, last)]++
			}
			m[side(i, last)]++
			if twice { // 1 2 2 2 1
				m[side(i-1, last)]++
				m[side(i+1, last)]++
			}
			return m
		}
		sum := c.k16(1 << (bits - 1))
		before := map[v]int{}
		for i := -n; i < n; i++ {
			now := terms(i)
			for k := -8; k < 8; k++ {
				x := side(k, last)
				if x == none || k != -8 && side(k-1, last) == x {
					continue
				}
				change := now[x] - before[x]
				before[x] = now[x]
				if change < 0 {
					for ; change < 0; change++ {
						sum = c.sub16(sum, x)
					}
					continue
				}
				for s := 0; change > 0; s, change = s+1, change>>1 {
					if change&1 != 0 {
						sum = c.add16(sum, c.shl16(x, s))
					}
				}
			}
			result := c.srl16(sum, bits)
			if i < 0 {
				np[-i-1] = c.choose(mask, result, np[-i-1])
			} else {
				nq[i] = c.choose(mask, result, nq[i])
			}
		}
	}
	if f.chroma {
		average(flat, 2, 2, 2, 3, true)
		put(2)
		c.ret()
		return
	}
	average(flat, 3, 3, 3, 3, false)
	wider := c.and(flat, c.gt16(width, c.k16(2)))
	c.ifNone(wider, func() { put(3 + b2i(down)) })
	if down {
		x := c.columns(q0, stride, -16, 8, true)
		for i := range 4 {
			p[4+i], q[4+i] = x[3-i], x[4+i]
		}
	} else {
		for i := 4; i < f.wider; i++ {
			c.subg(back, stride)
			p[i] = c.load(back, 0)
		}
		c.setg(back, q0)
		for range 4 {
			c.addg(back, stride)
		}
		for i := 4; i < f.wider; i++ {
			q[i] = c.load(back, 0)
			c.addg(back, stride)
		}
	}
	copy(np[4:], p[4:])
	copy(nq[4:], q[4:])
	for i := 4; i < f.wider; i++ {
		rough = c.max16(rough, c.max16(far(p[i], p[0]), far(q[i], q[0])))
	}
	wider = not(c.gt16(rough, one), wider)
	c.ifNone(wider, func() { put(3 + b2i(down)) })
	average(wider, f.wider-1, f.wider-1, f.wider-1, 4, f.wider == 7)
	put(f.wider - 1 + (2-b2i(f.wider == 8))*b2i(down))
	c.ret()
}

// cdefCosts is cdefCostsGo. With AVX2 the two lanes do the same for two
// directions that are mirrored or turned; NEON does it twice.
func cdefCosts(amd, arm *strings.Builder) {
	define(amd, arm, "cdefCosts", "cost *int32, pix *uint16, stride, sh int", func(c *vec) {
		cost, pix, stride := c.arg("cost", 0), c.arg("pix", 8), c.arg("stride", 16)
		sh := c.count("sh", 24, true, false)
		middle := c.k16(128)
		var x [8]v
		for i := range x {
			if c.arm {
				x[i] = c.load(pix, 0)
			} else {
				x[i] = c.op(fmt.Sprintf("VBROADCASTI128 (%s), {d}", pix), "")
			}
			x[i] = c.sub16(c.srlBy16(x[i], sh), middle)
			if i < 7 {
				c.addg(pix, stride)
			}
		}
		turned := c.transpose8(x)

		// up and down move words in a lane; what comes in is zero.
		zero := c.zero()
		up := func(a v, n int) v {
			if n == 0 {
				return a
			}
			return c.op(fmt.Sprintf("VPSLLDQ $%d, {a}, {d}", 2*n), fmt.Sprintf("ext {d}.16b, {b}.16b, {a}.16b, #%d", 16-2*n), c.with(a, zero)...)
		}
		down := func(a v, n int) v {
			return c.op(fmt.Sprintf("VPSRLDQ $%d, {a}, {d}", 2*n), fmt.Sprintf("ext {d}.16b, {a}.16b, {b}.16b, #%d", 2*n), c.with(a, zero)...)
		}
		square := func(a, b v) pair { // a*a + b*b, as double words
			if c.arm {
				p := pair{
					c.op("", "smull {d}.4s, {a}.4h, {b}.4h", a, a),
					c.op("", "smull2 {d}.4s, {a}.8h, {b}.8h", a, a),
				}
				return c.dotAdd(p, b, b)
			}
			return c.each(c.zip(a, b), func(x v) v { return c.op("VPMADDWD {a}, {a}, {d}", "", x) })
		}
		// diagonals is the cost of the lines of 1 to 8 samples in rows.
		diagonals := func(x [8]v) v {
			lo, hi := x[0], none
			for i := 1; i < 8; i++ {
				lo = c.add16(lo, up(x[i], i))
				h := down(x[i], 8-i)
				if hi == none {
					hi = h
				} else {
					hi = c.add16(hi, h)
				}
			}
			hi = c.shuffle(hi, [16]int{12, 13, 10, 11, 8, 9, 6, 7, 4, 5, 2, 3, 0, 1, 255, 255})
			p := square(lo, hi)
			return c.add32(c.mul32(p[0], c.k32s([4]int{840, 420, 280, 210})), c.mul32(p[1], c.k32s([4]int{168, 140, 120, 105})))
		}
		// steep is that of the lines that go one sample to the side every two
		// rows, in pairs of rows.
		steep := func(y [4]v) v {
			lo, hi := y[0], none
			for i := 1; i < 4; i++ {
				lo = c.add16(lo, up(y[i], i))
				h := down(y[i], 8-i)
				if hi == none {
					hi = h
				} else {
					hi = c.add16(hi, h)
				}
			}
			hi = c.shuffle(hi, [16]int{4, 5, 2, 3, 0, 1, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255})
			p := square(lo, hi)
			return c.add32(c.mul32(p[0], c.k32s([4]int{420, 210, 140, 105})), c.mul32(p[1], c.k32(105)))
		}
		// straight is that of the columns.
		straight := func(y [4]v) v {
			a := c.add16(c.add16(y[0], y[1]), c.add16(y[2], y[3]))
			var s v
			if c.arm {
				p := pair{
					c.op("", "smull {d}.4s, {a}.4h, {b}.4h", a, a),
					c.op("", "smull2 {d}.4s, {a}.8h, {b}.8h", a, a),
				}
				s = c.add32(p[0], p[1])
			} else {
				s = c.op("VPMADDWD {a}, {a}, {d}", "", a)
			}
			return c.mul32(s, c.k32(105))
		}
		pairsOf := func(x [8]v) (y [4]v) {
			for i := range y {
				y[i] = c.add16(x[2*i], x[2*i+1])
			}
			return y
		}
		back4 := func(y [4]v) [4]v { return [4]v{y[3], y[2], y[1], y[0]} }
		// total stores the sums of four vectors of double words.
		total := func(x [4]v, offset int) {
			add := func(a, b v) v { return c.two("VPHADDD", "addp", "4s", a, b) }
			c.store(add(add(x[0], x[1]), add(x[2], x[3])), cost, offset, c.bytes())
		}
		if c.arm {
			rows, columns := pairsOf(x), pairsOf(turned)
			total([4]v{diagonals(x), steep(columns), straight(columns), steep(back4(columns))}, 0)
			total([4]v{diagonals([8]v{x[7], x[6], x[5], x[4], x[3], x[2], x[1], x[0]}), steep(back4(rows)), straight(rows), steep(rows)}, 16)
			c.ret()
			return
		}
		lanes := func(a, b v) v { return c.op("VPBLENDD $0xf0, {b}, {a}, {d}", "", a, b) }
		var both, mirrored [8]v
		for i := range both {
			both[i] = lanes(turned[i], x[i])
		}
		y := pairsOf(both) // for directions 2 and 1, and 6 and 7
		for i := range x {
			mirrored[i] = lanes(x[i], x[7-i])
		}
		z := [4]v{}
		for i := range z { // for directions 3 and 5
			z[i] = y[3-i]
		}
		// Directions 0 to 3 in one lane, 4 to 7 in the other. 1 and 7 are
		// steep(y), 3 and 5 steep(z), which are in the order of 7 and 5.
		a, b := steep(y), steep(z)
		first := c.op("VPBLENDD $0xf0, {b}, {a}, {d}", "", a, b)
		third := c.op("VPBLENDD $0xf0, {b}, {a}, {d}", "", b, a)
		total([4]v{diagonals(mirrored), first, straight(y), third}, 0)
		c.ret()
	})
}

// with is the registers of an instruction that needs the second only on arm64.
func (c *vec) with(a, b v) []v {
	if c.arm {
		return []v{a, b}
	}
	return []v{a}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
