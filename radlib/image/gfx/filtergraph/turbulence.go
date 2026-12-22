package filtergraph

import "math"

// This file implements feTurbulence after the reference code in the
// Filter Effects 1 and SVG 1.1 specifications. It includes material
// derived from Filter Effects Module Level 1
// (https://www.w3.org/TR/filter-effects-1/). Copyright © 2011 World Wide
// Web Consortium. https://www.w3.org/copyright/software-license-2023/
// (NOTICE, section 18).

const (
	turbBSize   = 0x100
	turbBM      = 0xff
	turbPerlinN = 0x1000
	randM       = 2147483647
	randA       = 16807
	randQ       = 127773 // randM / randA
	randR       = 2836   // randM % randA
)

// turbState is the lattice and gradients for one seed.
type turbState struct {
	lattice  [turbBSize + turbBSize + 2]int
	gradient [4][turbBSize + turbBSize + 2][2]float64
}

// stitchInfo is kept in float64: the C code's ints would overflow for
// large tiles at high octaves, and Go's out-of-range float-to-int
// conversions differ between platforms.
type stitchInfo struct {
	width, height, wrapX, wrapY float64
}

// latticeIndex returns the integer part of t (truncated, as C's (int) cast
// does) masked to the lattice, and the fraction, without converting an
// out-of-range float to int.
func latticeIndex(t float64) (int, float64) {
	ti := math.Trunc(t)
	if ti > -(1<<31) && ti < 1<<31 {
		// The common case, without the slow Mod: the low bits of a
		// two's complement integer are those of its remainder by 65536.
		return int(int32(ti)) & turbBM, t - ti
	}
	return int(int64(math.Mod(ti, 65536))) & turbBM, t - ti
}

func setupSeed(s int64) int64 {
	if s <= 0 {
		s = -(s % (randM - 1)) + 1
	}
	if s > randM-1 {
		s = randM - 1
	}
	return s
}

func random(s int64) int64 {
	r := randA*(s%randQ) - randR*(s/randQ)
	if r <= 0 {
		r += randM
	}
	return r
}

func newTurbState(seed int64) *turbState {
	t := &turbState{}
	seed = setupSeed(seed)
	var i int
	for k := 0; k < 4; k++ {
		for i = 0; i < turbBSize; i++ {
			t.lattice[i] = i
			for j := 0; j < 2; j++ {
				seed = random(seed)
				t.gradient[k][i][j] = float64(seed%(turbBSize+turbBSize)-turbBSize) / turbBSize
			}
			g := &t.gradient[k][i]
			s := math.Sqrt(g[0]*g[0] + g[1]*g[1])
			if s != 0 {
				g[0] /= s
				g[1] /= s
			}
		}
	}
	for i--; i > 0; i-- {
		k := t.lattice[i]
		seed = random(seed)
		j := int(seed % turbBSize)
		t.lattice[i] = t.lattice[j]
		t.lattice[j] = k
	}
	for i = 0; i < turbBSize+2; i++ {
		t.lattice[turbBSize+i] = t.lattice[i]
		for k := 0; k < 4; k++ {
			t.gradient[k][turbBSize+i] = t.gradient[k][i]
		}
	}
	return t
}

func sCurve(t float64) float64     { return t * t * (3 - 2*t) }
func lerp(t, a, b float64) float64 { return a + t*(b-a) }

func (t *turbState) noise2(ch int, vx, vy float64, st *stitchInfo) float64 {
	bx0, rx0 := latticeIndex(vx + turbPerlinN)
	bx1 := (bx0 + 1) & turbBM
	rx1 := rx0 - 1
	by0, ry0 := latticeIndex(vy + turbPerlinN)
	by1 := (by0 + 1) & turbBM
	ry1 := ry0 - 1
	if st != nil {
		wrap := func(b int, at, size float64) int {
			if float64(b) >= at {
				// Only the low bits matter after masking.
				return int(int64(math.Mod(float64(b)-size, 65536)))
			}
			return b
		}
		bx0 = wrap(bx0, st.wrapX, st.width)
		bx1 = wrap(bx1, st.wrapX, st.width)
		by0 = wrap(by0, st.wrapY, st.height)
		by1 = wrap(by1, st.wrapY, st.height)
	}
	bx0 &= turbBM
	bx1 &= turbBM
	by0 &= turbBM
	by1 &= turbBM
	i := t.lattice[bx0]
	j := t.lattice[bx1]
	b00 := t.lattice[i+by0]
	b10 := t.lattice[j+by0]
	b01 := t.lattice[i+by1]
	b11 := t.lattice[j+by1]
	sx := sCurve(rx0)
	sy := sCurve(ry0)
	g := &t.gradient[ch]
	u := rx0*g[b00][0] + ry0*g[b00][1]
	v := rx1*g[b10][0] + ry0*g[b10][1]
	a := lerp(sx, u, v)
	u = rx0*g[b01][0] + ry1*g[b01][1]
	v = rx1*g[b11][0] + ry1*g[b11][1]
	b := lerp(sx, u, v)
	return lerp(sy, a, b)
}

// turbulence sums the octaves for one channel at a point. tile is the
// stitching tile (x, y, w, h) in user units.
func (t *turbState) turbulence(ch int, px, py, fx, fy float64, octaves int, fractal, stitch bool, tile [4]float64) float64 {
	var st *stitchInfo
	var info stitchInfo
	if stitch {
		adjust := func(f, size float64) float64 {
			if f == 0 {
				return f
			}
			lo := math.Floor(size*f) / size
			hi := math.Ceil(size*f) / size
			if f/lo < hi/f {
				return lo
			}
			return hi
		}
		fx = adjust(fx, tile[2])
		fy = adjust(fy, tile[3])
		st = &info
		info.width = math.Trunc(tile[2]*fx + 0.5)
		info.wrapX = math.Trunc(tile[0]*fx + turbPerlinN + info.width)
		info.height = math.Trunc(tile[3]*fy + 0.5)
		info.wrapY = math.Trunc(tile[1]*fy + turbPerlinN + info.height)
	}
	sum := 0.0
	vx, vy := px*fx, py*fy
	ratio := 1.0
	for o := 0; o < octaves; o++ {
		n := t.noise2(ch, vx, vy, st)
		if fractal {
			sum += n / ratio
		} else {
			sum += math.Abs(n) / ratio
		}
		vx *= 2
		vy *= 2
		ratio *= 2
		if st != nil {
			info.width *= 2
			info.wrapX = 2*info.wrapX - turbPerlinN
			info.height *= 2
			info.wrapY = 2*info.wrapY - turbPerlinN
		}
	}
	return sum
}

func (Turbulence) arity() int { return 0 }

func (op Turbulence) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	oct := min(max(op.Octaves, 0), MaxTurbulenceOctaves)
	if err := c.charge(float64(oct)*55 + 20); err != nil {
		return nil, err
	}
	out, err := c.alloc(n.node.LinearRGB)
	if err != nil {
		return nil, err
	}
	fx, fy := op.BaseFreqX, op.BaseFreqY
	if !(fx >= 0 && fy >= 0) || math.IsInf(fx, 0) || math.IsInf(fy, 0) || math.IsNaN(op.Seed) || n.sub.Empty() {
		return out, nil
	}
	seed := math.Trunc(math.Max(-1e15, math.Min(1e15, op.Seed)))
	if err := c.chargeN(1, 50000); err != nil { // the tables
		return nil, err
	}
	ts := newTurbState(int64(seed))
	xf := c.xf
	user := func(x, y float64) (float64, float64) { return (x - xf.E) / xf.A, (y - xf.F) / xf.D }
	// The stitching tile is the subregion, in user units.
	x0, y0 := user(float64(n.sub.Min.X), float64(n.sub.Min.Y))
	x1, y1 := user(float64(n.sub.Max.X), float64(n.sub.Max.Y))
	tile := [4]float64{math.Min(x0, x1), math.Min(y0, y1), math.Abs(x1 - x0), math.Abs(y1 - y0)}
	for y := n.sub.Min.Y; y < n.sub.Max.Y; y++ {
		for x := n.sub.Min.X; x < n.sub.Max.X; x++ {
			ux, uy := user(float64(x), float64(y))
			var v [4]uint8
			for ch := 0; ch < 4; ch++ {
				s := ts.turbulence(ch, ux, uy, fx, fy, oct, op.Fractal, op.Stitch, tile)
				if op.Fractal {
					s = (s*255 + 255) / 2
				} else {
					s *= 255
				}
				v[ch] = clamp255(s)
			}
			i := (y*c.w + x) * 4
			a := v[3]
			out.pix[i], out.pix[i+1], out.pix[i+2], out.pix[i+3] = premul(v[2], a), premul(v[1], a), premul(v[0], a), a
		}
	}
	return out, nil
}
