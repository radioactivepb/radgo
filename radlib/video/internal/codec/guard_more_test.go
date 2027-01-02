//go:build linux && (amd64 || arm64) && !purego

package codec

import (
	"fmt"
	"math/rand"
	"testing"
)

// The kernels that have tests of their own for what they compute, between guard
// pages: f is called on ordinary memory too, for the results.
func guardAlone(t *testing.T, name string, margin int, bufs [][]uint16, f func(b [][]uint16)) {
	t.Helper()
	c := &kernelCase{name: name, bufs: bufs, asm: f, gen: f}
	for _, end := range []bool{false, true} {
		if err := c.run(end, 0, margin); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGuardMix(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	for _, h := range guardHeights() {
		for w := 1; w <= 64; w += 1 + w/20*3 {
			ds, as, bs := w+r.Intn(20), w+r.Intn(20), w+r.Intn(20)
			name := fmt.Sprintf("%dx%d, strides %d %d %d", w, h, ds, as, bs)
			bufs := [][]uint16{noise(r, (h-1)*ds+w, 0, 255), noise(r, (h-1)*as+w, -1<<14, 1<<14), noise(r, (h-1)*bs+w, -1<<14, 1<<14)}
			guardAlone(t, "Average "+name, 0, bufs, func(b [][]uint16) {
				Average(b[0], ds, b[1], as, b[2], bs, w, h, 16384, 5, 1023)
			})
			guardAlone(t, "DifferenceMask "+name, 0, bufs, func(b [][]uint16) {
				DifferenceMask(b[0], ds, b[1], as, b[2], bs, w, h, 8, 8, h&1 != 0)
			})
			guardAlone(t, "Prepare "+name, 0, bufs[:2], func(b [][]uint16) {
				Prepare(b[0], ds, b[1], as, w, h, 4, -8192)
			})
		}
	}
}

func TestGuardEdges(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	for i := range 6000 {
		f, bd := EdgeFilter(i%3), 8+2*r.Intn(3)
		e, up := NewEdgeDepth(bd), bd-8
		edges := make([]Edge, EdgeGroup*(1+r.Intn(2)))
		most := 1 + r.Intn(2+b2(f != AV1Chroma))
		for k := range edges {
			level, limit := r.Intn(64), 1+r.Intn(63)
			if width := r.Intn(most + 1); width > 0 {
				edges[k] = NewEdge(width, limit<<up, (2*(level+2)+limit)<<up, level>>4<<up)
			}
		}
		reach, n := 4, 4*len(edges)
		if most == 3 {
			reach = 8
		}
		base, rough := r.Intn(200)<<up, 1+r.Intn(1<<r.Intn(bd))
		if i&1 == 0 {
			stride := n + r.Intn(20)
			guardAlone(t, fmt.Sprintf("edge %d above %d, up to width %d", f, n, most), 0,
				[][]uint16{noise(r, (2*reach-1)*stride+n, base, base+rough)}, func(b [][]uint16) {
					f.Above(b[0], reach*stride, stride, edges, &e)
				})
			continue
		}
		stride := 2*reach + r.Intn(20)
		guardAlone(t, fmt.Sprintf("edge %d left of %d, up to width %d", f, n, most), 0,
			[][]uint16{noise(r, (n-1)*stride+2*reach, base, base+rough)}, func(b [][]uint16) {
				f.Left(b[0], reach, stride, edges, &e)
			})
	}
}

func b2(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestGuardIntra(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	for i := range 1000 {
		w, h := 4<<(i%5), 4<<(i/5%5)
		ds, hi := w+r.Intn(20), int32(1023)
		edge := func(n int) []uint16 { return noise(r, n, 0, int(hi)) }
		weights := func(n int) []uint16 { return noise(r, n, 0, 255) }
		block := edge((h-1)*ds + w)
		name := fmt.Sprintf("%dx%d, stride %d", w, h, ds)
		guardAlone(t, "Fill "+name, 0, [][]uint16{block}, func(b [][]uint16) { Fill(b[0], ds, w, h, 7) })
		guardAlone(t, "AddFlat "+name, 0, [][]uint16{block}, func(b [][]uint16) { AddFlat(b[0], ds, w, h, 7, int(hi)) })
		guardAlone(t, "SpreadLeft "+name, EdgeSlack, [][]uint16{block, edge(h)}, func(b [][]uint16) {
			SpreadLeft(b[0], ds, b[1], w, h)
		})
		guardAlone(t, "TrueMotion "+name, EdgeSlack, [][]uint16{block, edge(w), edge(h)}, func(b [][]uint16) {
			TrueMotion(b[0], ds, b[1], b[2], 9, w, h, hi)
		})
		guardAlone(t, "Paeth "+name, EdgeSlack, [][]uint16{block, edge(w), edge(h)}, func(b [][]uint16) {
			Paeth(b[0], ds, b[1], b[2], 9, w, h)
		})
		guardAlone(t, "Smooth "+name, EdgeSlack, [][]uint16{block, edge(w), edge(h), weights(w), weights(h)}, func(b [][]uint16) {
			Smooth(b[0], ds, b[1], b[2], b[3], b[4], 9, 8, w, h)
		})
		guardAlone(t, "SmoothDown "+name, EdgeSlack, [][]uint16{block, edge(w), weights(h)}, func(b [][]uint16) {
			SmoothDown(b[0], ds, b[1], b[2], 9, w, h)
		})
		guardAlone(t, "SmoothAcross "+name, EdgeSlack, [][]uint16{block, edge(h), weights(w)}, func(b [][]uint16) {
			SmoothAcross(b[0], ds, b[1], b[2], 9, w, h)
		})
		if w <= LumaStride {
			guardAlone(t, "AddLuma "+name, 0, [][]uint16{block, noise(r, (h-1)*LumaStride+w, 0, 8*int(hi))}, func(b [][]uint16) {
				AddLuma(b[0], ds, b[1], w, h, 900, -5, hi)
			})
			subX, subY := b2(i&3 != 0), b2(i&3 > 1)
			ss := w<<subX + r.Intn(20)
			guardAlone(t, "ChromaLuma "+name, 0, [][]uint16{make([]uint16, (h-1)*LumaStride+w), edge((h<<subY-1)*ss + w<<subX)}, func(b [][]uint16) {
				ChromaLuma(b[0], b[1], ss, w, h, subX, subY)
			})
		}
		ts := h + r.Intn(20)
		guardAlone(t, "Transpose "+name, 0, [][]uint16{edge((w-1)*ts + h), block}, func(b [][]uint16) {
			Transpose(b[0], ts, b[1], ds, w, h)
		})
		n := RunLength(1 + r.Intn(64))
		guardAlone(t, fmt.Sprintf("Between %d", n), 0, [][]uint16{edge(n), edge(n), edge(n)}, func(b [][]uint16) {
			Between(b[0], b[1], b[2], n, 11)
		})
		n = 1 + r.Intn(140)
		src := edge(n + 4 + EdgeSlack)
		clear(src[n+4:]) // what comes of these isn't compared with anything
		guardAlone(t, fmt.Sprintf("Soften %d", n), 0, [][]uint16{edge(n + EdgeSlack), src}, func(b [][]uint16) {
			Soften(b[0], b[1], n, 2, 4, 4)
		})
		guardAlone(t, fmt.Sprintf("CdefDirection, stride %d", 4+ds), 0, [][]uint16{edge(7*(4+ds) + 8)}, func(b [][]uint16) {
			b[0][0], _ = func() (uint16, int) { d, v := CdefDirection(b[0], 4+ds, 2); return uint16(d), v }()
		})
	}
}

// TestSelfGuided compares the filter with its definition (7.17.3).
func TestSelfGuided(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	var s SelfGuided
	for i := range 300 {
		w, h := 1+r.Intn(64), 2*(1+r.Intn(32))
		ss, ds := w+6+r.Intn(20), w+r.Intn(20)
		p := SelfGuidedParams{Radius: [2]int{2, 1}, Epsilon: [2]int{12 + r.Intn(64), 4 + r.Intn(12)}, W0: r.Intn(128) - 96, W1: r.Intn(128) - 32, BitDepth: 8 + 2*r.Intn(3)}
		if off := i % 4; off < 2 {
			p.Radius[off] = 0
		}
		hi := 1<<p.BitDepth - 1
		base := r.Intn(hi)
		src := noise(r, (h+5)*ss+w+6+ReadMargin, base, min(hi, base+1<<r.Intn(p.BitDepth)))
		c := &kernelCase{
			name: fmt.Sprintf("SelfGuided %dx%d, %+v", w, h, p),
			bufs: [][]uint16{noise(r, (h-1)*ds+w, 0, hi), src},
			asm:  func(b [][]uint16) { s.Filter(b[0], ds, b[1], ss, w, h, &p) },
			gen:  func(b [][]uint16) { selfGuidedByDefinition(b[0], ds, b[1], ss, w, h, &p) },
		}
		for _, end := range []bool{false, true} {
			if err := c.run(end, 0, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func selfGuidedByDefinition(dst []uint16, ds int, src []uint16, ss, w, h int, p *SelfGuidedParams) {
	round := func(v, n int) int {
		if n == 0 {
			return v
		}
		return (v + 1<<(n-1)) >> n
	}
	at := func(x, y int) int { return int(src[(y+3)*ss+x+3]) }
	var out [2][]int
	for pass, radius := range p.Radius {
		out[pass] = make([]int, w*h)
		if radius == 0 {
			for i := range out[pass] {
				out[pass][i] = at(i%w, i/w) << 4
			}
			continue
		}
		n := (2*radius + 1) * (2*radius + 1)
		t := n * n * p.Epsilon[pass]
		scale := (1<<20 + t/2) / t
		stride := w + 2
		a, b := make([]int, stride*(h+2)), make([]int, stride*(h+2))
		for i := range a {
			x, y := i%stride-1, i/stride-1
			if pass == 0 && y&1 == 0 {
				continue
			}
			squares, sum := 0, 0
			for dy := -radius; dy <= radius; dy++ {
				for dx := -radius; dx <= radius; dx++ {
					c := at(x+dx, y+dy)
					squares, sum = squares+c*c, sum+c
				}
			}
			d := round(sum, p.BitDepth-8)
			z := round(max(0, round(squares, 2*(p.BitDepth-8))*n-d*d)*scale, 20)
			switch {
			case z >= 255:
				a[i] = 256
			case z == 0:
				a[i] = 1
			default:
				a[i] = (z<<8 + z/2) / (z + 1)
			}
			b[i] = round((256-a[i])*sum*((1<<12+n/2)/n), 12)
		}
		for i := range out[pass] {
			x, y := i%w, i/w
			sumA, sumB, shift := 0, 0, 5
			if pass == 0 && y&1 != 0 {
				shift = 4
			}
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					weight := 0
					switch {
					case pass == 1 && (dx == 0 || dy == 0):
						weight = 4
					case pass == 1:
						weight = 3
					case (y+dy)&1 == 0: // not computed
					case dx == 0:
						weight = 6
					default:
						weight = 5
					}
					k := (y+1+dy)*stride + x + 1 + dx
					sumA, sumB = sumA+weight*a[k], sumB+weight*b[k]
				}
			}
			out[pass][i] = round(sumA*at(x, y)+sumB, 8+shift-4)
		}
	}
	for y := range h {
		for x := range w {
			v := p.W1*at(x, y)<<4 + p.W0*out[0][y*w+x] + (128-p.W0-p.W1)*out[1][y*w+x]
			dst[y*ds+x] = uint16(max(0, min(1<<p.BitDepth-1, round(v, 11))))
		}
	}
}
