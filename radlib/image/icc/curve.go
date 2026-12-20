package icc

import "math"

// curve is a LittleCMS tone curve: one parametric segment (typ != 0;
// negative types are the analytic inverses), a 16-bit table that is
// evaluated with 16-bit precision, as LittleCMS does, or the segments of a
// floating-point tag's curve.
type curve struct {
	typ    int
	p      [7]float64
	table  []uint16
	segs   []segment // segmented curve of a floating-point tag
	sorted bool      // segs' breakpoints are in increasing order
}

const (
	detTolerance = 0.0001
	plusInf      = 1e22
	minusInf     = -1e22
)

func gammaCurve(g float64) *curve { return &curve{typ: 1, p: [7]float64{g}} }

func tableCurve(t []uint16) *curve { return &curve{table: t} }

// readCurv reads a 'curv' body at off and returns the curve and the number
// of bytes it used.
func readCurv(r reader, off uint64) (*curve, uint64, error) {
	if !r.in(off, 4) {
		return nil, 0, errShort
	}
	n := uint64(r.u32(uint32(off)))
	switch n {
	case 0:
		return gammaCurve(1), 4, nil
	case 1:
		if !r.in(off+4, 2) {
			return nil, 0, errShort
		}
		v := uint16(r.b[off+4])<<8 | uint16(r.b[off+5])
		return gammaCurve(float64(v) / 256), 6, nil
	}
	if n > 0x7fff || !r.in(off+4, 2*n) {
		return nil, 0, errShort
	}
	t := make([]uint16, n)
	for i := range t {
		j := off + 4 + 2*uint64(i)
		t[i] = uint16(r.b[j])<<8 | uint16(r.b[j+1])
	}
	return tableCurve(t), 4 + 2*n, nil
}

var paraCount = [5]int{1, 3, 4, 5, 7}

func readPara(r reader, off uint64) (*curve, uint64, error) {
	if !r.in(off, 4) {
		return nil, 0, errShort
	}
	t := int(r.b[off])<<8 | int(r.b[off+1])
	if t > 4 {
		return nil, 0, ErrUnsupported
	}
	n := uint64(paraCount[t])
	if !r.in(off+4, 4*n) {
		return nil, 0, errShort
	}
	c := &curve{typ: t + 1}
	for i := uint64(0); i < n; i++ {
		c.p[i] = s15(r.u32(uint32(off + 4 + 4*i)))
	}
	return c, 4 + 4*n, nil
}

// eval is cmsEvalToneCurveFloat.
func (c *curve) eval(v float64) float64 {
	if c.segs != nil {
		return c.evalSegmented(v)
	}
	if c.typ == 0 {
		return float64(lerp1D(c.table, saturateWord(v*65535))) / 65535
	}
	if !(v > minusInf && v <= plusInf) {
		return minusInf
	}
	out := evalParametric(c.typ, &c.p, v)
	if math.IsInf(out, 1) {
		return plusInf
	}
	if math.IsInf(out, -1) {
		return minusInf
	}
	return out
}

// eval16 is cmsEvalToneCurve16 on the curve's 16-bit table, which
// LittleCMS samples from parametric curves at 4096 points (2 for gamma 1).
func (c *curve) table16() []uint16 {
	if c.typ == 0 && c.segs == nil {
		return c.table
	}
	n := 4096
	if c.typ == 1 && math.Abs(c.p[0]-1) < 0.001 {
		n = 2
	}
	t := make([]uint16, n)
	for i := range t {
		t[i] = saturateWord(c.eval(float64(i)/float64(n-1)) * 65535)
	}
	return t
}

// reverse is cmsReverseToneCurve.
func (c *curve) reverse() *curve {
	if c.typ > 0 && c.typ <= 5 {
		return &curve{typ: -c.typ, p: c.p}
	}
	in := c.table16()
	const n = 4096
	out := make([]uint16, n)
	ascending := !(in[0] > in[len(in)-1])
	var a, b float64
	dom := len(in) - 1
	for i := range out {
		y := float64(i) * 65535 / (n - 1)
		j := interval(y, in)
		if j >= 0 {
			x1, x2 := float64(in[j]), float64(in[j+1])
			y1 := float64(j) * 65535 / float64(dom)
			y2 := float64(j+1) * 65535 / float64(dom)
			if x1 == x2 {
				if ascending {
					out[i] = saturateWord(y2)
				} else {
					out[i] = saturateWord(y1)
				}
				continue
			}
			a = (y2 - y1) / (x2 - x1)
			b = y2 - a*x2
		}
		out[i] = saturateWord(a*y + b)
	}
	return tableCurve(out)
}

// interval is GetInterval from cmsgamma.c.
func interval(in float64, t []uint16) int {
	dom := len(t) - 1
	if dom < 1 {
		return -1
	}
	match := func(i int) bool {
		y0, y1 := float64(t[i]), float64(t[i+1])
		if y0 <= y1 {
			return in >= y0 && in <= y1
		}
		return in >= y1 && in <= y0
	}
	if t[0] < t[dom] {
		for i := dom - 1; i >= 0; i-- {
			if match(i) {
				return i
			}
		}
	} else {
		for i := 0; i < dom; i++ {
			if match(i) {
				return i
			}
		}
	}
	return -1
}

// saturateWord is _cmsQuickSaturateWord.
func saturateWord(d float64) uint16 {
	d += 0.5
	if d <= 0 {
		return 0
	}
	if d >= 65535 {
		return 0xffff
	}
	return uint16(math.Floor(d))
}

func evalParametric(typ int, p *[7]float64, r float64) float64 {
	var val, e, disc float64
	switch typ {
	case 1:
		if r < 0 {
			if math.Abs(p[0]-1) < detTolerance {
				val = r
			}
		} else {
			val = math.Pow(r, p[0])
		}
	case -1:
		if r < 0 {
			if math.Abs(p[0]-1) < detTolerance {
				val = r
			}
		} else if math.Abs(p[0]) < detTolerance {
			val = plusInf
		} else {
			val = math.Pow(r, 1/p[0])
		}
	case 2:
		if math.Abs(p[1]) >= detTolerance {
			disc = -p[2] / p[1]
			if r >= disc {
				e = p[1]*r + p[2]
				if e > 0 {
					val = math.Pow(e, p[0])
				}
			}
		}
	case -2:
		if math.Abs(p[0]) >= detTolerance && math.Abs(p[1]) >= detTolerance {
			if r >= 0 {
				val = (math.Pow(r, 1/p[0]) - p[2]) / p[1]
			}
			if val < 0 {
				val = 0
			}
		}
	case 3:
		if math.Abs(p[1]) >= detTolerance {
			disc = -p[2] / p[1]
			if disc < 0 {
				disc = 0
			}
			if r >= disc {
				e = p[1]*r + p[2]
				if e > 0 {
					val = math.Pow(e, p[0]) + p[3]
				}
			} else {
				val = p[3]
			}
		}
	case -3:
		if math.Abs(p[0]) >= detTolerance && math.Abs(p[1]) >= detTolerance {
			if r >= p[3] {
				e = r - p[3]
				if e > 0 {
					val = (math.Pow(e, 1/p[0]) - p[2]) / p[1]
				}
			} else {
				val = -p[2] / p[1]
			}
		}
	case 4:
		if r >= p[4] {
			e = p[1]*r + p[2]
			if e > 0 {
				val = math.Pow(e, p[0])
			}
		} else {
			val = r * p[3]
		}
	case -4:
		e = p[1]*p[4] + p[2]
		if e >= 0 {
			disc = math.Pow(e, p[0])
		}
		if r >= disc {
			if math.Abs(p[0]) >= detTolerance && math.Abs(p[1]) >= detTolerance {
				val = (math.Pow(r, 1/p[0]) - p[2]) / p[1]
			}
		} else if math.Abs(p[3]) >= detTolerance {
			val = r / p[3]
		}
	case 5:
		if r >= p[4] {
			e = p[1]*r + p[2]
			if e > 0 {
				val = math.Pow(e, p[0]) + p[5]
			} else {
				val = p[5]
			}
		} else {
			val = r*p[3] + p[6]
		}
	case -5:
		disc = p[3]*p[4] + p[6]
		if r >= disc {
			e = r - p[5]
			if e >= 0 && math.Abs(p[0]) >= detTolerance && math.Abs(p[1]) >= detTolerance {
				val = (math.Pow(e, 1/p[0]) - p[2]) / p[1]
			}
		} else if math.Abs(p[3]) >= detTolerance {
			val = (r - p[6]) / p[3]
		}
	// Types 6 to 8 only occur in segmented curves of floating-point tags.
	case 6:
		e = p[1]*r + p[2]
		if p[0] == 1 {
			val = e + p[3]
		} else if e < 0 {
			val = p[3]
		} else {
			val = math.Pow(e, p[0]) + p[3]
		}
	case 7:
		e = p[2]*math.Pow(r, p[0]) + p[3]
		if e <= 0 {
			val = p[4]
		} else {
			val = p[1]*math.Log10(e) + p[4]
		}
	case 8:
		val = p[0]*math.Pow(p[1], p[2]*r+p[3]) + p[4]
	}
	return val
}
