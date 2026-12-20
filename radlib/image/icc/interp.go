package icc

// 16-bit fixed-point interpolation, ported from LittleCMS's cmsintrp.c so
// that table lookups round exactly as LittleCMS's do.

func toFixedDomain(a int32) int32 { return a + (a+0x7fff)/0xffff }

func linearInterp(a, l, h int32) uint16 {
	dif := uint32(h-l)*uint32(a) + 0x8000
	dif = (dif >> 16) + uint32(l)
	return uint16(dif)
}

// lerp1D is LinLerp1D: a 16-bit table indexed by a 16-bit value.
func lerp1D(t []uint16, v uint16) uint16 {
	dom := int32(len(t) - 1)
	if v == 0xffff || dom == 0 {
		return t[dom]
	}
	val3 := toFixedDomain(dom * int32(v))
	cell0 := val3 >> 16
	rest := val3 & 0xffff
	return linearInterp(rest, int32(t[cell0]), int32(t[cell0+1]))
}

// clut is a CLUT stage's grid: nIn inputs, nOut outputs, the first input
// varying slowest.
type clut struct {
	nIn, nOut int
	domain    []int32 // grid points - 1, per input
	opta      []int32 // table stride per input, last input first
	table     []uint16
	trilinear bool
}

func newCLUT(grid []int, nIn, nOut int, table []uint16) *clut {
	c := &clut{nIn: nIn, nOut: nOut, table: table}
	c.domain = make([]int32, nIn)
	c.opta = make([]int32, nIn)
	for i := 0; i < nIn; i++ {
		c.domain[i] = int32(grid[i] - 1)
	}
	c.opta[0] = int32(nOut)
	for i := 1; i < nIn; i++ {
		c.opta[i] = c.opta[i-1] * int32(grid[nIn-i])
	}
	return c
}

// eval16 interpolates in, as LittleCMS's 16-bit interpolators do.
func (c *clut) eval16(in, out []uint16) {
	c.evalN(in, out, c.table, c.domain, c.nIn)
}

func (c *clut) evalN(in, out []uint16, t []uint16, dom []int32, n int) {
	switch n {
	case 1:
		c.eval1(in, out, t, dom)
	case 2:
		c.bilinear(in, out, t, dom)
	case 3:
		if c.trilinear {
			c.trilinear3(in, out, t, dom)
		} else {
			c.tetra(in, out, t, dom)
		}
	default:
		// Linear in the first input between two evaluations of the rest
		// (Eval4Inputs and the EVAL_FNS family; at 4 inputs the rest is
		// always tetrahedral).
		fk := toFixedDomain(int32(in[0]) * dom[0])
		k0 := fk >> 16
		rk := fk & 0xffff
		stride := c.opta[n-1]
		K0 := stride * k0
		K1 := K0
		if in[0] != 0xffff {
			K1 += stride
		}
		var t1, t2 [maxStageChannels]uint16
		if n == 4 {
			c.tetra(in[1:], t1[:], t[K0:], dom[1:])
			c.tetra(in[1:], t2[:], t[K1:], dom[1:])
		} else {
			c.evalN(in[1:], t1[:], t[K0:], dom[1:], n-1)
			c.evalN(in[1:], t2[:], t[K1:], dom[1:], n-1)
		}
		for i := 0; i < c.nOut; i++ {
			out[i] = linearInterp(rk, int32(t1[i]), int32(t2[i]))
		}
	}
}

func (c *clut) eval1(in, out []uint16, t []uint16, dom []int32) {
	if in[0] == 0xffff || dom[0] == 0 {
		y0 := dom[0] * c.opta[0]
		for i := 0; i < c.nOut; i++ {
			out[i] = t[y0+int32(i)]
		}
		return
	}
	fk := toFixedDomain(int32(in[0]) * dom[0])
	k0 := fk >> 16
	rk := int32(uint16(fk & 0xffff))
	k1 := k0 + 1
	K0, K1 := c.opta[0]*k0, c.opta[0]*k1
	for i := int32(0); i < int32(c.nOut); i++ {
		out[i] = linearInterp(rk, int32(t[K0+i]), int32(t[K1+i]))
	}
}

func lerpRound(a, l, h int32) int32 { return l + (((h-l)*a + 0x8000) >> 16) }

func (c *clut) bilinear(in, out []uint16, t []uint16, dom []int32) {
	n := len(dom)
	fx := toFixedDomain(int32(in[0]) * dom[0])
	fy := toFixedDomain(int32(in[1]) * dom[1])
	x0, rx := fx>>16, fx&0xffff
	y0, ry := fy>>16, fy&0xffff
	X0 := c.opta[n-1] * x0
	X1 := X0
	if in[0] != 0xffff {
		X1 += c.opta[n-1]
	}
	Y0 := c.opta[n-2] * y0
	Y1 := Y0
	if in[1] != 0xffff {
		Y1 += c.opta[n-2]
	}
	for o := int32(0); o < int32(c.nOut); o++ {
		d00 := int32(t[X0+Y0+o])
		d01 := int32(t[X0+Y1+o])
		d10 := int32(t[X1+Y0+o])
		d11 := int32(t[X1+Y1+o])
		dx0 := int32(uint16(lerpRound(rx, d00, d10)))
		dx1 := int32(uint16(lerpRound(rx, d01, d11)))
		out[o] = uint16(lerpRound(ry, dx0, dx1))
	}
}

func (c *clut) axes3(in []uint16, dom []int32) (X0, X1, Y0, Y1, Z0, Z1, rx, ry, rz int32) {
	n := len(dom)
	fx := toFixedDomain(int32(in[0]) * dom[0])
	fy := toFixedDomain(int32(in[1]) * dom[1])
	fz := toFixedDomain(int32(in[2]) * dom[2])
	rx, ry, rz = fx&0xffff, fy&0xffff, fz&0xffff
	X0 = c.opta[n-1] * (fx >> 16)
	Y0 = c.opta[n-2] * (fy >> 16)
	Z0 = c.opta[n-3] * (fz >> 16)
	X1, Y1, Z1 = X0, Y0, Z0
	if in[0] != 0xffff {
		X1 += c.opta[n-1]
	}
	if in[1] != 0xffff {
		Y1 += c.opta[n-2]
	}
	if in[2] != 0xffff {
		Z1 += c.opta[n-3]
	}
	return
}

func (c *clut) trilinear3(in, out []uint16, t []uint16, dom []int32) {
	X0, X1, Y0, Y1, Z0, Z1, rx, ry, rz := c.axes3(in, dom)
	l := func(a, lo, hi int32) int32 { return int32(uint16(lerpRound(a, lo, hi))) }
	for o := int32(0); o < int32(c.nOut); o++ {
		d000 := int32(t[X0+Y0+Z0+o])
		d001 := int32(t[X0+Y0+Z1+o])
		d010 := int32(t[X0+Y1+Z0+o])
		d011 := int32(t[X0+Y1+Z1+o])
		d100 := int32(t[X1+Y0+Z0+o])
		d101 := int32(t[X1+Y0+Z1+o])
		d110 := int32(t[X1+Y1+Z0+o])
		d111 := int32(t[X1+Y1+Z1+o])
		dx00 := l(rx, d000, d100)
		dx01 := l(rx, d001, d101)
		dx10 := l(rx, d010, d110)
		dx11 := l(rx, d011, d111)
		dxy0 := l(ry, dx00, dx10)
		dxy1 := l(ry, dx01, dx11)
		out[o] = uint16(l(rz, dxy0, dxy1))
	}
}

func (c *clut) tetra(in, out []uint16, t []uint16, dom []int32) {
	X0, X1, Y0, Y1, Z0, Z1, rx, ry, rz := c.axes3(in, dom)
	d := func(x, y, z, o int32) int32 { return int32(t[x+y+z+o]) }
	for o := int32(0); o < int32(c.nOut); o++ {
		c0 := d(X0, Y0, Z0, o)
		var c1, c2, c3 int32
		switch {
		case rx >= ry && ry >= rz:
			c1 = d(X1, Y0, Z0, o) - c0
			c2 = d(X1, Y1, Z0, o) - d(X1, Y0, Z0, o)
			c3 = d(X1, Y1, Z1, o) - d(X1, Y1, Z0, o)
		case rx >= rz && rz >= ry:
			c1 = d(X1, Y0, Z0, o) - c0
			c2 = d(X1, Y1, Z1, o) - d(X1, Y0, Z1, o)
			c3 = d(X1, Y0, Z1, o) - d(X1, Y0, Z0, o)
		case rz >= rx && rx >= ry:
			c1 = d(X1, Y0, Z1, o) - d(X0, Y0, Z1, o)
			c2 = d(X1, Y1, Z1, o) - d(X1, Y0, Z1, o)
			c3 = d(X0, Y0, Z1, o) - c0
		case ry >= rx && rx >= rz:
			c1 = d(X1, Y1, Z0, o) - d(X0, Y1, Z0, o)
			c2 = d(X0, Y1, Z0, o) - c0
			c3 = d(X1, Y1, Z1, o) - d(X1, Y1, Z0, o)
		case ry >= rz && rz >= rx:
			c1 = d(X1, Y1, Z1, o) - d(X0, Y1, Z1, o)
			c2 = d(X0, Y1, Z0, o) - c0
			c3 = d(X0, Y1, Z1, o) - d(X0, Y1, Z0, o)
		case rz >= ry && ry >= rx:
			c1 = d(X1, Y1, Z1, o) - d(X0, Y1, Z1, o)
			c2 = d(X0, Y1, Z1, o) - d(X0, Y0, Z1, o)
			c3 = d(X0, Y0, Z1, o) - c0
		}
		rest := c1*rx + c2*ry + c3*rz + 0x8001
		out[o] = uint16(c0) + uint16((rest+(rest>>16))>>16)
	}
}
