package codec

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// intraCase is a call for w x h samples and the same for one of its columns,
// which is never done with vectors.
type intraCase struct {
	name   string
	all    func(dst []uint16)
	column func(dst []uint16, x int)
}

func intraCases(r *rand.Rand, w, h, stride, bitDepth int) []intraCase {
	hi := int32(1)<<bitDepth - 1
	edge := func(n int) []uint16 {
		e := make([]uint16, n)
		for i := range e {
			e[i] = []uint16{0, uint16(hi), uint16(r.IntN(int(hi) + 1)), uint16(r.IntN(int(hi) + 1))}[r.IntN(4)]
		}
		return e
	}
	weights := func(n int) []uint16 {
		e := make([]uint16, n)
		for i := range e {
			e[i] = uint16(r.IntN(256))
		}
		return e
	}
	above, left, across, down := edge(w), edge(h), weights(w), weights(h)
	some := edge(3)
	luma := make([]uint16, h*LumaStride)
	for i := range luma {
		luma[i] = uint16(r.IntN(int(hi)+1)) * 8
	}
	mean, alpha := r.IntN(int(hi)+1)*8, r.IntN(33)-16
	cases := []intraCase{
		{"Fill", func(d []uint16) { Fill(d, stride, w, h, some[0]) },
			func(d []uint16, x int) { Fill(d, stride, 1, h, some[0]) }},
		{"SpreadLeft", func(d []uint16) { SpreadLeft(d, stride, left, w, h) },
			func(d []uint16, x int) { SpreadLeft(d, stride, left, 1, h) }},
		{"TrueMotion", func(d []uint16) { TrueMotion(d, stride, above, left, some[0], w, h, hi) },
			func(d []uint16, x int) { TrueMotion(d, stride, above[x:], left, some[0], 1, h, hi) }},
		{"Paeth", func(d []uint16) { Paeth(d, stride, above, left, some[0], w, h) },
			func(d []uint16, x int) { Paeth(d, stride, above[x:], left, some[0], 1, h) }},
		{"Smooth", func(d []uint16) { Smooth(d, stride, above, left, across, down, some[1], some[2], w, h) },
			func(d []uint16, x int) {
				Smooth(d, stride, above[x:], left, across[x:], down, some[1], some[2], 1, h)
			}},
		{"SmoothDown", func(d []uint16) { SmoothDown(d, stride, above, down, some[1], w, h) },
			func(d []uint16, x int) { SmoothDown(d, stride, above[x:], down, some[1], 1, h) }},
		{"SmoothAcross", func(d []uint16) { SmoothAcross(d, stride, left, across, some[1], w, h) },
			func(d []uint16, x int) { SmoothAcross(d, stride, left, across[x:], some[1], 1, h) }},
	}
	if w <= LumaStride {
		cases = append(cases, intraCase{"AddLuma", func(d []uint16) { AddLuma(d, stride, luma, w, h, mean, alpha, hi) },
			func(d []uint16, x int) { AddLuma(d, stride, luma[x:], 1, h, mean, alpha, hi) }})
	}
	return cases
}

func TestIntra(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for n := range 2000 {
		w, h := 4<<(n%5), 4<<r.IntN(5)
		stride := w + r.IntN(5)
		bitDepth := 8 + 2*(n/5%3)
		before := make([]uint16, h*stride)
		for i := range before {
			before[i] = uint16(r.IntN(1 << bitDepth))
		}
		for _, c := range intraCases(r, w, h, stride, bitDepth) {
			got, want := slices.Clone(before), slices.Clone(before)
			c.all(got)
			for x := range w {
				c.column(want[x:], x)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%s, %dx%d, stride %d, %d bits: differs", c.name, w, h, stride, bitDepth)
			}
		}
	}
}

// What the functions of an edge do, by their definitions.
func TestIntraEdges(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	samples := func(n, most int) []uint16 {
		s := make([]uint16, n)
		for i := range s {
			s[i] = uint16(r.IntN(most + 1))
			if r.IntN(3) == 0 {
				s[i] = uint16(most)
			}
		}
		return s
	}
	same := func(name string, got, want []uint16) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Fatalf("%s: %v, not %v", name, got, want)
		}
	}
	for range 2000 {
		n := RunLength(1 + r.IntN(64))
		a, b, weight := samples(n, 4095), samples(n, 4095), r.IntN(32)
		got, want := make([]uint16, n+1), make([]uint16, n+1)
		Between(got, a, b, n, weight)
		for i := range n {
			want[i] = uint16((int(a[i])*(32-weight) + int(b[i])*weight + 16) >> 5)
		}
		same(fmt.Sprintf("Between, %d by %d", n, weight), got, want)

		n = 1 + r.IntN(130)
		k := [][3]int{{0, 4, 8}, {0, 5, 6}, {2, 4, 4}}[r.IntN(3)]
		src := samples(n+4+EdgeSlack, 4095)
		got, want = make([]uint16, n+EdgeSlack), make([]uint16, n)
		Soften(got, src, n, k[0], k[1], k[2])
		for i := range n {
			want[i] = uint16((k[0]*int(src[i]+src[i+4]) + k[1]*int(src[i+1]+src[i+3]) + k[2]*int(src[i+2]) + 8) >> 4)
		}
		same(fmt.Sprintf("Soften, %d samples", n), got[:n], want)

		w, h := 4<<r.IntN(5), 4<<r.IntN(5)
		ss, ds := w+r.IntN(9), h+r.IntN(9)
		src = samples(h*ss, 4095)
		got, want = make([]uint16, w*ds), make([]uint16, w*ds)
		Transpose(got, ds, src, ss, w, h)
		for y := range h {
			for x := range w {
				want[x*ds+y] = src[y*ss+x]
			}
		}
		same(fmt.Sprintf("Transpose, %dx%d", w, h), got, want)
	}
}

// Widths of several vectors and a part of one too.
func TestAddFlat(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	for w := 4; w <= 64; w += 4 {
		for _, v := range []int{-300, -9, 0, 7, 300} {
			const h, stride = 4, 70
			got := make([]uint16, h*stride)
			for i := range got {
				got[i] = uint16(r.IntN(256))
			}
			want := slices.Clone(got)
			for i := range want {
				if i%stride < w {
					want[i] = uint16(max(0, min(255, int(want[i])+v)))
				}
			}
			AddFlat(got, stride, w, h, v, 255)
			if !slices.Equal(got, want) {
				t.Fatalf("width %d, %d added: differs", w, v)
			}
		}
	}
}

func TestRecursive(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	for range 500 {
		var taps [8][7]int8
		for i := range taps {
			for k := range taps[i] {
				taps[i][k] = int8(r.IntN(33) - 16)
			}
		}
		bitDepth := 8 + 2*r.IntN(3)
		hi := 1<<bitDepth - 1
		w, h := 4<<r.IntN(4), 4<<r.IntN(4)
		stride := w + 1 + r.IntN(4)
		got := make([]uint16, (h+1)*stride+8)
		for i := range got {
			got[i] = uint16(r.IntN(hi + 1))
		}
		want := slices.Clone(got)
		Recursive(got, stride, w, h, NewRecursiveTaps(&taps), int32(hi))
		for y := 1; y <= h; y += 2 {
			for x := 1; x <= w; x += 4 {
				up := want[(y-1)*stride+x-1:]
				from := [7]uint16{up[0], up[1], up[2], up[3], up[4], want[y*stride+x-1], want[(y+1)*stride+x-1]}
				for i := range taps {
					sum := 8
					for k, v := range from {
						sum += int(taps[i][k]) * int(v)
					}
					want[(y+i/4)*stride+x+i%4] = uint16(max(0, min(hi, sum>>4)))
				}
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%dx%d, stride %d, %d bits: differs", w, h, stride, bitDepth)
		}
	}
}

func TestChromaLuma(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	for n := range 500 {
		sub := [][2]int{{0, 0}, {1, 0}, {1, 1}}[n%3]
		w, h := 4*(1+r.IntN(8)), 4*(1+r.IntN(8))
		ss := w<<sub[0] + r.IntN(20)
		src := make([]uint16, h<<sub[1]*ss+ReadMargin)
		for i := range src {
			src[i] = uint16(r.IntN(4096))
		}
		got := make([]uint16, h*LumaStride)
		ChromaLuma(got, src, ss, w, h, sub[0], sub[1])
		for y := range h {
			for x := range w {
				sum := 0
				for dy := range 1 << sub[1] {
					for dx := range 1 << sub[0] {
						sum += int(src[(y<<sub[1]+dy)*ss+x<<sub[0]+dx])
					}
				}
				if want := uint16(sum * 8 >> (sub[0] + sub[1])); got[y*LumaStride+x] != want {
					t.Fatalf("%dx%d, %v, at %d, %d: %d, not %d", w, h, sub, x, y, got[y*LumaStride+x], want)
				}
			}
		}
	}
}
