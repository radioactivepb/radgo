//go:build ignore

// This program writes itx_gen.go: the inverse DCTs and ADSTs of the
// specification (7.13.2) with their loops unrolled. The functions dct, adst8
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

func cos128(angle int) int { return int(math.Round(4096 * math.Cos(float64(angle)*math.Pi/128))) }
func sin128(angle int) int { return int(math.Round(4096 * math.Sin(float64(angle)*math.Pi/128))) }

func (g *gen) B(a, b, angle int, flip bool) {
	c, s := cos128(angle), sin128(angle)
	x, y := g.name[a], g.name[b]
	term := func(k1, v1, k2, v2 int) string {
		if k1 == k2 {
			return fmt.Sprintf("((x%d+x%d)*%d+2048)>>12", v1, v2, k1)
		}
		if k1 == -k2 {
			return fmt.Sprintf("((x%d-x%d)*%d+2048)>>12", v1, v2, k1)
		}
		return fmt.Sprintf("(x%d*%d+x%d*%d+2048)>>12", v1, k1, v2, k2)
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
	fmt.Fprintf(&g.w, "x%d, x%d = max(lo, min(hi, x%d+x%d)), max(lo, min(hi, x%d-x%d))\n", x, y, x, y, x, y)
}

func (g *gen) permute(n int, f func(i int) int) {
	old := append([]int(nil), g.name...)
	for i := 0; i < n; i++ {
		g.name[i] = old[f(i)]
	}
}

func (x *gen) dct(n int) {
	x.permute(1<<n, func(i int) int { return brev(n, i) })
	if n == 6 {
		for i := 0; i < 16; i++ {
			x.B(32+i, 63-i, 63-4*brev(4, i), false)
		}
	}
	if n >= 5 {
		for i := 0; i < 8; i++ {
			x.B(16+i, 31-i, 6+(brev(3, 7-i)<<3), false)
		}
	}
	if n == 6 {
		for i := 0; i < 16; i++ {
			x.H(32+i*2, 33+i*2, i&1 != 0)
		}
	}
	if n >= 4 {
		for i := 0; i < 4; i++ {
			x.B(8+i, 15-i, 12+(brev(2, 3-i)<<4), false)
		}
	}
	if n >= 5 {
		for i := 0; i < 8; i++ {
			x.H(16+2*i, 17+2*i, i&1 != 0)
		}
	}
	if n == 6 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 2; j++ {
				x.B(62-i*4-j, 33+i*4+j, 60-16*brev(2, i)+64*j, true)
			}
		}
	}
	if n >= 3 {
		for i := 0; i < 2; i++ {
			x.B(4+i, 7-i, 56-32*i, false)
		}
	}
	if n >= 4 {
		for i := 0; i < 4; i++ {
			x.H(8+2*i, 9+2*i, i&1 != 0)
		}
	}
	if n >= 5 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				x.B(30-4*i-j, 17+4*i+j, 24+(j<<6)+((1-i)<<5), true)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			for j := 0; j < 2; j++ {
				x.H(32+i*4+j, 35+i*4-j, i&1 != 0)
			}
		}
	}
	for i := 0; i < 2; i++ {
		x.B(2*i, 2*i+1, 32+16*i, i == 0)
	}
	if n >= 3 {
		for i := 0; i < 2; i++ {
			x.H(4+2*i, 5+2*i, i != 0)
		}
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			x.B(14-i, 9+i, 48+64*i, true)
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 2; j++ {
				x.H(16+4*i+j, 19+4*i-j, i&1 != 0)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 4; j++ {
				x.B(61-i*8-j, 34+i*8+j, 56-i*32+(j>>1)*64, true)
			}
		}
	}
	for i := 0; i < 2; i++ {
		x.H(i, 3-i, false)
	}
	if n >= 3 {
		x.B(6, 5, 32, true)
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				x.H(8+4*i+j, 11+4*i-j, i != 0)
			}
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			x.B(29-i, 18+i, 48+(i>>1)*64, true)
		}
	}
	if n == 6 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				x.H(32+8*i+j, 39+8*i-j, i&1 != 0)
			}
		}
	}
	if n >= 3 {
		for i := 0; i < 4; i++ {
			x.H(i, 7-i, false)
		}
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			x.B(13-i, 10+i, 32, true)
		}
	}
	if n >= 5 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 4; j++ {
				x.H(16+i*8+j, 23+i*8-j, i != 0)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			a := 112
			if i < 4 {
				a = 48
			}
			x.B(59-i, 36+i, a, true)
		}
	}
	if n >= 4 {
		for i := 0; i < 8; i++ {
			x.H(i, 15-i, false)
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			x.B(27-i, 20+i, 32, true)
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			x.H(32+i, 47-i, false)
			x.H(48+i, 63-i, true)
		}
	}
	if n >= 5 {
		for i := 0; i < 16; i++ {
			x.H(i, 31-i, false)
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			x.B(55-i, 40+i, 32, true)
		}
	}
	if n == 6 {
		for i := 0; i < 32; i++ {
			x.H(i, 63-i, false)
		}
	}
}

func (x *gen) adstInPerm(n int) {
	x.permute(1<<n, func(i int) int {
		if i&1 != 0 {
			return i - 1
		}
		return 1<<n - i - 1
	})
}

func (x *gen) adstOutPerm(n int) {
	x.permute(1<<n, func(i int) int {
		a := (i >> 3) & 1
		b := ((i >> 2) & 1) ^ ((i >> 3) & 1)
		c := ((i >> 1) & 1) ^ ((i >> 2) & 1)
		d := (i & 1) ^ ((i >> 1) & 1)
		return ((d << 3) | (c << 2) | (b << 1) | a) >> (4 - n)
	})
	for i := 1; i < 1<<n; i += 2 {
		x.neg[i] = true
	}
}

func (x *gen) adst8() {
	x.adstInPerm(3)
	for i := 0; i < 4; i++ {
		x.B(2*i, 2*i+1, 60-16*i, true)
	}
	for i := 0; i < 4; i++ {
		x.H(i, 4+i, false)
	}
	for i := 0; i < 2; i++ {
		x.B(4+3*i, 5+i, 48-32*i, true)
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			x.H(4*j+i, 2+4*j+i, false)
		}
	}
	for i := 0; i < 2; i++ {
		x.B(2+4*i, 3+4*i, 32, true)
	}
	x.adstOutPerm(3)
}

func (x *gen) adst16() {
	x.adstInPerm(4)
	for i := 0; i < 8; i++ {
		x.B(2*i, 2*i+1, 62-8*i, true)
	}
	for i := 0; i < 8; i++ {
		x.H(i, 8+i, false)
	}
	for i := 0; i < 2; i++ {
		x.B(8+2*i, 9+2*i, 56-32*i, true)
		x.B(13+2*i, 12+2*i, 8+32*i, true)
	}
	for i := 0; i < 4; i++ {
		for j := 0; j < 2; j++ {
			x.H(8*j+i, 4+8*j+i, false)
		}
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			x.B(4+8*j+3*i, 5+8*j+i, 48-32*i, true)
		}
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 4; j++ {
			x.H(4*j+i, 2+4*j+i, false)
		}
	}
	for i := 0; i < 4; i++ {
		x.B(2+4*i, 3+4*i, 32, true)
	}
	x.adstOutPerm(4)
}

func main() {
	var out bytes.Buffer
	out.WriteString("// Code generated by gen_itx.go; DO NOT EDIT.\n\npackage av1\n")
	emit := func(name string, size int, f func(*gen)) {
		g := &gen{name: make([]int, size), neg: make([]bool, size)}
		for i := range g.name {
			g.name[i] = i
		}
		f(g)
		fmt.Fprintf(&out, "\n// %s is the inverse transform of the %d numbers of t, with sums kept\n// between lo and hi.\nfunc %s(t *[64]int32, lo, hi int64) {\n", name, size, name)
		for i := 0; i < size; i++ {
			fmt.Fprintf(&out, "x%d := int64(t[%d])\n", i, i)
		}
		out.Write(g.w.Bytes())
		for i := 0; i < size; i++ {
			sign := ""
			if g.neg[i] {
				sign = "-"
			}
			fmt.Fprintf(&out, "t[%d] = int32(%sx%d)\n", i, sign, g.name[i])
		}
		out.WriteString("}\n")
	}
	for n := 2; n <= 6; n++ {
		emit(fmt.Sprintf("idct%d", 1<<n), 1<<n, func(g *gen) { g.dct(n) })
	}
	emit("iadst8", 8, (*gen).adst8)
	emit("iadst16", 16, (*gen).adst16)
	b, err := format.Source(out.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("itx_gen.go", b, 0o666); err != nil {
		log.Fatal(err)
	}
}
