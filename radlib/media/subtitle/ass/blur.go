package ass

import (
	"math"
	"runtime"
	"sync"
)

// This file follows libass' ass_blur.c (ISC licence, see NOTICE). A wide
// Gaussian blur is a few halvings with the kernel 1 5 10 10 5 1, one filter
// of 9 to 17 taps whose weights are fitted so that the whole comes closest to
// a Gaussian, and as many doublings. The steps grow the picture by what they
// reach, so nothing is cut off. Pixels are 0 to 0x4000 on the way.

type blurMethod struct {
	level, radius int
	coeff         [8]int32
}

func (b *blurMethod) grow() int { return (b.radius+4)<<b.level - 4 }

// blurred is the size that a line of n pixels has after the blur.
func (b *blurMethod) blurred(n int) int {
	return (n+(2*b.radius+9)<<b.level-5)&^(1<<b.level-1) - 4
}

func blurFilter(c []float64, n int, k *[4]float64) {
	p1, p2, p3 := c[1], c[2], c[3]
	for i := range n {
		v := c[i]*k[0] + (p1+c[i+1])*k[1] + (p2+c[i+2])*k[2] + (p3+c[i+3])*k[3]
		p3, p2, p1 = p2, p1, c[i]
		c[i] = v
	}
}

// blurCoeff solves the least squares problem for a filter of radius n.
func blurCoeff(mu *[8]float64, n int, r2, mul float64) {
	const w = 12096
	k := [4]float64{
		((3280.0/w*mul+1092.0/w)*mul+2520.0/w)*mul + 5204.0/w,
		((-2460.0/w*mul-273.0/w)*mul-210.0/w)*mul + 2943.0/w,
		((984.0/w*mul-546.0/w)*mul-924.0/w)*mul + 486.0/w,
		((-164.0/w*mul+273.0/w)*mul-126.0/w)*mul + 17.0/w,
	}
	var mf [17]float64
	copy(mf[:], k[:])
	blurFilter(mf[:], 7, &k)

	var vf [12]float64
	alpha := 0.5 / (r2 * mul)
	m := math.Exp(-alpha)
	m2, cur := m*m, math.Sqrt(alpha/math.Pi)
	vf[0] = cur
	cur *= m
	vf[1] = cur
	for i := 2; i < n+4; i++ {
		m *= m2
		cur *= m
		vf[i] = cur
	}
	blurFilter(vf[:], n+1, &k)

	var mat [8][8]float64
	for i := range n {
		mat[i][i] = mf[2*i+2] + 3*mf[0] - 4*mf[i+1]
		for j := i + 1; j < n; j++ {
			mat[i][j] = mf[i+j+2] + mf[j-i] + 2*(mf[0]-mf[i+1]-mf[j+1])
			mat[j][i] = mat[i][j]
		}
	}
	for k := range n {
		z := 1 / mat[k][k]
		mat[k][k] = 1
		for i := range n {
			if i == k {
				continue
			}
			f := mat[i][k] * z
			mat[i][k] = 0
			for j := range n {
				mat[i][j] -= mat[k][j] * f
			}
		}
		for j := range n {
			mat[k][j] *= z
		}
	}
	for i := range n {
		v := 0.0
		for j := range n {
			v += mat[i][j] * (mf[0] - mf[j+1] - vf[0] + vf[j+1])
		}
		mu[i] = max(0, v)
	}
}

// bestBlur picks the steps for a blur of variance r2.
func bestBlur(r2 float64) blurMethod {
	var b blurMethod
	var mu [8]float64
	if r2 < 0.5 {
		b.radius = 4
		mu[1] = 0.085 * r2 * r2 * r2
		mu[0] = 0.5*r2 - 4*mu[1]
	} else {
		var frac float64
		frac, b.level = math.Frexp(math.Sqrt(0.11569*r2 + 0.20591047))
		mul := math.Pow(0.25, float64(b.level))
		b.radius = max(8-int((10.1525+0.8335*mul)*(1-frac)), 4)
		blurCoeff(&mu, b.radius, r2, mul)
	}
	for i := range b.radius {
		b.coeff[i] = int32(0x10000*mu[i] + 0.5)
	}
	return b
}

// plane is a picture on its way through the blur.
type plane struct {
	w, h int
	p    []int16
}

func (p *plane) resize(w, h int) {
	p.w, p.h = w, h
	if n := w * h; cap(p.p) < n {
		p.p = make([]int16, n)
	} else {
		p.p = p.p[:n]
	}
}

func (p *plane) row(y int, zero []int16) []int16 {
	if uint(y) >= uint(p.h) {
		return zero[:p.w]
	}
	return p.p[y*p.w:][:p.w]
}

// inRows runs f for parts of 0 to n at once if the work, in pixels, is worth
// it.
func inRows(n, work int, f func(y0, y1 int)) {
	parts := min(runtime.GOMAXPROCS(0), 8, work>>17, n)
	if parts <= 1 {
		f(0, n)
		return
	}
	var wg sync.WaitGroup
	for i := range parts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f(n*i/parts, n*(i+1)/parts)
		}()
	}
	wg.Wait()
}

func shrink2(a, b, c, d, e, f int16) int16 {
	return int16((int32(a) + int32(f) + 5*(int32(b)+int32(e)) + 10*(int32(c)+int32(d)) + 16) >> 5)
}

func shrinkV(dst, src *plane) {
	dst.resize(src.w, (src.h+5)>>1)
	zero := make([]int16, src.w)
	inRows(dst.h, dst.w*dst.h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			d := dst.p[y*dst.w:][:dst.w]
			a, b, c := src.row(2*y-4, zero), src.row(2*y-3, zero), src.row(2*y-2, zero)
			e, f, g := src.row(2*y-1, zero), src.row(2*y, zero), src.row(2*y+1, zero)
			a, b, c, e, f, g = a[:len(d)], b[:len(d)], c[:len(d)], e[:len(d)], f[:len(d)], g[:len(d)]
			for x := range d {
				d[x] = shrink2(a[x], b[x], c[x], e[x], f[x], g[x])
			}
		}
	})
}

const blurPad = 20 // more than any filter reaches to one side

// padded runs f on every row of src with blurPad zeros on both sides.
func padded(dst, src *plane, f func(d, s []int16)) {
	inRows(src.h, src.w*src.h, func(y0, y1 int) {
		buf := make([]int16, src.w+2*blurPad)
		for y := y0; y < y1; y++ {
			copy(buf[blurPad:], src.p[y*src.w:][:src.w])
			f(dst.p[y*dst.w:][:dst.w], buf)
		}
	})
}

func shrinkH(dst, src *plane) {
	dst.resize((src.w+5)>>1, src.h)
	padded(dst, src, func(d, s []int16) {
		for x := range d {
			q := s[blurPad-4+2*x:][:6]
			d[x] = shrink2(q[0], q[1], q[2], q[3], q[4], q[5])
		}
	})
}

func expand2(p, z, n int16) (int16, int16) {
	r := (uint16(p+n)>>1 + uint16(z)) >> 1
	return int16(((r+uint16(p))>>1 + uint16(z) + 1) >> 1), int16(((r+uint16(n))>>1 + uint16(z) + 1) >> 1)
}

func expandV(dst, src *plane) {
	dst.resize(src.w, 2*src.h+4)
	zero := make([]int16, src.w)
	inRows(src.h+2, dst.w*dst.h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			d0 := dst.p[2*y*dst.w:][:dst.w]
			d1 := dst.p[(2*y+1)*dst.w:][:len(d0)]
			p, z, n := src.row(y-2, zero)[:len(d0)], src.row(y-1, zero)[:len(d0)], src.row(y, zero)[:len(d0)]
			for x := range d0 {
				d0[x], d1[x] = expand2(p[x], z[x], n[x])
			}
		}
	})
}

func expandH(dst, src *plane) {
	dst.resize(2*src.w+4, src.h)
	padded(dst, src, func(d, s []int16) {
		s = s[blurPad-2:]
		for x := 0; 2*x+1 < len(d); x++ {
			q := s[x:][:3]
			e := d[2*x:][:2]
			e[0], e[1] = expand2(q[0], q[1], q[2])
		}
	})
}

func (b *blurMethod) center() int32 {
	c := int32(0x10000)
	for _, v := range b.coeff[:b.radius] {
		c -= 2 * v
	}
	return c
}

func (b *blurMethod) filterH(dst, src *plane) {
	n := b.radius
	dst.resize(src.w+2*n, src.h)
	cc := b.center()
	// Filters are at least 4 to each side, and mostly more: the first four
	// pairs are written out.
	c0, c1, c2, c3 := b.coeff[0], b.coeff[1], b.coeff[2], b.coeff[3]
	rest := b.coeff[4:n]
	padded(dst, src, func(d, s []int16) {
		s = s[blurPad-2*n:]
		for x := range d {
			q := s[x:][:2*n+1]
			l, r := q[n-4:][:4], q[n+1:][:4]
			a := int32(0x8000) + int32(q[n])*cc +
				(int32(l[3])+int32(r[0]))*c0 + (int32(l[2])+int32(r[1]))*c1 +
				(int32(l[1])+int32(r[2]))*c2 + (int32(l[0])+int32(r[3]))*c3
			for i, c := range rest {
				a += (int32(q[n-5-i]) + int32(q[n+5+i])) * c
			}
			d[x] = int16(a >> 16)
		}
	})
}

func (b *blurMethod) filterV(dst, src *plane) {
	n := b.radius
	dst.resize(src.w, src.h+2*n)
	zero := make([]int16, src.w)
	cc := b.center()
	inRows(dst.h, dst.w*dst.h*2, func(y0, y1 int) {
		acc := make([]int32, dst.w)
		for y := y0; y < y1; y++ {
			m := src.row(y-n, zero)[:len(acc)]
			for x := range acc {
				acc[x] = 0x8000 + int32(m[x])*cc
			}
			for i, c := range b.coeff[:n] {
				p, q := src.row(y-n-i-1, zero)[:len(acc)], src.row(y-n+i+1, zero)[:len(acc)]
				for x := range acc {
					acc[x] += (int32(p[x]) + int32(q[x])) * c
				}
			}
			d := dst.p[y*dst.w:][:len(acc)]
			for x, a := range acc {
				d[x] = int16(a >> 16)
			}
		}
	})
}

// gaussian blurs b by the variances r2x and r2y and grows it to fit. It
// leaves b alone if the result would have more than limit pixels. tmp is
// room to work in.
func (b *bitmap) gaussian(r2x, r2y float64, limit int, tmp *[2]plane) {
	bx := bestBlur(r2x)
	by := bx
	if r2y != r2x {
		by = bestBlur(r2y)
	}
	if w, h := bx.blurred(b.w), by.blurred(b.h); w > limit || h > limit || w*h > limit {
		return
	}
	src, dst := &tmp[0], &tmp[1]
	src.resize(b.w, b.h)
	inRows(b.h, b.w*b.h, func(y0, y1 int) {
		d := src.p[y0*b.w : y1*b.w]
		for i, v := range b.pix[y0*b.w : y1*b.w][:len(d)] {
			d[i] = int16((uint32(v)<<7 | uint32(v)>>1 + 1) >> 1)
		}
	})
	step := func(n int, f func(dst, src *plane)) {
		for range n {
			f(dst, src)
			src, dst = dst, src
		}
	}
	step(by.level, shrinkV)
	step(bx.level, shrinkH)
	step(1, bx.filterH)
	step(1, by.filterV)
	step(bx.level, expandH)
	step(by.level, expandV)

	b.x -= bx.grow()
	b.y -= by.grow()
	b.resize(src.w, src.h)
	inRows(b.h, b.w*b.h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			// Dithered, by columns two and two.
			d0, d1 := uint16(8), uint16(40)
			if y&1 != 0 {
				d0, d1 = 56, 24
			}
			d, s := b.pix[y*b.w:][:b.w], src.p[y*b.w:][:b.w]
			for len(d) >= 2 && len(s) >= 2 {
				u, v := s[0], s[1]
				d[0] = uint8((uint16(u-u>>8) + d0) >> 6)
				d[1] = uint8((uint16(v-v>>8) + d1) >> 6)
				d, s = d[2:], s[2:]
			}
			if len(d) > 0 && len(s) > 0 {
				d[0] = uint8((uint16(s[0]-s[0]>>8) + d0) >> 6)
			}
		}
	})
}
