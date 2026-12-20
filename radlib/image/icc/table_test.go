package icc

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// refParametric evaluates the ICC.1 parametricCurveType functions (ICC.1:2010
// section 10.18, table 65) straight from the specification. Function types
// are the file's 0 to 4; the package numbers them 1 to 5.
func refParametric(fn int, p []float64, x float64) float64 {
	g := p[0]
	switch fn {
	case 0:
		return math.Pow(x, g)
	case 1: // CIE 122-1966: Y = (aX+b)^g for X >= -b/a, else 0
		a, b := p[1], p[2]
		if x >= -b/a {
			return math.Pow(a*x+b, g)
		}
		return 0
	case 2: // IEC 61966-3: Y = (aX+b)^g + c for X >= -b/a, else c
		a, b, c := p[1], p[2], p[3]
		if x >= -b/a {
			return math.Pow(a*x+b, g) + c
		}
		return c
	case 3: // IEC 61966-2.1 (sRGB): Y = (aX+b)^g for X >= d, else cX
		a, b, c, d := p[1], p[2], p[3], p[4]
		if x >= d {
			return math.Pow(a*x+b, g)
		}
		return c * x
	default: // Y = (aX+b)^g + e for X >= d, else cX + f
		a, b, c, d, e, f := p[1], p[2], p[3], p[4], p[5], p[6]
		if x >= d {
			return math.Pow(a*x+b, g) + e
		}
		return c*x + f
	}
}

func TestParametricCurves(t *testing.T) {
	srgb := []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.04045}
	tests := []struct {
		name string
		fn   int
		p    []float64
	}{
		{"gamma 2.2", 0, []float64{2.2}},
		{"gamma 1 is identity", 0, []float64{1}},
		{"CIE 122-1966", 1, []float64{2, 0.5, 0.25}},
		{"IEC 61966-3", 2, []float64{2.2, 0.8, 0.1, 0.05}},
		{"sRGB", 3, srgb},
		{"full form", 4, []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.04045, 0.02, 0.01}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &curve{typ: tt.fn + 1}
			copy(c.p[:], tt.p)
			for i := 0; i <= 200; i++ {
				x := float64(i) / 200
				got, want := c.eval(x), refParametric(tt.fn, tt.p, x)
				if math.Abs(got-want) > 1e-12 {
					t.Fatalf("eval(%v) = %v, want %v", x, got, want)
				}
			}
		})
	}
	// Known values of the sRGB transfer function (IEC 61966-2.1).
	c := &curve{typ: 4}
	copy(c.p[:], srgb)
	for x, want := range map[float64]float64{0: 0, 0.04: 0.04 / 12.92, 0.5: 0.21404114048223255, 1: 1} {
		if got := c.eval(x); math.Abs(got-want) > 1e-6 {
			t.Errorf("sRGB(%v) = %v, want %v", x, got, want)
		}
	}
}

// TestParametricInverse checks that the inverse types undo the forward
// types over the range where the forward function is invertible.
func TestParametricInverse(t *testing.T) {
	srgb := []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.04045}
	tests := []struct {
		name string
		fn   int
		p    []float64
		lo   float64 // smallest input to try (the flat part of types 1 and 2 is not invertible)
	}{
		{"gamma", 0, []float64{2.2}, 0},
		{"CIE 122-1966", 1, []float64{2, 0.5, 0.25}, 0},
		{"IEC 61966-3", 2, []float64{2.2, 0.8, 0.1, 0.05}, 0.2},
		{"sRGB", 3, srgb, 0},
		{"full form", 4, []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.04045, 0.02, 0.01}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &curve{typ: tt.fn + 1}
			copy(c.p[:], tt.p)
			inv := c.reverse()
			if inv.typ != -c.typ {
				t.Fatalf("reverse type = %d, want %d", inv.typ, -c.typ)
			}
			for i := 0; i <= 100; i++ {
				x := tt.lo + (1-tt.lo)*float64(i)/100
				if got := inv.eval(c.eval(x)); math.Abs(got-x) > 1e-6 {
					t.Fatalf("inverse(eval(%v)) = %v", x, got)
				}
			}
		})
	}
}

func TestParametricEdgeCases(t *testing.T) {
	tests := []struct {
		name string
		c    *curve
		in   float64
		want float64
	}{
		{"gamma of negative input", gammaCurve(2.2), -0.5, 0},
		{"gamma 1 passes negatives through", gammaCurve(1), -0.5, -0.5},
		{"gamma 0 inverse is infinite, clamped", &curve{typ: -1}, 0.5, plusInf},
		{"CIE 122 below its knee is 0", &curve{typ: 2, p: [7]float64{2, 0.5, 0.25}}, -0.6, 0},
		{"unsupported function type is 0", &curve{typ: 99}, 0.5, 0},
		{"huge input is clamped", gammaCurve(1), 1e30, minusInf},
	}
	for _, tt := range tests {
		if got := tt.c.eval(tt.in); got != tt.want {
			t.Errorf("%s: eval(%v) = %v, want %v", tt.name, tt.in, got, tt.want)
		}
	}
}

// TestTableCurve checks 16-bit table lookups against exact linear
// interpolation and the reverse of a table curve.
func TestTableCurve(t *testing.T) {
	ident := tableCurve([]uint16{0, 65535})
	for _, x := range []float64{0, 0.25, 0.5, 0.999, 1} {
		if got := ident.eval(x); math.Abs(got-x) > 1.0/65535 {
			t.Errorf("identity table eval(%v) = %v", x, got)
		}
	}
	// Three points 0, 0.8, 1: halfway along the first segment is 0.4.
	c := tableCurve([]uint16{0, 52428, 65535})
	for x, want := range map[float64]float64{0: 0, 0.25: 0.4, 0.5: 0.8, 0.75: 0.9, 1: 1} {
		if got := c.eval(x); math.Abs(got-want) > 2.0/65535 {
			t.Errorf("eval(%v) = %v, want %v", x, got, want)
		}
	}
	// Out-of-range input saturates at the ends.
	if got := c.eval(-3); got != 0 {
		t.Errorf("eval(-3) = %v", got)
	}
	if got := c.eval(3); got != 1 {
		t.Errorf("eval(3) = %v", got)
	}
	// table16 of a parametric curve: 4096 samples, or 2 for gamma 1.
	if n := len(gammaCurve(2.2).table16()); n != 4096 {
		t.Errorf("gamma 2.2 table has %d entries", n)
	}
	if got := gammaCurve(1).table16(); len(got) != 2 || got[0] != 0 || got[1] != 65535 {
		t.Errorf("gamma 1 table = %v", got)
	}
	g := gammaCurve(2.2).table16()
	if g[0] != 0 || g[len(g)-1] != 65535 {
		t.Errorf("gamma table ends %d, %d", g[0], g[len(g)-1])
	}
	for i := 1; i < len(g); i++ {
		if g[i] < g[i-1] {
			t.Fatalf("gamma table decreases at %d", i)
		}
	}
	// Reversing the table of a gamma curve undoes it.
	rev := tableCurve(g).reverse()
	for _, x := range []float64{0.1, 0.3, 0.5, 0.9} {
		if got := rev.eval(c2(g, x)); math.Abs(got-x) > 0.002 {
			t.Errorf("reverse(table(%v)) = %v", x, got)
		}
	}
	// A descending table reverses to a descending table.
	d := tableCurve([]uint16{65535, 0}).reverse()
	if got := d.eval(0.25); math.Abs(got-0.75) > 0.001 {
		t.Errorf("reverse of a descending table at 0.25 = %v, want 0.75", got)
	}
}

func c2(table []uint16, x float64) float64 { return tableCurve(table).eval(x) }

// TestCLUTLinear fills grids of 1 to 4 inputs with an affine function and
// checks that interpolation reproduces it between the grid points (an
// affine function is reproduced exactly by linear, trilinear and
// tetrahedral interpolation, up to 16-bit rounding).
func TestCLUTLinear(t *testing.T) {
	grids := [][]int{{2}, {5}, {3, 4}, {2, 2}, {3, 3, 3}, {5, 2, 4}, {2, 3, 2, 3}, {3, 3, 3, 3}}
	for _, grid := range grids {
		for _, trilinear := range []bool{false, true} {
			n := len(grid)
			if trilinear && n != 3 {
				continue
			}
			t.Run(fmt.Sprintf("grid%v/trilinear=%v", grid, trilinear), func(t *testing.T) {
				// out0 is the mean of the inputs, out1 falls with the first, out2 is constant.
				f := func(u []float64) [3]float64 {
					var s float64
					for _, v := range u {
						s += v
					}
					return [3]float64{s / float64(len(u)), 1 - u[0], 0.25}
				}
				var table []uint16
				idx := make([]int, n)
				var fill func(d int)
				fill = func(d int) {
					if d == n {
						u := make([]float64, n)
						for j := range u {
							u[j] = float64(idx[j]) / float64(grid[j]-1)
						}
						for _, v := range f(u) {
							table = append(table, uint16(math.Round(v*65535)))
						}
						return
					}
					for i := 0; i < grid[d]; i++ {
						idx[d] = i
						fill(d + 1)
					}
				}
				fill(0)
				c := newCLUT(grid, n, 3, table)
				c.trilinear = trilinear
				rng := rand.New(rand.NewPCG(1, uint64(n)))
				check := func(in []uint16) {
					t.Helper()
					var out [3]uint16
					c.eval16(in, out[:])
					u := make([]float64, n)
					for j := range u {
						u[j] = float64(in[j]) / 65535
					}
					for o, want := range f(u) {
						if d := math.Abs(float64(out[o]) - want*65535); d > 3 {
							t.Fatalf("in %v: output %d = %d, want %.1f", in, o, out[o], want*65535)
						}
					}
				}
				for _, corner := range []uint16{0, 0xffff} {
					in := make([]uint16, n)
					for j := range in {
						in[j] = corner
					}
					check(in)
				}
				for i := 0; i < 300; i++ {
					in := make([]uint16, n)
					for j := range in {
						in[j] = uint16(rng.IntN(65536))
					}
					check(in)
				}
			})
		}
	}
}

func TestInterpHelpers(t *testing.T) {
	// toFixedDomain maps 0..65535*dom onto 16.16 fixed point: the top of the range is exactly 1.0 * dom.
	for _, tt := range []struct{ in, want int32 }{{0, 0}, {65535, 65536}, {65535 * 4, 4 * 65536}} {
		if got := toFixedDomain(tt.in); got != tt.want {
			t.Errorf("toFixedDomain(%d) = %d, want %d", tt.in, got, tt.want)
		}
	}
	tab := []uint16{0, 1000, 5000}
	for v, want := range map[uint16]uint16{0: 0, 0x8000: 1000, 0xffff: 5000, 0x4000: 500} {
		if got := lerp1D(tab, v); absDiff(got, want) > 1 {
			t.Errorf("lerp1D(%#x) = %d, want %d", v, got, want)
		}
	}
	if got := lerp1D([]uint16{42}, 123); got != 42 {
		t.Errorf("one-entry table = %d", got)
	}
	for _, tt := range []struct{ a, l, h int32 }{{0, 100, 900}, {0x8000, 100, 900}, {0xffff, 100, 900}, {0x4000, 900, 100}} {
		want := float64(tt.l) + float64(tt.h-tt.l)*float64(tt.a)/65536
		if got := lerpRound(tt.a, tt.l, tt.h); math.Abs(float64(got)-want) > 1 {
			t.Errorf("lerpRound(%d, %d, %d) = %d, want about %.1f", tt.a, tt.l, tt.h, got, want)
		}
	}
}

func absDiff(a, b uint16) uint16 {
	if a > b {
		return a - b
	}
	return b - a
}
