//go:build ignore

// This program is part of gen_neon.go. It writes the kernels of intra.go.
package main

import (
	"fmt"
	"strings"
)

// eachRow writes a kernel for w x h samples, where each row has numbers of its
// own, which row reads. along are addresses that go on with the samples, and f
// gives n bytes of these from there.
func (c *vec) eachRow(w, h g, dst samples, along []g, row func(), f func(at []g, n int) v) {
	across := []g{c.gp("across")}
	for i := range along {
		across = append(across, c.gp(fmt.Sprintf("along%d", i)))
	}
	left := c.gp("left")
	c.widths(w, 8, func(n int) {
		c.loop(h, 1, func() {
			row()
			if n < c.bytes() {
				c.store(f(append([]g{dst.p}, along...), n), dst.p, 0, n)
			} else {
				for i, p := range append([]g{dst.p}, along...) {
					c.setg(across[i], p)
				}
				c.setg(left, w)
				c.loop(left, c.words(), func() {
					c.store(f(across, n), across[0], 0, n)
					for _, p := range across {
						c.addg(p, n)
					}
				})
			}
			c.addg(dst.p, dst.stride)
		})
		c.ret()
	})
}

func intraKernels(amd, arm *strings.Builder) {
	define(amd, arm, "fillBlock", "dst *uint16, ds, w, h, v int", func(c *vec) {
		dst, w, h := c.block("dst", "ds", 0), c.arg("w", 16), c.arg("h", 24)
		x := c.spread16("v", 32)
		c.eachRow(w, h, dst, nil, func() {}, func([]g, int) v { return x })
	})
	define(amd, arm, "spreadLeft", "dst *uint16, ds int, left *uint16, w, h int", func(c *vec) {
		dst, left, w, h := c.block("dst", "ds", 0), c.arg("left", 16), c.arg("w", 24), c.arg("h", 32)
		var x v
		c.eachRow(w, h, dst, nil, func() {
			x = c.all16(left, 0)
			c.addg(left, 2)
		}, func([]g, int) v { return x })
	})
	// a + l - corner
	define(amd, arm, "trueMotion", "dst *uint16, ds int, above, left *uint16, w, h, corner, hi int", func(c *vec) {
		dst, above, left := c.block("dst", "ds", 0), c.arg("above", 16), c.arg("left", 24)
		w, h := c.arg("w", 32), c.arg("h", 40)
		corner, hi := c.spread16("corner", 48), c.spread16("hi", 56)
		var x v
		c.eachRow(w, h, dst, []g{above}, func() {
			x = c.sub16(c.all16(left, 0), corner)
			c.addg(left, 2)
		}, func(at []g, n int) v {
			return c.min16(c.max16(c.add16(c.part(at[1], 0, n), x), c.zero()), hi)
		})
	})
	// The one of a, l and the corner that is nearest to a + l - corner.
	define(amd, arm, "paeth", "dst *uint16, ds int, above, left *uint16, w, h, corner int", func(c *vec) {
		dst, above, left := c.block("dst", "ds", 0), c.arg("above", 16), c.arg("left", 24)
		w, h := c.arg("w", 32), c.arg("h", 40)
		corner := c.spread16("corner", 48)
		var l, up, toAbove v
		c.eachRow(w, h, dst, []g{above}, func() {
			l = c.all16(left, 0)
			c.addg(left, 2)
			up = c.sub16(l, corner)
			toAbove = c.abs16(up)
		}, func(at []g, n int) v {
			a := c.part(at[1], 0, n)
			across := c.sub16(a, corner)
			toLeft := c.abs16(across)
			toCorner := c.abs16(c.add16(across, up))
			notLeft := c.or(c.gt16(toLeft, toAbove), c.gt16(toLeft, toCorner))
			other := c.choose(c.gt16(toAbove, toCorner), corner, a)
			return c.choose(notLeft, other, l)
		})
	})
	// Means of a sample of the edge and the one at its end, a and b, by a weight
	// out of 256: b + ((a-b)*w + 128) >> 8.
	define(amd, arm, "smoothDown", "dst *uint16, ds int, above, weights *uint16, w, h, below int", func(c *vec) {
		dst, above, weights := c.block("dst", "ds", 0), c.arg("above", 16), c.arg("weights", 24)
		w, h := c.arg("w", 32), c.arg("h", 40)
		below := c.spread16("below", 48)
		var k v
		c.eachRow(w, h, dst, []g{above}, func() {
			k = c.shl16(c.all16(weights, 0), 7)
			c.addg(weights, 2)
		}, func(at []g, n int) v {
			return c.add16(below, c.mulr16(c.sub16(c.part(at[1], 0, n), below), k))
		})
	})
	define(amd, arm, "smoothAcross", "dst *uint16, ds int, left, weights *uint16, w, h, right int", func(c *vec) {
		dst, left, weights := c.block("dst", "ds", 0), c.arg("left", 16), c.arg("weights", 24)
		w, h := c.arg("w", 32), c.arg("h", 40)
		right := c.spread16("right", 48)
		var l v
		c.eachRow(w, h, dst, []g{weights}, func() {
			l = c.sub16(c.all16(left, 0), right)
			c.addg(left, 2)
		}, func(at []g, n int) v { return c.add16(right, c.mulr16(l, c.shl16(c.part(at[1], 0, n), 7))) })
	})
	// Both at once, with the weights as they are: below and right are their
	// sum times 256, and half of the 512 that the sum is divided by.
	define(amd, arm, "smooth", "dst *uint16, ds int, above, left, across, down *uint16, w, h, below, right, both int", func(c *vec) {
		dst, above, left := c.block("dst", "ds", 0), c.arg("above", 16), c.arg("left", 24)
		across, down := c.arg("across", 32), c.arg("down", 40)
		w, h := c.arg("w", 48), c.arg("h", 56)
		below, right, both := c.spread16("below", 64), c.spread16("right", 72), c.spread32("both", 80)
		var l, k v
		c.eachRow(w, h, dst, []g{above, across}, func() {
			l = c.sub16(c.all16(left, 0), right)
			c.addg(left, 2)
			k = c.all16(down, 0)
			c.addg(down, 2)
		}, func(at []g, n int) v {
			s := c.dot(c.sub16(c.part(at[1], 0, n), below), k, l, c.part(at[2], 0, n))
			return c.narrow(c.each(s, func(x v) v { return c.sra32(c.add32(x, both), 9) }))
		})
	})
	// a + ((b-a)*k + 16) >> 5, where weight is k times 1024.
	define(amd, arm, "between", "dst, a, b *uint16, n, weight int", func(c *vec) {
		dst, p, q, n := c.arg("dst", 0), c.arg("a", 8), c.arg("b", 16), c.arg("n", 24)
		k := c.spread16("weight", 32)
		c.widths(n, 8, func(size int) {
			one := func() {
				a := c.part(p, 0, size)
				c.store(c.add16(a, c.mulr16(c.sub16(c.part(q, 0, size), a), k)), dst, 0, size)
			}
			if size < c.bytes() {
				one()
			} else {
				c.loop(n, c.words(), func() {
					one()
					for _, r := range []g{dst, p, q} {
						c.addg(r, size)
					}
				})
			}
			c.ret()
		})
	})
	// (outer*(p[-2]+p[2]) + next*(p[-1]+p[1]) + middle*p[0] + 8) >> 4, in 16
	// bits without a sign.
	define(amd, arm, "soften", "dst, src *uint16, n, outer, next, middle int", func(c *vec) {
		dst, src, n := c.arg("dst", 0), c.arg("src", 8), c.arg("n", 16)
		outer, next, middle := c.spread16("outer", 24), c.spread16("next", 32), c.spread16("middle", 40)
		c.loop(n, c.words(), func() {
			x := c.mul16(c.add16(c.load(src, 0), c.load(src, 8)), outer)
			x = c.add16(x, c.mul16(c.add16(c.load(src, 2), c.load(src, 6)), next))
			x = c.add16(x, c.mul16(c.load(src, 4), middle))
			c.store(c.srl16(c.add16(x, c.k16(8)), 4), dst, 0, c.bytes())
			c.addg(src, c.bytes())
			c.addg(dst, c.bytes())
		})
		c.ret()
	})
	// Columns to rows, in squares of 8 samples.
	define(amd, arm, "transposeBlock", "dst *uint16, ds int, src *uint16, ss, w, h int", func(c *vec) {
		dst, ds, src, ss := c.arg("dst", 0), c.arg("ds", 8), c.arg("src", 16), c.arg("ss", 24)
		h := c.arg("h", 40)
		from, to, p, left := c.gp("from"), c.gp("to"), c.gp("p"), c.gp("left")
		c.loop(h, 8, func() {
			c.setg(from, src)
			c.setg(to, dst)
			c.raw("%s w+32(FP), %s", c.mov(), left)
			c.loop(left, 8, func() {
				var x [8]v
				for i := range x {
					x[i] = c.part(from, 0, 16)
					c.addg(from, ss)
				}
				c.setg(p, to)
				for i, r := range c.transpose8(x) {
					c.store(r, p, 0, 16)
					if i < 7 {
						c.addg(p, ds)
					}
				}
				c.addg(to, 16)
			})
			c.addg(src, 16)
			for range 8 {
				c.addg(dst, ds)
			}
		})
		c.ret()
	})
	// AV1's recursive filter for two rows of w samples in place: each 4x2
	// samples are made of the 5 above and the 2 to the left.
	define(amd, arm, "recurse", "pix *uint16, stride, w int, taps *int16, hi int", func(c *vec) {
		pix, stride, w, taps := c.arg("pix", 0), c.arg("stride", 8), c.arg("w", 16), c.arg("taps", 24)
		above := c.copyg(pix, "above")
		c.subg(above, stride)
		var k []v
		if c.arm {
			for i := range 7 {
				k = append(k, c.load(taps, 128+16*i))
			}
		} else {
			for i := range 4 {
				k = append(k, c.load(taps, 32*i))
			}
		}
		c.drop(taps)
		hi := c.spread16("hi", 32)
		if c.arm {
			second := c.copyg(pix, "second")
			c.addg(second, stride)
			c.loop(w, 4, func() {
				var s pair
				for i := range 7 {
					var x v
					if i < 5 {
						x = c.all16(above, 2*i-2)
					} else {
						p := pix
						if i == 6 {
							p = second
						}
						x = c.all16(p, -2)
					}
					if i == 0 {
						s = pair{
							c.op("", "smull {d}.4s, {a}.4h, {b}.4h", x, k[i]),
							c.op("", "smull2 {d}.4s, {a}.8h, {b}.8h", x, k[i]),
						}
					} else {
						c.dotAdd(s, x, k[i])
					}
				}
				x := c.recursed(s, hi)
				c.store(x, pix, 0, 8)
				c.store(c.op("", "trn2 {d}.2d, {a}.2d, {a}.2d", x), second, 0, 8)
				c.addg(pix, 8)
				c.addg(second, 8)
				c.addg(above, 8)
			})
			c.ret()
			return
		}
		// Pairs of samples: 0 and 1, 2 and 3, 4 alone, 5 and 6.
		c.loop(w, 4, func() {
			s := c.op("VPMADDWD {b}, {a}, {d}", "", c.all32(above, -2), k[0])
			s = c.add32(s, c.op("VPMADDWD {b}, {a}, {d}", "", c.all32(above, 2), k[1]))
			s = c.add32(s, c.op("VPMADDWD {b}, {a}, {d}", "", c.all32(above, 6), k[2]))
			x := c.all16(pix, -2)
			c.ops = append(c.ops, vecOp{text: fmt.Sprintf("VPINSRW $1, -2(%s)(%s*1), {d:x}, {d:x}", pix, stride), d: x, keep: true})
			x = c.op("VPBROADCASTD {a:x}, {d}", "", x)
			s = c.add32(s, c.op("VPMADDWD {b}, {a}, {d}", "", x, k[3]))
			x = c.recursed(pair{s, s}, hi)
			c.store(x, pix, 0, 8)
			c.emit(fmt.Sprintf("VMOVQ {a:x}, (%s)(%s*1)", pix, stride), none, c.op("VEXTRACTI128 $1, {a}, {d:x}", "", x))
			c.addg(pix, 8)
			c.addg(above, 8)
		})
		c.ret()
	})
	// The luma of chroma samples, times 8, in rows of 32.
	for _, sub := range []string{"420", "422"} {
		define(amd, arm, "luma"+sub, "dst, src *uint16, ss, w, h int", func(c *vec) {
			dst, src := c.arg("dst", 0), c.arg("src", 8)
			stride := c.arg("ss", 16)
			w, h := c.arg("w", 24), c.arg("h", 32)
			to, from, below, left := c.gp("to"), c.gp("from"), c.gp("below"), c.gp("left")
			c.loop(h, 1, func() {
				c.setg(to, dst)
				c.setg(from, src)
				c.setg(below, src)
				if sub == "420" {
					c.addg(below, stride)
				}
				c.setg(left, w)
				// Half a vector at a time: blocks can be 4 wide.
				c.loop(left, c.words()/2, func() {
					x := c.load(from, 0)
					n := 2
					if sub == "420" {
						x = c.add16(x, c.load(below, 0))
						n = 1
					}
					if c.arm {
						x = c.two("", "addp", "8h", x, x)
					} else {
						x = c.op("VPHADDW {a}, {a}, {d}", "", x)
						x = c.op("VPERMQ $8, {a}, {d}", "", x)
					}
					c.store(c.shl16(x, n), to, 0, c.bytes()/2)
					c.addg(to, c.bytes()/2)
					c.addg(from, c.bytes())
					c.addg(below, c.bytes())
				})
				c.addg(dst, 64)
				c.addg(src, stride)
				if sub == "420" {
					c.addg(src, stride)
				}
			})
			c.ret()
		})
	}
	// dst + sign of scale and luma - mean: (|luma-mean| * |scale| + 32) >> 6,
	// with the scale times 512.
	define(amd, arm, "addLuma", "dst *uint16, ds int, luma *uint16, w, h, mean, scale, sign, hi int", func(c *vec) {
		dst, luma := c.block("dst", "ds", 0), c.arg("luma", 16)
		w, h := c.arg("w", 24), c.arg("h", 32)
		mean, scale, sign, hi := c.spread16("mean", 40), c.spread16("scale", 48), c.spread16("sign", 56), c.spread16("hi", 64)
		c.subg(luma, 64)
		c.eachRow(w, h, dst, []g{luma}, func() { c.addg(luma, 64) }, func(at []g, n int) v {
			d := c.sub16(c.part(at[1], 0, n), mean)
			x := c.mulr16(c.abs16(d), scale)
			flip := c.xor(c.sra16(d, 15), sign)
			x = c.sub16(c.xor(x, flip), flip)
			return c.min16(c.max16(c.add16(c.part(at[0], 0, n), x), c.zero()), hi)
		})
	})
}

// recursed rounds 8 sums, and limits them to samples. A sum below zero would
// have to be rounded the other way, but is a 0 in the end either way.
func (c *vec) recursed(s pair, hi v) v {
	round := func(x v) v { return c.sra32(c.add32(x, c.k32(8)), 4) }
	if s[0] == s[1] {
		s[0] = round(s[0])
		s[1] = s[0]
	} else {
		s = c.each(s, round)
	}
	return c.min16(c.max16(c.narrow(s), c.zero()), hi)
}
