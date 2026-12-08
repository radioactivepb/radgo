package icc

import (
	"errors"
	"math"
	"sort"
)

// Multi-processing elements ('mpet'), the floating-point DToBx/BToDx tags:
// Type_MPE_Read and its element readers from cmstypes.c, segmented curves
// from cmsgamma.c and the float interpolators from cmsintrp.c.

var (
	typMPE      = sig("mpet")
	elemCurves  = sig("cvst")
	elemMatrix  = sig("matf")
	elemCLUT    = sig("clut")
	elemBACS    = sig("bACS")
	elemEACS    = sig("eACS")
	segCurve    = sig("curf")
	segFormula  = sig("parf")
	segSampled  = sig("samf")
	errBadMPE   = errors.New("icc: malformed multi-processing element")
	segPlusInf  = float32(1e22)
	segMinusInf = float32(-1e22)
)

const maxMPEElements = 50

// f32 is _cmsReadFloat32Number, which accepts only zero and normal
// numbers no larger than 1e20 in magnitude.
func (r reader) f32(off uint64) (float32, bool) {
	if !r.in(off, 4) {
		return 0, false
	}
	bits := r.u32(uint32(off))
	v := math.Float32frombits(bits)
	if v > 1e20 || v < -1e20 {
		return 0, false
	}
	e := bits & 0x7f800000
	if bits&0x7fffffff == 0 {
		return v, true
	}
	return v, e != 0 && e != 0x7f800000
}

// positionTable is ReadPositionTable: count (offset, size) pairs at off,
// offsets relative to base.
func positionTable(r reader, off, base uint64, count int) ([]uint64, bool) {
	if !r.in(off, 0) || (uint64(len(r.b))-off)/8 < uint64(count) {
		return nil, false
	}
	pos := make([]uint64, count)
	for i := range pos {
		pos[i] = base + uint64(r.u32(uint32(off+8*uint64(i))))
	}
	return pos, true
}

// readMPE is Type_MPE_Read; off is the start of the tag (its type
// signature).
func readMPE(r reader, off uint64) (*pipeline, error) {
	body := off + 8
	if !r.in(body, 8) {
		return nil, errShort
	}
	nIn, nOut := int(r.u16(body)), int(r.u16(body+2))
	if nIn == 0 || nIn >= maxChannels || nOut == 0 || nOut >= maxChannels {
		return nil, errBadMPE
	}
	count := r.u32(uint32(body + 4))
	if count > maxMPEElements {
		return nil, errBadMPE
	}
	pos, ok := positionTable(r, body+8, off, int(count))
	if !ok {
		return nil, errShort
	}
	p := &pipeline{nIn: nIn, nOut: nOut, origTyp: typMPE}
	for _, e := range pos {
		if !r.in(e, 8) {
			return nil, errShort
		}
		var s stage
		var err error
		switch Signature(r.u32(uint32(e))) {
		case elemCurves:
			s, err = readMPECurves(r, e)
		case elemMatrix:
			s, err = readMPEMatrix(r, e+8)
		case elemCLUT:
			s, err = readMPECLUT(r, e+8)
		case elemBACS, elemEACS:
			continue
		default:
			return nil, errBadMPE
		}
		if err != nil {
			return nil, err
		}
		p.stages = append(p.stages, s)
		if !p.consistent() {
			return nil, errBadMPE
		}
	}
	if len(p.stages) > 0 {
		in, _ := p.stages[0].channels()
		_, out := p.stages[len(p.stages)-1].channels()
		if in != nIn || out != nOut {
			return nil, errBadMPE
		}
	}
	return p, nil
}

// readMPECurves is Type_MPEcurve_Read; off is the element start.
func readMPECurves(r reader, off uint64) (stage, error) {
	if !r.in(off, 12) {
		return nil, errShort
	}
	nIn, nOut := int(r.u16(off+8)), int(r.u16(off+10))
	if nIn != nOut || nIn == 0 || nIn >= maxChannels {
		return nil, errBadMPE
	}
	pos, ok := positionTable(r, off+12, off, nIn)
	if !ok {
		return nil, errShort
	}
	s := make(curvesStage, nIn)
	for i, p := range pos {
		c, err := readSegmentedCurve(r, p)
		if err != nil {
			return nil, err
		}
		s[i] = c
	}
	return s, nil
}

// segment is a cmsCurveSegment: typ 0 is sampled, 6 to 8 are formulas.
type segment struct {
	x0, x1  float32
	typ     int
	p       [7]float64
	sampled []float32
}

// readSegmentedCurve is ReadSegmentedCurve.
func readSegmentedCurve(r reader, off uint64) (*curve, error) {
	if !r.in(off, 12) || Signature(r.u32(uint32(off))) != segCurve {
		return nil, errBadMPE
	}
	n := int(r.u16(off + 8))
	if n < 1 {
		return nil, errBadMPE
	}
	pos := off + 12
	if !r.in(pos, 4*uint64(n-1)) {
		return nil, errShort
	}
	segs := make([]segment, n)
	prev := segMinusInf
	for i := 0; i < n-1; i++ {
		segs[i].x0 = prev
		v, ok := r.f32(pos)
		if !ok {
			return nil, errBadMPE
		}
		segs[i].x1 = v
		prev = v
		pos += 4
	}
	segs[n-1].x0, segs[n-1].x1 = prev, segPlusInf
	for i := range segs {
		if !r.in(pos, 8) {
			return nil, errShort
		}
		switch Signature(r.u32(uint32(pos))) {
		case segFormula:
			if !r.in(pos+8, 4) {
				return nil, errShort
			}
			typ := int(r.u16(pos + 8))
			if typ > 2 {
				return nil, errBadMPE
			}
			segs[i].typ = typ + 6
			pos += 12
			for j := 0; j < [3]int{4, 5, 5}[typ]; j++ {
				v, ok := r.f32(pos)
				if !ok {
					return nil, errBadMPE
				}
				segs[i].p[j] = float64(v)
				pos += 4
			}
		case segSampled:
			if !r.in(pos+8, 4) {
				return nil, errShort
			}
			count := uint64(r.u32(uint32(pos + 8)))
			pos += 12
			if !r.in(pos, 4*count) {
				return nil, errShort
			}
			// The first point is implicit: the previous segment's value at x0.
			pts := make([]float32, count+1)
			for j := 1; j < len(pts); j++ {
				v, ok := r.f32(pos)
				if !ok {
					return nil, errBadMPE
				}
				pts[j] = v
				pos += 4
			}
			segs[i].sampled = pts
		default:
			return nil, errBadMPE
		}
	}
	c := &curve{segs: segs, sorted: true}
	for i := 1; i < n; i++ {
		if segs[i].x1 < segs[i-1].x1 {
			c.sorted = false
		}
	}
	if !c.sorted && n > maxUnsortedSegments {
		// LittleCMS scans every segment on every evaluation; with
		// breakpoints out of order there is no faster equivalent.
		return nil, errBadMPE
	}
	for i := range c.segs {
		if c.segs[i].typ == 0 {
			c.segs[i].sampled[0] = float32(c.eval(float64(c.segs[i].x0)))
		}
	}
	return c, nil
}

// maxUnsortedSegments bounds curves whose breakpoints are not in
// increasing order, which have to be scanned linearly.
const maxUnsortedSegments = 64

// evalSegmented is EvalSegmentedFn: the last segment whose (x0, x1]
// holds r. With breakpoints in order at most one does, and a binary
// search finds it.
func (c *curve) evalSegmented(r float64) float64 {
	lo, hi := 0, len(c.segs)-1
	if c.sorted {
		// Smallest i with r <= x1; then r > x0 = x1 of i-1.
		n := len(c.segs)
		i := sort.Search(n, func(i int) bool { return r <= float64(c.segs[i].x1) })
		if i == n {
			return float64(segMinusInf)
		}
		lo, hi = i, i
	}
	for i := hi; i >= lo; i-- {
		s := &c.segs[i]
		if !(r > float64(s.x0) && r <= float64(s.x1)) {
			continue
		}
		var out float64
		if s.typ == 0 {
			r1 := float32(r-float64(s.x0)) / (s.x1 - s.x0)
			out = float64(lerp1DFloat(r1, s.sampled))
		} else {
			out = evalParametric(s.typ, &s.p, r)
		}
		if math.IsInf(out, 1) {
			return float64(segPlusInf)
		}
		if math.IsInf(out, -1) {
			return float64(segMinusInf)
		}
		return out
	}
	return float64(segMinusInf)
}

// fclamp clamps a float CLUT input to 0..1; NaN and tiny values become 0.
func fclamp(v float32) float32 {
	if v < 1e-9 || v != v {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// lerp1DFloat is LinLerp1Dfloat over a table of len(t) points.
func lerp1DFloat(v float32, t []float32) float32 {
	v = fclamp(v)
	dom := len(t) - 1
	if v == 1 || dom == 0 {
		return t[dom]
	}
	v *= float32(dom)
	c0 := int(math.Floor(float64(v)))
	c1 := int(math.Ceil(float64(v)))
	rest := v - float32(c0)
	y0, y1 := t[c0], t[c1]
	return y0 + (y1-y0)*rest
}

// readMPEMatrix is Type_MPEmatrix_Read; off is past the element header.
func readMPEMatrix(r reader, off uint64) (stage, error) {
	if !r.in(off, 4) {
		return nil, errShort
	}
	nIn, nOut := int(r.u16(off)), int(r.u16(off+2))
	if nIn >= maxChannels || nOut >= maxChannels || nIn == 0 || nOut == 0 {
		return nil, errBadMPE
	}
	n := nIn * nOut
	pos := off + 4
	if !r.in(pos, 4*uint64(n+nOut)) {
		return nil, errShort
	}
	m := make([]float64, n)
	o := make([]float64, nOut)
	for i := range m {
		v, ok := r.f32(pos)
		if !ok {
			return nil, errBadMPE
		}
		m[i] = float64(v)
		pos += 4
	}
	for i := range o {
		v, ok := r.f32(pos)
		if !ok {
			return nil, errBadMPE
		}
		o[i] = float64(v)
		pos += 4
	}
	return &matrixStage{rows: nOut, cols: nIn, m: m, off: o}, nil
}

// readMPECLUT is Type_MPEclut_Read; off is past the element header.
func readMPECLUT(r reader, off uint64) (stage, error) {
	if !r.in(off, 20) {
		return nil, errShort
	}
	nIn, nOut := int(r.u16(off)), int(r.u16(off+2))
	if nIn == 0 || nIn >= maxChannels || nOut == 0 || nOut >= maxChannels {
		return nil, errBadMPE
	}
	grid := make([]int, nIn)
	for i := range grid {
		grid[i] = int(r.b[off+4+uint64(i)])
		if grid[i] == 1 {
			return nil, errBadMPE
		}
	}
	pos := off + 20
	n := gridSize(grid, nOut, uint64(len(r.b)-int(pos))/4)
	if n <= 0 {
		return nil, errBadMPE
	}
	if !r.in(pos, 4*uint64(n)) {
		return nil, errShort
	}
	t := make([]float32, n)
	for i := range t {
		v, ok := r.f32(pos)
		if !ok {
			return nil, errBadMPE
		}
		t[i] = v
		pos += 4
	}
	c := newCLUT(grid, nIn, nOut, nil)
	return &clutFloatStage{c: c, table: t}, nil
}

// clutFloatStage is a CLUT with float32 entries, interpolated in float32
// as cmsintrp.c's float interpolators do.
type clutFloatStage struct {
	c     *clut
	table []float32
}

func (s *clutFloatStage) channels() (int, int) { return s.c.nIn, s.c.nOut }

func (s *clutFloatStage) eval(in, out []float64) {
	var i32, o32 [maxStageChannels]float32
	for i := 0; i < s.c.nIn; i++ {
		i32[i] = float32(in[i])
	}
	s.evalN(i32[:s.c.nIn], o32[:], s.table, s.c.domain)
	for i := 0; i < s.c.nOut; i++ {
		out[i] = float64(o32[i])
	}
}

func (s *clutFloatStage) evalN(in, out []float32, t []float32, dom []int32) {
	c := s.c
	switch len(in) {
	case 1:
		v := fclamp(in[0])
		if v == 1 || dom[0] == 0 {
			start := int(dom[0] * c.opta[0])
			copy(out[:c.nOut], t[start:start+c.nOut])
			return
		}
		v *= float32(dom[0])
		k0 := int(math.Floor(float64(v)))
		rest := v - float32(k0)
		c0 := k0 * int(c.opta[0])
		c1 := int(math.Ceil(float64(v))) * int(c.opta[0])
		for o := 0; o < c.nOut; o++ {
			y0, y1 := t[c0+o], t[c1+o]
			out[o] = y0 + (y1-y0)*rest
		}
	case 2:
		s.bilinear(in, out, t, dom)
	case 3:
		s.tetra(in, out, t, dom)
	default:
		n := len(in)
		pk := fclamp(in[0]) * float32(dom[0])
		k0 := int(math.Floor(float64(pk)))
		rest := pk - float32(k0)
		stride := int(c.opta[n-1])
		K0 := stride * k0
		K1 := K0
		if fclamp(in[0]) < 1 {
			K1 += stride
		}
		var t1, t2 [maxStageChannels]float32
		s.evalN(in[1:], t1[:], t[K0:], dom[1:])
		s.evalN(in[1:], t2[:], t[K1:], dom[1:])
		for o := 0; o < c.nOut; o++ {
			y0, y1 := t1[o], t2[o]
			out[o] = y0 + (y1-y0)*rest
		}
	}
}

func lerpf(a, l, h float32) float32 { return l + (h-l)*a }

// bilinear is BilinearInterpFloat.
func (s *clutFloatStage) bilinear(in, out []float32, t []float32, dom []int32) {
	c := s.c
	px := fclamp(in[0]) * float32(dom[0])
	py := fclamp(in[1]) * float32(dom[1])
	x0 := int(math.Floor(float64(px)))
	fx := px - float32(x0)
	y0 := int(math.Floor(float64(py)))
	fy := py - float32(y0)
	X0 := int(c.opta[1]) * x0
	X1 := X0
	if fclamp(in[0]) < 1 {
		X1 += int(c.opta[1])
	}
	Y0 := int(c.opta[0]) * y0
	Y1 := Y0
	if fclamp(in[1]) < 1 {
		Y1 += int(c.opta[0])
	}
	for o := 0; o < c.nOut; o++ {
		d00, d01 := t[X0+Y0+o], t[X0+Y1+o]
		d10, d11 := t[X1+Y0+o], t[X1+Y1+o]
		dx0 := lerpf(fx, d00, d10)
		dx1 := lerpf(fx, d01, d11)
		out[o] = lerpf(fy, dx0, dx1)
	}
}

// tetra is TetrahedralInterpFloat.
func (s *clutFloatStage) tetra(in, out []float32, t []float32, dom []int32) {
	c := s.c
	px := fclamp(in[0]) * float32(dom[0])
	py := fclamp(in[1]) * float32(dom[1])
	pz := fclamp(in[2]) * float32(dom[2])
	x0 := int(math.Floor(float64(px)))
	rx := px - float32(x0)
	y0 := int(math.Floor(float64(py)))
	ry := py - float32(y0)
	z0 := int(math.Floor(float64(pz)))
	rz := pz - float32(z0)
	o2, o1, o0 := int(c.opta[2]), int(c.opta[1]), int(c.opta[0])
	X0, Y0, Z0 := o2*x0, o1*y0, o0*z0
	X1, Y1, Z1 := X0, Y0, Z0
	if fclamp(in[0]) < 1 {
		X1 += o2
	}
	if fclamp(in[1]) < 1 {
		Y1 += o1
	}
	if fclamp(in[2]) < 1 {
		Z1 += o0
	}
	for o := 0; o < c.nOut; o++ {
		d := func(i, j, k int) float32 { return t[i+j+k+o] }
		c0 := d(X0, Y0, Z0)
		var c1, c2, c3 float32
		switch {
		case rx >= ry && ry >= rz:
			c1 = d(X1, Y0, Z0) - c0
			c2 = d(X1, Y1, Z0) - d(X1, Y0, Z0)
			c3 = d(X1, Y1, Z1) - d(X1, Y1, Z0)
		case rx >= rz && rz >= ry:
			c1 = d(X1, Y0, Z0) - c0
			c2 = d(X1, Y1, Z1) - d(X1, Y0, Z1)
			c3 = d(X1, Y0, Z1) - d(X1, Y0, Z0)
		case rz >= rx && rx >= ry:
			c1 = d(X1, Y0, Z1) - d(X0, Y0, Z1)
			c2 = d(X1, Y1, Z1) - d(X1, Y0, Z1)
			c3 = d(X0, Y0, Z1) - c0
		case ry >= rx && rx >= rz:
			c1 = d(X1, Y1, Z0) - d(X0, Y1, Z0)
			c2 = d(X0, Y1, Z0) - c0
			c3 = d(X1, Y1, Z1) - d(X1, Y1, Z0)
		case ry >= rz && rz >= rx:
			c1 = d(X1, Y1, Z1) - d(X0, Y1, Z1)
			c2 = d(X0, Y1, Z0) - c0
			c3 = d(X0, Y1, Z1) - d(X0, Y1, Z0)
		case rz >= ry && ry >= rx:
			c1 = d(X1, Y1, Z1) - d(X0, Y1, Z1)
			c2 = d(X0, Y1, Z1) - d(X0, Y0, Z1)
			c3 = d(X0, Y0, Z1) - c0
		}
		out[o] = c0 + c1*rx + c2*ry + c3*rz
	}
}

// Normalisation stages LittleCMS puts around floating-point tags, whose
// Lab and XYZ are in real units rather than the 0..1 encodings.
func normalizeToLab() *matrixStage {
	return &matrixStage{rows: 3, cols: 3, m: []float64{100, 0, 0, 0, 255, 0, 0, 0, 255}, off: []float64{0, -128, -128}, kind: kindFloat2Lab}
}

func normalizeFromLab() *matrixStage {
	return &matrixStage{rows: 3, cols: 3, m: []float64{1.0 / 100, 0, 0, 0, 1.0 / 255, 0, 0, 0, 1.0 / 255}, off: []float64{0, 128.0 / 255, 128.0 / 255}, kind: kindLab2Float}
}

func normalizeToXYZ() *matrixStage {
	m := diagMatrix(65535.0 / 32768.0)
	m.kind = kindFloat2XYZ
	return m
}

func normalizeFromXYZ() *matrixStage {
	m := diagMatrix(32768.0 / 65535.0)
	m.kind = kindXYZ2Float
	return m
}

// floatLUT wraps a DToBx/BToDx pipeline in the normalisations for its
// input and output spaces (_cmsReadFloatInputTag and friends).
func floatLUT(l *pipeline, in, out Signature) *pipeline {
	switch in {
	case SpaceLab:
		l.prepend(normalizeToLab())
	case SpaceXYZ:
		l.prepend(normalizeToXYZ())
	}
	switch out {
	case SpaceLab:
		l.add(normalizeFromLab())
	case SpaceXYZ:
		l.add(normalizeFromXYZ())
	}
	return l
}
