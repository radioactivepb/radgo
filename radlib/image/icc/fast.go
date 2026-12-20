package icc

import (
	"sync"
)

// fast8 converts 8- and 16-bit pixels quickly. The pipeline is split into
// leading per-channel curves (looked up in tables), a middle part
// (evaluated directly when it is a matrix, else interpolated in a grid)
// and trailing per-channel curves (looked up in 16-bit tables, evaluated
// exactly near zero and out of range).
type fast8 struct {
	t        *Transform
	pre      curvesStage
	mid      []stage
	post     curvesStage
	affine   *matrixStage
	gridN    int
	grid     []float32
	gridOpta []int

	once8, once16 sync.Once
	pre8          [][256]float32
	pre16         [][]float32
	post8         [][]uint8  // per output channel, 65536 entries
	post16        [][]uint16 // per output channel, 65536 entries
	lut1          []uint8    // 1-channel input: all 256 results
	low8          [][]uint8  // per output channel, inputs below 1/256
	mi, mo        int        // channels of the middle part
	onceGrid      sync.Once
	lut1Once      sync.Once
}

func (f *fast8) buildLUT1() {
	f.lut1Once.Do(func() {
		t := f.t
		lut := make([]uint8, 256*t.nOut)
		var in, out [maxStageChannels]float64
		for v := 0; v < 256; v++ {
			in[0] = float64(float32(float64(v) / 255))
			t.lut.eval(in[:1], out[:])
			for c := 0; c < t.nOut; c++ {
				lut[v*t.nOut+c] = to8(out[c])
			}
		}
		f.lut1 = lut
	})
}

func newFast8(t *Transform) *fast8 {
	f := &fast8{t: t}
	st := t.lut.stages
	if len(st) > 0 {
		if c, ok := st[0].(curvesStage); ok {
			f.pre = c
			st = st[1:]
		}
	}
	if len(st) > 0 {
		if c, ok := st[len(st)-1].(curvesStage); ok {
			f.post = c
			st = st[:len(st)-1]
		}
	}
	f.mid = st
	if len(st) == 1 {
		if m, ok := st[0].(*matrixStage); ok {
			f.affine = m
		}
	}
	if f.affine == nil && len(st) > 0 && f.pre != nil {
		// Interpolate in the device encoding, which is closer to
		// perceptually uniform than the linearised one.
		f.mid = append([]stage{f.pre}, st...)
		f.pre = nil
	}
	f.mi, f.mo = f.computeMidChannels()
	return f
}

func (f *fast8) midChannels() (int, int) { return f.mi, f.mo }

func (f *fast8) computeMidChannels() (int, int) {
	in, out := f.t.nIn, f.t.nOut
	if len(f.mid) > 0 {
		in, _ = f.mid[0].channels()
		_, out = f.mid[len(f.mid)-1].channels()
	} else if f.pre != nil {
		in, out = len(f.pre), len(f.pre)
	} else if f.post != nil {
		in, out = len(f.post), len(f.post)
	}
	return in, out
}

func (f *fast8) evalMid(in, out []float64) {
	var a, b [maxStageChannels]float64
	n, _ := f.midChannels()
	copy(a[:], in[:n])
	cur, next := a[:], b[:]
	for _, s := range f.mid {
		s.eval(cur, next)
		cur, next = next, cur
	}
	_, m := f.midChannels()
	copy(out[:m], cur[:m])
}

func (f *fast8) setup() {
	nIn := f.t.nIn
	if f.pre != nil {
		f.pre8 = make([][256]float32, nIn)
		for c := range f.pre8 {
			for v := 0; v < 256; v++ {
				f.pre8[c][v] = float32(f.pre[c].eval(float64(float32(float64(v) / 255))))
			}
		}
	}
	mi, mo := f.midChannels()
	if f.affine == nil && len(f.mid) > 0 && (mi == 3 || mi == 4) {
		n := 33
		if mi == 4 {
			n = 17
		}
		f.gridN = n
		f.gridOpta = make([]int, mi)
		f.gridOpta[mi-1] = mo
		for i := mi - 2; i >= 0; i-- {
			f.gridOpta[i] = f.gridOpta[i+1] * n
		}
		total := 1
		for i := 0; i < mi; i++ {
			total *= n
		}
		f.grid = make([]float32, total*mo)
		var in, out [maxStageChannels]float64
		for k := 0; k < total; k++ {
			r := k
			for i := mi - 1; i >= 0; i-- {
				in[i] = float64(float32(float64(r%n) / float64(n-1)))
				r /= n
			}
			f.evalMid(in[:mi], out[:])
			for o := 0; o < mo; o++ {
				f.grid[k*mo+o] = float32(out[o])
			}
		}
	}
}

// postValue applies the trailing curves to channel c of value v.
func (f *fast8) postExact(c int, v float64) float64 {
	if f.post == nil {
		return v
	}
	return f.post[c].eval(float64(float32(v)))
}

func (f *fast8) setup8() {
	f.onceGrid.Do(f.setup)
	f.once8.Do(func() {
		if f.post == nil {
			return
		}
		f.post8 = make([][]uint8, len(f.post))
		f.low8 = make([][]uint8, len(f.post))
		for c := range f.post8 {
			t := make([]uint8, 65536)
			for i := range t {
				t[i] = to8(f.post[c].eval(float64(float32(float64(i) / 65535))))
			}
			f.post8[c] = t
			l := make([]uint8, lowSteps+1)
			for i := range l {
				l[i] = to8(f.post[c].eval(float64(float32(float64(i) / (256 * lowSteps)))))
			}
			f.low8[c] = l
		}
	})
}

func (f *fast8) setup16() {
	f.onceGrid.Do(f.setup)
	f.once16.Do(func() {
		nIn := f.t.nIn
		if f.pre != nil {
			f.pre16 = make([][]float32, nIn)
			for c := range f.pre16 {
				t := make([]float32, 65536)
				for v := range t {
					t[v] = float32(f.pre[c].eval(float64(float32(float64(v) / 65535))))
				}
				f.pre16[c] = t
			}
		}
		if f.post != nil {
			f.post16 = make([][]uint16, len(f.post))
			for c := range f.post16 {
				t := make([]uint16, 65536)
				for i := range t {
					t[i] = saturateWord(f.post[c].eval(float64(float32(float64(i)/65535))) * 65535)
				}
				f.post16[c] = t
			}
		}
	})
}

// to8 is LittleCMS's float -> 16 -> 8 bit output path.
func to8(v float64) uint8 {
	w := uint32(saturateWord(v * 65535))
	return uint8((w*65281 + 8388608) >> 24)
}

// middle runs the middle part on in (already through the leading
// curves) and leaves the result in out.
func (f *fast8) middle(in, out []float64) {
	switch {
	case f.affine != nil:
		f.affine.eval(in, out)
	case f.grid != nil:
		mi, _ := f.midChannels()
		if mi == 3 {
			f.tetra(in, out, 0)
		} else {
			f.interp4(in, out)
		}
	case len(f.mid) > 0:
		f.evalMid(in, out)
	default:
		n, _ := f.midChannels()
		copy(out[:n], in[:n])
	}
}

func clamp01(v float64) float64 {
	if !(v > 0) { // and NaN
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// tetra interpolates the 3-input grid (offset base) tetrahedrally, as
// LittleCMS's TetrahedralInterpFloat.
func (f *fast8) tetra(in, out []float64, base int) {
	n := f.gridN
	_, mo := f.midChannels()
	o := f.gridOpta[len(f.gridOpta)-3:]
	px := clamp01(in[0]) * float64(n-1)
	py := clamp01(in[1]) * float64(n-1)
	pz := clamp01(in[2]) * float64(n-1)
	x0, y0, z0 := int(px), int(py), int(pz)
	rx, ry, rz := px-float64(x0), py-float64(y0), pz-float64(z0)
	X0, Y0, Z0 := base+o[0]*x0, o[1]*y0, o[2]*z0
	X1, Y1, Z1 := X0, Y0, Z0
	if x0 < n-1 {
		X1 += o[0]
	}
	if y0 < n-1 {
		Y1 += o[1]
	}
	if z0 < n-1 {
		Z1 += o[2]
	}
	g := f.grid
	// Pick the tetrahedron once; its corners are A (X0Y0Z0), B, C and
	// D (X1Y1Z1), with weights along the ordered axes.
	var b1, b2 int
	var w1, w2, w3 float64
	X1Y1Z1 := X1 + Y1 + Z1
	base0 := X0 + Y0 + Z0
	switch {
	case rx >= ry && ry >= rz:
		b1, b2, w1, w2, w3 = X1+Y0+Z0, X1+Y1+Z0, rx, ry, rz
	case rx >= rz && rz >= ry:
		b1, b2, w1, w2, w3 = X1+Y0+Z0, X1+Y0+Z1, rx, rz, ry
	case rz >= rx && rx >= ry:
		b1, b2, w1, w2, w3 = X0+Y0+Z1, X1+Y0+Z1, rz, rx, ry
	case ry >= rx && rx >= rz:
		b1, b2, w1, w2, w3 = X0+Y1+Z0, X1+Y1+Z0, ry, rx, rz
	case ry >= rz && rz >= rx:
		b1, b2, w1, w2, w3 = X0+Y1+Z0, X0+Y1+Z1, ry, rz, rx
	default:
		b1, b2, w1, w2, w3 = X0+Y0+Z1, X0+Y1+Z1, rz, ry, rx
	}
	for c := 0; c < mo; c++ {
		c0 := float64(g[base0+c])
		v1 := float64(g[b1+c])
		v2 := float64(g[b2+c])
		v3 := float64(g[X1Y1Z1+c])
		out[c] = c0 + (v1-c0)*w1 + (v2-v1)*w2 + (v3-v2)*w3
	}
}

func (f *fast8) interp4(in, out []float64) {
	n := f.gridN
	_, mo := f.midChannels()
	pk := clamp01(in[0]) * float64(n-1)
	k0 := int(pk)
	rk := pk - float64(k0)
	K0 := f.gridOpta[0] * k0
	K1 := K0
	if k0 < n-1 {
		K1 += f.gridOpta[0]
	}
	var a, b [maxChannels]float64
	f.tetra(in[1:], a[:], K0)
	f.tetra(in[1:], b[:], K1)
	for c := 0; c < mo; c++ {
		out[c] = a[c] + (b[c]-a[c])*rk
	}
}

// Bytes converts interleaved 8-bit pixels from src to dst (SrcChannels
// and DstChannels bytes per pixel; Lab is LittleCMS's 8-bit v4 encoding
// with L* scaled to 0..255 and a*, b* offset by 128). Results are within
// one level of the exact conversion. It returns the number of pixels
// converted.
func (t *Transform) Bytes(dst, src []byte) int {
	f := t.fast
	f.setup8()
	n := len(src) / t.nIn
	if m := len(dst) / t.nOut; m < n {
		n = m
	}
	if t.nIn == 1 {
		f.buildLUT1()
	}
	if f.affine3() {
		f.bytesAffine3(dst, src, n)
		return n
	}
	var in, mid [maxStageChannels]float64
	mo := f.mo
	for i := 0; i < n; i++ {
		s := src[i*t.nIn : (i+1)*t.nIn]
		d := dst[i*t.nOut : (i+1)*t.nOut]
		if f.lut1 != nil {
			copy(d, f.lut1[int(s[0])*t.nOut:])
			continue
		}
		for c, v := range s {
			if f.pre8 != nil {
				in[c] = float64(f.pre8[c][v])
			} else {
				in[c] = float64(float32(float64(v) / 255))
			}
		}
		f.middle(in[:], mid[:])
		for c := 0; c < mo; c++ {
			d[c] = f.post8Value(c, mid[c])
		}
	}
	return n
}

// lowSteps is the resolution of the table for trailing-curve inputs
// below 1/256, where curves such as x^(1/2.2) are steep.
const lowSteps = 4096

func (f *fast8) post8Value(c int, v float64) uint8 {
	if f.post == nil {
		return to8(v)
	}
	if v >= 1.0/256 && v <= 1 {
		return f.post8[c][int(v*65535+0.5)]
	}
	if v >= 1.0/(256*lowSteps) && v < 1.0/256 {
		return f.low8[c][int(v*(256*lowSteps)+0.5)]
	}
	return to8(f.postExact(c, v))
}

// Words is Bytes for 16-bit samples.
func (t *Transform) Words(dst, src []uint16) int {
	f := t.fast
	f.setup16()
	n := len(src) / t.nIn
	if m := len(dst) / t.nOut; m < n {
		n = m
	}
	var in, mid [maxStageChannels]float64
	_, mo := f.midChannels()
	for i := 0; i < n; i++ {
		s := src[i*t.nIn : (i+1)*t.nIn]
		d := dst[i*t.nOut : (i+1)*t.nOut]
		for c, v := range s {
			if f.pre16 != nil {
				in[c] = float64(f.pre16[c][v])
			} else {
				in[c] = float64(float32(float64(v) / 65535))
			}
		}
		f.middle(in[:], mid[:])
		for c := 0; c < mo; c++ {
			v := mid[c]
			switch {
			case f.post == nil:
				d[c] = saturateWord(v * 65535)
			case v >= 1.0/256 && v <= 1:
				d[c] = f.post16[c][saturateWord(v*65535)]
			default:
				d[c] = saturateWord(f.postExact(c, v) * 65535)
			}
		}
	}
	return n
}

func (f *fast8) affine3() bool {
	a := f.affine
	return a != nil && a.rows == 3 && a.cols == 3 && f.pre != nil && f.post != nil && f.t.nIn == 3 && f.t.nOut == 3
}

// bytesAffine3 is the common RGB matrix/TRC case: input tables, a 3x3
// matrix with offset, output tables.
func (f *fast8) bytesAffine3(dst, src []byte, n int) {
	m := f.affine.m
	var o0, o1, o2 float64
	if f.affine.off != nil {
		o0, o1, o2 = f.affine.off[0], f.affine.off[1], f.affine.off[2]
	}
	p0, p1, p2 := &f.pre8[0], &f.pre8[1], &f.pre8[2]
	q0, q1, q2 := f.post8[0], f.post8[1], f.post8[2]
	out := func(c int, q []uint8, v float64) uint8 {
		if v >= 1.0/256 && v <= 1 {
			return q[int(v*65535+0.5)]
		}
		return f.post8Value(c, v)
	}
	for i := 0; i < n; i++ {
		s := src[3*i : 3*i+3 : 3*i+3]
		r, g, b := float64(p0[s[0]]), float64(p1[s[1]]), float64(p2[s[2]])
		x := float64(float32(r*m[0] + g*m[1] + b*m[2] + o0))
		y := float64(float32(r*m[3] + g*m[4] + b*m[5] + o1))
		z := float64(float32(r*m[6] + g*m[7] + b*m[8] + o2))
		d := dst[3*i : 3*i+3 : 3*i+3]
		d[0] = out(0, q0, x)
		d[1] = out(1, q1, y)
		d[2] = out(2, q2, z)
	}
}
