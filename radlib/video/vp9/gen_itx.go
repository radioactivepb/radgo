//go:build ignore

// This program writes itx_gen.go: the inverse DCTs and ADSTs of the
// specification (8.7.1) with their loops unrolled. The functions dct, adst8
// and adst16 follow its text; instead of transforming numbers they write
// down the butterflies.
package main

import (
	"bytes"
	"fmt"
	"go/format"
	"log"
	"math"
	"os"
)

type gen struct {
	w    bytes.Buffer
	name []int // the variable that holds T[i]
	neg  []bool
}

func brev(numBits, x int) int {
	t := 0
	for i := 0; i < numBits; i++ {
		t += ((x >> i) & 1) << (numBits - 1 - i)
	}
	return t
}

func cos64(angle int) int { return int(math.Round(16384 * math.Cos(float64(angle)*math.Pi/64))) }
func sin64(angle int) int { return cos64(angle - 32) }

// B is the butterfly rotation B( a, b, angle, flip ).
func (g *gen) B(a, b, angle int, flip bool) {
	c, s := cos64(angle), sin64(angle)
	x, y := g.name[a], g.name[b]
	term := func(k1, v1, k2, v2 int) string {
		if k1 == k2 {
			return fmt.Sprintf("((x%d+x%d)*%d+8192)>>14", v1, v2, k1)
		}
		if k1 == -k2 {
			return fmt.Sprintf("((x%d-x%d)*%d+8192)>>14", v1, v2, k1)
		}
		return fmt.Sprintf("(x%d*%d+x%d*%d+8192)>>14", v1, k1, v2, k2)
	}
	fmt.Fprintf(&g.w, "x%d, x%d = %s, %s\n", x, y, term(c, x, -s, y), term(s, x, c, y))
	if flip {
		g.name[a], g.name[b] = y, x
	}
}

func (g *gen) H(a, b int, flip bool) {
	if flip {
		a, b = b, a
	}
	x, y := g.name[a], g.name[b]
	fmt.Fprintf(&g.w, "x%d, x%d = x%d+x%d, x%d-x%d\n", x, y, x, y, x, y)
}

// SB is SB( a, b, angle, 1 ).
func (g *gen) SB(a, b, angle int) {
	c, s := cos64(angle), sin64(angle)
	x, y := g.name[a], g.name[b]
	fmt.Fprintf(&g.w, "s%d, s%d := x%d*%d+x%d*%d, x%d*%d+x%d*%d\n", a, b, x, s, y, c, x, c, y, -s)
}

func (g *gen) SH(a, b int) {
	fmt.Fprintf(&g.w, "x%d, x%d = (s%d+s%d+8192)>>14, (s%d-s%d+8192)>>14\n", g.name[a], g.name[b], a, b, a, b)
}

func (g *gen) permute(n int, f func(i int) int) {
	old := append([]int(nil), g.name...)
	for i := 0; i < n; i++ {
		g.name[i] = old[f(i)]
	}
}

func (g *gen) dct(n int) {
	n0, n1, n2, n3 := 1<<n, 1<<n>>1, 1<<n>>2, 1<<n>>3
	if n == 2 {
		g.B(0, 1, 16, true)
	} else {
		g.dct(n - 1)
	}
	for i := 0; i < n2; i++ {
		g.B(n1+i, n0-1-i, 32-brev(5, n1+i), false)
	}
	if n >= 3 {
		for i := 0; i < n3; i++ {
			for j := 0; j < 2; j++ {
				g.H(n1+4*i+2*j, n1+1+4*i+2*j, j != 0)
			}
		}
	}
	if n == 5 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				g.B(n0-n+3-n2*j-4*i, n1+n-4+n2*j+4*i, 28-16*i+56*j, true)
			}
		}
		for i := 0; i < 2; i++ {
			for j := 0; j < 4; j++ {
				g.H(n1+n3*j+i, n1+n2-5+n3*j-i, j&1 != 0)
			}
		}
	}
	if n >= 4 {
		for i := 0; i <= n-4; i++ {
			for j := 0; j < 2; j++ {
				g.B(n0-n+2-i-n2*j, n1+n-3+i+n2*j, 24+48*j, true)
			}
		}
		for i := 0; i < 2*n-6; i++ {
			for j := 0; j < 2; j++ {
				g.H(n1+n2*j+i, n1+n2-1+n2*j-i, j&1 != 0)
			}
		}
	}
	if n >= 3 {
		for i := 0; i < n3; i++ {
			g.B(n0-n3-1-i, n1+n3+i, 16, true)
		}
	}
	for i := 0; i < n1; i++ {
		g.H(i, n0-1-i, false)
	}
}

func (g *gen) adstIn(n int) {
	g.permute(1<<n, func(i int) int {
		if i&1 != 0 {
			return i - 1
		}
		return 1<<n - 1 - i
	})
}

func (g *gen) adstOut(n int) {
	g.permute(1<<n, func(i int) int {
		if n == 4 {
			a, b, c, d := i>>3&1, i>>2&1, i>>1&1, i&1
			return 8*(d^c) + 4*(c^b) + 2*(b^a) + a
		}
		a, b, c := i>>2&1, i>>1&1, i&1
		return 4*(c^b) + 2*(b^a) + a
	})
}

func (g *gen) adst8() {
	g.adstIn(3)
	for i := 0; i < 4; i++ {
		g.SB(2*i, 1+2*i, 30-8*i)
	}
	for i := 0; i < 4; i++ {
		g.SH(i, 4+i)
	}
	g.block(func() {
		for i := 0; i < 2; i++ {
			g.SB(4+3*i, 5+i, 24-16*i)
		}
		for i := 0; i < 2; i++ {
			g.SH(4+i, 6+i)
		}
	})
	for i := 0; i < 2; i++ {
		g.H(i, 2+i, false)
	}
	for i := 0; i < 2; i++ {
		g.B(2+4*i, 3+4*i, 16, true)
	}
	g.adstOut(3)
	for i := 0; i < 4; i++ {
		g.neg[1+2*i] = true
	}
}

func (g *gen) adst16() {
	g.adstIn(4)
	for i := 0; i < 8; i++ {
		g.SB(2*i, 1+2*i, 31-4*i)
	}
	for i := 0; i < 8; i++ {
		g.SH(i, 8+i)
	}
	g.block(func() {
		for i := 0; i < 4; i++ {
			g.SB(8+2*i, 9+2*i, 28-16*i)
		}
		for i := 0; i < 4; i++ {
			g.SH(8+i, 12+i)
		}
	})
	for i := 0; i < 4; i++ {
		g.H(i, 4+i, false)
	}
	g.block(func() {
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				g.SB(4+8*i+3*j, 5+8*i+j, 24-16*j)
			}
		}
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				g.SH(4+8*j+i, 6+8*j+i)
			}
		}
	})
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			g.H(8*j+i, 2+8*j+i, false)
		}
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			g.B(2+4*j+8*i, 3+4*j+8*i, 48+64*(i^j), false)
		}
	}
	g.adstOut(4)
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			g.neg[1+12*j+2*i] = true
		}
	}
}

func (g *gen) block(f func()) {
	g.w.WriteString("{\n")
	f()
	g.w.WriteString("}\n")
}

func (g *gen) function(name string, n int, f func()) {
	size := 1 << n
	g.name, g.neg = make([]int, size), make([]bool, size)
	for i := range g.name {
		g.name[i] = i
	}
	fmt.Fprintf(&g.w, "\n// %s transforms the %d numbers of t that are step apart.\n", name, size)
	fmt.Fprintf(&g.w, "func %s[T int32 | int64](t []T, step int) {\n_ = t[%d*step]\n", name, size-1)
	for i := 0; i < size; i++ {
		fmt.Fprintf(&g.w, "x%d := t[%d*step]\n", i, i)
	}
	f()
	for i := 0; i < size; i++ {
		sign := ""
		if g.neg[i] {
			sign = "-"
		}
		fmt.Fprintf(&g.w, "t[%d*step] = %sx%d\n", i, sign, g.name[i])
	}
	g.w.WriteString("}\n")
}

func main() {
	g := new(gen)
	g.w.WriteString("// Code generated by gen_itx.go; DO NOT EDIT.\n\npackage vp9\n")
	for n := 2; n <= 5; n++ {
		g.function(fmt.Sprintf("idct%d", 1<<n), n, func() {
			g.permute(1<<n, func(i int) int { return brev(n, i) })
			g.dct(n)
		})
	}
	g.function("iadst8", 3, g.adst8)
	g.function("iadst16", 4, g.adst16)
	src, err := format.Source(g.w.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("itx_gen.go", src, 0o644); err != nil {
		log.Fatal(err)
	}
}
