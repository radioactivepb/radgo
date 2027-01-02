//go:build ignore

// This program is part of gen_neon.go. It writes the kernels of gen_vec.go:
// vec_amd64.s, vec_arm64.s, and their declarations in Go.
package main

import (
	"fmt"
	"go/format"
	"os"
	"strings"
)

// residualKernels go around the transforms of gen_itx16.go.
func residualKernels(amd, arm *strings.Builder) {
	define(amd, arm, "scaleWords", "dst, src *int16, vectors, mul, times int", func(c *vec) {
		dst, src, n := c.arg("dst", 0), c.arg("src", 8), c.arg("vectors", 16)
		mul, times := c.spread16("mul", 24), c.spread16("times", 32)
		c.loop(n, 1, func() {
			x := c.load(src, 0)
			c.store(c.add16(c.mul16(x, times), c.mulr16(x, mul)), dst, 0, c.bytes())
			c.addg(src, c.bytes())
			c.addg(dst, c.bytes())
		})
		c.ret()
	})
	define(amd, arm, "addWords", "dst *uint16, ds int, src *int16, ss, w, h, mul, hi int", func(c *vec) {
		dst, ds, src, ss := c.arg("dst", 0), c.arg("ds", 8), c.arg("src", 16), c.arg("ss", 24)
		w, h := c.arg("w", 32), c.arg("h", 40)
		mul, hi := c.spread16("mul", 48), c.spread16("hi", 56)
		c.widths(w, 8, func(n int) {
			c.loop(h, 1, func() {
				x := c.mulr16(c.load(src, 0), mul)
				c.store(c.min16(c.max16(c.adds16(c.part(dst, 0, n), x), c.zero()), hi), dst, 0, n)
				c.addg(src, ss)
				c.addg(dst, ds)
			})
			c.ret()
		})
	})
}

// blocks writes a kernel for blocks of w x h samples: f computes the samples
// at the registers in at, which have their strides, and stores n bytes of
// them at the first. w is 2, 4, 8 or a multiple of a vector. On amd64 narrow
// blocks are done two rows at once.
func (c *vec) blocks(w, h g, at, strides []g, f func(at []g, strides []g, n int, two bool)) {
	across := make([]g, len(at))
	for i := range at {
		across[i] = c.gp(fmt.Sprintf("across%d", i))
	}
	left := c.gp("left")
	c.widths(w, 4, func(n int) {
		step := 1
		if !c.arm && n < c.bytes() {
			step = 2
		}
		c.loop(h, step, func() {
			if step == 2 {
				// An odd row at the end is done twice.
				even := c.label()
				c.raw("CMPQ %s, $1", h)
				c.raw("JNE %s", even)
				for _, s := range strides {
					c.raw("XORQ %s, %s", s, s)
				}
				c.raw("inner %s:", even)
			}
			if n == c.bytes() {
				for i := range at {
					c.setg(across[i], at[i])
				}
				c.setg(left, w)
				c.loop(left, c.words(), func() {
					f(across, strides, n, false)
					for _, p := range across {
						c.addg(p, c.bytes())
					}
				})
			} else {
				f(at, strides, n, step == 2)
			}
			for i := range at {
				for range step {
					c.addg(at[i], strides[i])
				}
			}
		})
		c.ret()
	})
}

// filterKernels are the filters along and across rows with 4, 6 and 8 taps,
// which f has in pairs.
func filterKernels(amd, arm *strings.Builder) {
	for _, taps := range []int{4, 6, 8} {
		for _, down := range []bool{false, true} {
			name := fmt.Sprintf("filterH%d", taps)
			if down {
				name = fmt.Sprintf("filterV%d", taps)
			}
			define(amd, arm, name, "dst *uint16, ds int, src *uint16, ss, w, h int, f *int16, rnd, shift, lo, hi int", func(c *vec) {
				dst, ds, src, ss := c.arg("dst", 0), c.arg("ds", 8), c.arg("src", 16), c.arg("ss", 24)
				w, h := c.arg("w", 32), c.arg("h", 40)
				f := c.arg("f", 48)
				var k []v
				for i := 0; i < taps; i++ {
					if c.arm {
						k = append(k, c.all16(f, 2*i))
					} else if i&1 == 0 {
						k = append(k, c.all32(f, 2*i))
					}
				}
				c.drop(f)
				rnd, shift := c.spread32("rnd", 56), c.count("shift", 64, true, true)
				lo, hi := c.spread16("lo", 72), c.spread16("hi", 80)
				row, tap := c.gp("row"), c.gp("tap")
				if down {
					c.setg(tap, ss)
				}
				c.blocks(w, h, []g{dst, src}, []g{ds, ss}, func(at, strides []g, n int, two bool) {
					dst, src := at[0], at[1]
					ds, ss := strides[0], strides[1]
					var sum pair
					if c.arm {
						if down {
							c.setg(row, src)
						}
						for i := range taps {
							var x v
							if down {
								x = c.load(row, 0)
								c.addg(row, tap)
							} else {
								x = c.load(src, 2*i)
							}
							if i == 0 {
								sum = pair{
									c.op("", "smull {d}.4s, {a}.4h, {b}.4h", x, k[i]),
									c.op("", "smull2 {d}.4s, {a}.8h, {b}.8h", x, k[i]),
								}
							} else {
								c.dotAdd(sum, x, k[i])
							}
						}
					} else {
						madd := func(a, b v) v { return c.op("VPMADDWD {b}, {a}, {d}", "", a, b) }
						if down {
							c.setg(row, src)
						}
						for i := 0; i < taps; i += 2 {
							var part pair
							if down {
								a := c.loadRow(row, 0, two, ss)
								c.addg(row, tap)
								b := c.loadRow(row, 0, two, ss)
								if i+2 < taps {
									c.addg(row, tap)
								}
								part = pair{c.op("VPUNPCKLWD {b}, {a}, {d}", "", a, b), none}
								if n > 8 {
									part[1] = c.op("VPUNPCKHWD {b}, {a}, {d}", "", a, b)
								}
							} else {
								part = pair{c.loadRow(src, 2*i, two, ss), none}
								part[1] = c.loadRow(src, 2*i+2, two, ss)
							}
							for j, x := range part {
								if x == none {
									continue
								}
								x = madd(x, k[i/2])
								if i > 0 {
									x = c.add32(sum[j], x)
								}
								sum[j] = x
							}
						}
					}
					for i, x := range sum {
						if x != none {
							sum[i] = c.sraBy32(c.add32(x, rnd), shift)
						}
					}
					if sum[1] == none {
						sum[1] = sum[0]
					}
					x := c.narrow(sum)
					if !c.arm && !down {
						// Those with even numbers came first.
						x = c.op("VPSHUFB {b}, {a}, {d}", "", x, c.k8s([16]int{0, 1, 8, 9, 2, 3, 10, 11, 4, 5, 12, 13, 6, 7, 14, 15}))
					}
					c.storeRow(c.min16(c.max16(x, lo), hi), dst, n, two, ds)
				})
			})
		}
	}
}

// flatKernel adds the same to every sample.
func flatKernel(amd, arm *strings.Builder) {
	define(amd, arm, "addFlat", "dst *uint16, ds, w, h, v, hi int", func(c *vec) {
		dst, ds, w, h := c.arg("dst", 0), c.arg("ds", 8), c.arg("w", 16), c.arg("h", 24)
		x, hi := c.spread16("v", 32), c.spread16("hi", 40)
		row, left := c.gp("row"), c.gp("left")
		sum := func(p g, n int) {
			c.store(c.min16(c.max16(c.adds16(c.part(p, 0, n), x), c.zero()), hi), p, 0, n)
		}
		c.widths(w, 8, func(n int) {
			c.loop(h, 1, func() {
				if n < c.bytes() {
					sum(dst, n)
				} else {
					c.setg(row, dst)
					c.setg(left, w)
					c.loop(left, c.words(), func() {
						sum(row, n)
						c.addg(row, n)
					})
				}
				c.addg(dst, ds)
			})
			c.ret()
		})
	})
}

// selfGuidedKernels are the steps of the self guided filter, a row each. n is
// a number of samples, rounded up to whole vectors.
func selfGuidedKernels(amd, arm *strings.Builder) {
	for _, size := range []int{3, 5} {
		define(amd, arm, fmt.Sprintf("boxRow%d", size), "sum, squares *int32, src *uint16, n int", func(c *vec) {
			sum, squares, src, n := c.arg("sum", 0), c.arg("squares", 8), c.arg("src", 16), c.arg("n", 24)
			c.loop(n, c.words()/2, func() {
				var s, q v
				for i := range size {
					x := c.wide(src, 2*i)
					xx := c.small32(x, x)
					if i == 0 {
						s, q = x, xx
					} else {
						s, q = c.add32(s, x), c.add32(q, xx)
					}
				}
				c.store(s, sum, 0, c.bytes())
				c.store(q, squares, 0, c.bytes())
				c.addg(src, c.bytes()/2)
				c.addg(sum, c.bytes())
				c.addg(squares, c.bytes())
			})
			c.ret()
		})
		define(amd, arm, fmt.Sprintf("boxWeights%d", size), "a, b, sum, squares *int32, stride, n, count, scale, recip, depth, roundSquares, roundSum int", func(c *vec) {
			a, b := c.arg("a", 0), c.arg("b", 8)
			sum, squares := c.arg("sum", 16), c.arg("squares", 24)
			stride, n := c.arg("stride", 32), c.arg("n", 40)
			count, scale, recip := c.spread32("count", 48), c.spread32("scale", 56), c.spread32("recip", 64)
			depth := c.count("depth", 72, true, true)
			roundSquares, roundSum := c.spread32("roundSquares", 80), c.spread32("roundSum", 88)
			p := c.gp("p")
			column := func(at g) v {
				c.setg(p, at)
				var s v
				for i := range size {
					if i == 0 {
						s = c.load(p, 0)
						continue
					}
					c.addg(p, stride)
					s = c.add32(s, c.load(p, 0))
				}
				return s
			}
			c.loop(n, c.words()/2, func() {
				s, q := column(sum), column(squares)
				q = c.srlBy32(c.srlBy32(c.add32(q, roundSquares), depth), depth)
				d := c.srlBy32(c.add32(s, roundSum), depth)
				x := c.max32(c.sub32(c.mul32(q, count), c.small32(d, d)), c.zero())
				z := c.srl32(c.add32(c.mul32(x, scale), c.k32(1<<19)), 20)
				z = c.minu32(z, c.k32(255))
				// (256*z + z/2) / (z+1), which a float32 is exact enough for.
				top := c.float(c.add32(c.shl32(z, 8), c.srl32(z, 1)))
				w := c.truncate(c.divide(top, c.float(c.add32(z, c.k32(1)))))
				w = c.sub32(w, c.eq32(z, c.k32(255))) // one more
				w = c.max32(w, c.k32(1))
				c.store(w, a, 0, c.bytes())
				w = c.mul32(c.mul32(c.sub32(c.k32(256), w), s), recip)
				c.store(c.srl32(c.add32(w, c.k32(1<<11)), 12), b, 0, c.bytes())
				for _, p := range []g{a, b, sum, squares} {
					c.addg(p, c.bytes())
				}
			})
			c.ret()
		})
	}
	// The weighted sums around each sample: of all rows, or where only every
	// other row counts, of two rows or the one in the middle.
	for _, kind := range []string{"All", "Two", "One"} {
		define(amd, arm, "guide"+kind, "dst, a, b *int32, stride int, src *uint16, n int", func(c *vec) {
			dst, a, b := c.arg("dst", 0), c.arg("a", 8), c.arg("b", 16)
			stride, src, n := c.arg("stride", 24), c.arg("src", 32), c.arg("n", 40)
			p := c.gp("p")
			around := func(at g) v {
				x := func(p g, i int) v { return c.load(p, 4*i) }
				times5 := func(a v) v { return c.add32(a, c.shl32(a, 2)) }
				times6 := func(a v) v { return c.shl32(c.add32(a, c.shl32(a, 1)), 1) }
				switch kind {
				case "One":
					return c.add32(times5(c.add32(x(at, 0), x(at, 2))), times6(x(at, 1)))
				case "Two":
					sides, middle := c.add32(x(at, 0), x(at, 2)), x(at, 1)
					c.setg(p, at)
					c.addg(p, stride)
					c.addg(p, stride)
					sides = c.add32(sides, c.add32(x(p, 0), x(p, 2)))
					return c.add32(times5(sides), times6(c.add32(middle, x(p, 1))))
				}
				// 4 times the cross and 3 times the corners.
				corners, cross := c.add32(x(at, 0), x(at, 2)), x(at, 1)
				c.setg(p, at)
				c.addg(p, stride)
				cross = c.add32(cross, c.add32(x(p, 0), c.add32(x(p, 1), x(p, 2))))
				c.addg(p, stride)
				corners = c.add32(corners, c.add32(x(p, 0), x(p, 2)))
				cross = c.add32(cross, x(p, 1))
				return c.sub32(c.shl32(c.add32(cross, corners), 2), corners)
			}
			shift := 9
			if kind == "One" {
				shift = 8
			}
			c.loop(n, c.words()/2, func() {
				x := c.small32(around(a), c.wide(src, 0))
				x = c.add32(x, c.add32(around(b), c.k32(1<<(shift-1))))
				c.store(c.sra32(x, shift), dst, 0, c.bytes())
				c.addg(src, c.bytes()/2)
				for _, p := range []g{dst, a, b} {
					c.addg(p, c.bytes())
				}
			})
			c.ret()
		})
	}
	define(amd, arm, "guideMix", "dst, src *uint16, f0, f1 *int32, n, k, k0, k1, hi int", func(c *vec) {
		dst, src, f0, f1 := c.arg("dst", 0), c.arg("src", 8), c.arg("f0", 16), c.arg("f1", 24)
		n := c.arg("n", 32)
		k, k0, k1, hi := c.spread32("k", 40), c.spread32("k0", 48), c.spread32("k1", 56), c.spread16("hi", 64)
		c.loop(n, c.words(), func() {
			var x pair
			for i := range x {
				s := c.mul32(c.shl32(c.wide(src, i*c.bytes()/2), 4), k)
				s = c.add32(s, c.mul32(c.load(f0, i*c.bytes()), k0))
				s = c.add32(s, c.mul32(c.load(f1, i*c.bytes()), k1))
				x[i] = c.sra32(c.add32(s, c.k32(1<<10)), 11)
			}
			c.store(c.min16(c.ordered(x), hi), dst, 0, c.bytes())
			c.addg(dst, c.bytes())
			c.addg(src, c.bytes())
			c.addg(f0, 2*c.bytes())
			c.addg(f1, 2*c.bytes())
		})
		c.ret()
	})
}

// widths writes f for each width of a store, in bytes: a vector or less. w is
// the width in samples, 4, 8 or that of a vector. f has to return.
func (c *vec) widths(w g, least int, f func(n int)) {
	for n := c.bytes(); n > least; n /= 2 {
		next := c.label()
		c.jumpLess(w, n/2, next)
		f(n)
		c.place(next)
		c.known = map[string]v{}
	}
	f(least)
}

func writeVec() {
	const head = "// Code generated by gen_kernels.go. DO NOT EDIT.\n\n//go:build "
	var amd, arm strings.Builder
	writeItx16(&amd, &arm)
	transforms := len(declared)
	residualKernels(&amd, &arm)
	filterKernels(&amd, &arm)
	flatKernel(&amd, &arm)
	selfGuidedKernels(&amd, &arm)
	edgeKernels(&amd, &arm)
	cdefCosts(&amd, &arm)
	var data strings.Builder
	for i, words := range constData {
		for j, w := range strings.Fields(words) {
			fmt.Fprintf(&data, "DATA vec<>+%d(SB)/8, $%s\n", 32*i+8*j, w)
		}
	}
	fmt.Fprintf(&data, "GLOBL vec<>(SB), RODATA|NOPTR, $%d\n\n", 32*len(constData))
	const include = "!purego\n\n#include \"textflag.h\"\n\n"
	write("vec_amd64.s", head+include+data.String()+strings.TrimSuffix(amd.String(), "\n"))
	writeNEON("vec_arm64.s", head+include+strings.TrimSuffix(arm.String(), "\n"))
	for _, p := range [2][2]string{{"amd64", "AVX2"}, {"arm64", "NEON"}} {
		var out strings.Builder
		out.WriteString(head + "!purego\n\npackage codec\n")
		for i, d := range declared {
			fmt.Fprintf(&out, "\n//go:noescape\nfunc %s%s(%s)\n", d[0], p[1], d[1])
			if i >= transforms {
				fmt.Fprintf(&out, "\nfunc %s(%s) { %s%s(%s) }\n", d[0], d[1], d[0], p[1], names(d[1]))
			}
		}
		tables(&out, p[1])
		write("vec_"+p[0]+".go", out.String())
	}
	var out strings.Builder
	out.WriteString(head + "(!amd64 && !arm64) || purego\n\npackage codec\n")
	for _, d := range declared[transforms:] {
		fmt.Fprintf(&out, "\nfunc %s(%s) { panic(\"no vectors\") }\n", d[0], d[1])
	}
	tables(&out, "")
	write("vec_generic.go", out.String())
}

// names are those of the parameters in a signature.
func names(args string) string {
	var list []string
	for _, a := range strings.Split(args, ", ") {
		name, _, _ := strings.Cut(a, " ")
		list = append(list, name)
	}
	return strings.Join(list, ", ")
}

// tables declares the transforms by size. Without vectors they are nil.
func tables(out *strings.Builder, suffix string) {
	out.WriteString("\n// The transforms by size, 4<<i numbers, and for how many of the input may not\n// be zero: 8, 16 or all.\nvar (\n")
	for _, name := range []string{"av1DCT", "av1ADST", "vp9DCT", "vp9ADST"} {
		var sizes []string
		for _, t := range transforms16 {
			if strings.TrimRight(t.name, "0123456789") != name {
				continue
			}
			var list []string
			for i := range 3 {
				list = append(list, fmt.Sprintf("%sFrom%dWords%s", t.name, t.used[min(i, len(t.used)-1)], suffix))
			}
			sizes = append(sizes, "{"+strings.Join(list, ", ")+"}")
		}
		if suffix == "" {
			fmt.Fprintf(out, "\t%sWords [%d][3]wordTransform\n", name, len(sizes))
			continue
		}
		fmt.Fprintf(out, "\t%sWords = [...][3]wordTransform{\n", name)
		for _, s := range sizes {
			out.WriteString("\t\t" + s + ",\n")
		}
		out.WriteString("\t}\n")
	}
	out.WriteString(")\n")
}

func write(name, text string) {
	if strings.HasSuffix(name, ".go") {
		b, err := format.Source([]byte(text))
		if err != nil {
			panic(err)
		}
		text = string(b)
	}
	if err := os.WriteFile(name, []byte(text), 0o666); err != nil {
		panic(err)
	}
}
