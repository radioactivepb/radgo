package icc

import "math"

const (
	maxChannels      = 16  // cmsMAXCHANNELS
	maxInputDims     = 15  // MAX_INPUT_DIMENSIONS
	maxStageChannels = 128 // MAX_STAGE_CHANNELS

	maxEncodableXYZ  = 1 + 32767.0/32768
	d50X, d50Y, d50Z = 0.9642, 1.0, 0.8249
)

var d50 = xyz{d50X, d50Y, d50Z}

// A stage maps nIn values to nOut values in LittleCMS's internal 0..1
// encodings (Lab as v4 L/100, (a+128)/255; XYZ divided by maxEncodableXYZ).
type stage interface {
	channels() (in, out int)
	eval(in, out []float64)
}

type pipeline struct {
	stages  []stage
	nIn     int
	nOut    int
	origTyp Signature // tag type the pipeline was read from
}

func (p *pipeline) add(s stage) {
	if s == nil {
		return
	}
	i, o := s.channels()
	if len(p.stages) == 0 {
		p.nIn = i
	}
	p.nOut = o
	p.stages = append(p.stages, s)
}

func (p *pipeline) prepend(s stage) {
	i, _ := s.channels()
	if len(p.stages) == 0 {
		_, p.nOut = s.channels()
	}
	p.nIn = i
	p.stages = append([]stage{s}, p.stages...)
}

func (p *pipeline) cat(q *pipeline) {
	for _, s := range q.stages {
		p.add(s)
	}
}

// consistent reports whether consecutive stages agree on channel counts
// (BlessLUT).
func (p *pipeline) consistent() bool {
	for i := 1; i < len(p.stages); i++ {
		_, o := p.stages[i-1].channels()
		in, _ := p.stages[i].channels()
		if o != in {
			return false
		}
	}
	return true
}

func (p *pipeline) dup() *pipeline {
	q := *p
	q.stages = append([]stage(nil), p.stages...)
	for i, s := range q.stages {
		if c, ok := s.(*clutStage); ok {
			cc := *c
			cl := *c.c
			cc.c = &cl
			q.stages[i] = &cc
		}
	}
	return &q
}

func (p *pipeline) eval(in, out []float64) {
	var a, b [maxStageChannels]float64
	copy(a[:], in[:p.nIn])
	cur, next := a[:], b[:]
	for _, s := range p.stages {
		s.eval(cur, next)
		cur, next = next, cur
	}
	copy(out[:p.nOut], cur)
}

type curvesStage []*curve

func (s curvesStage) channels() (int, int) { return len(s), len(s) }
func (s curvesStage) eval(in, out []float64) {
	for i, c := range s {
		out[i] = float64(float32(c.eval(in[i])))
	}
}

type matrixStage struct {
	rows, cols int
	m          []float64
	off        []float64
	kind       int // what PreOptimize sees it as (kindMatrix etc.)
}

// Stage kinds that PreOptimize looks at.
const (
	kindMatrix = iota
	kindV2toV4
	kindV4toV2
	kindLab2Float // normalisations around floating-point tags
	kindFloat2Lab
	kindXYZ2Float
	kindFloat2XYZ
)

// identityStage copies its input (LittleCMS's identity curves and CLUTs,
// which PreOptimize removes).
type identityStage int

func (s identityStage) channels() (int, int)   { return int(s), int(s) }
func (s identityStage) eval(in, out []float64) { copy(out[:s], in[:s]) }

func (s *matrixStage) channels() (int, int) { return s.cols, s.rows }
func (s *matrixStage) eval(in, out []float64) {
	var tmp [maxStageChannels]float64
	for i := 0; i < s.rows; i++ {
		t := 0.0
		for j := 0; j < s.cols; j++ {
			t += in[j] * s.m[i*s.cols+j]
		}
		if s.off != nil {
			t += s.off[i]
		}
		tmp[i] = float64(float32(t))
	}
	copy(out[:s.rows], tmp[:s.rows])
}

type clutStage struct{ c *clut }

func (s *clutStage) channels() (int, int) { return s.c.nIn, s.c.nOut }
func (s *clutStage) eval(in, out []float64) {
	var i16, o16 [maxStageChannels]uint16
	for i := 0; i < s.c.nIn; i++ {
		i16[i] = saturateWord(float64(float32(in[i])) * 65535)
	}
	s.c.eval16(i16[:], o16[:])
	for i := 0; i < s.c.nOut; i++ {
		out[i] = float64(float32(float64(o16[i]) / 65535))
	}
}

type lab2xyzStage struct{}

func (lab2xyzStage) channels() (int, int) { return 3, 3 }
func (lab2xyzStage) eval(in, out []float64) {
	x, y, z := lab2xyz(in[0]*100, in[1]*255-128, in[2]*255-128)
	out[0] = float64(float32(x / maxEncodableXYZ))
	out[1] = float64(float32(y / maxEncodableXYZ))
	out[2] = float64(float32(z / maxEncodableXYZ))
}

type xyz2labStage struct{}

func (xyz2labStage) channels() (int, int) { return 3, 3 }
func (xyz2labStage) eval(in, out []float64) {
	l, a, b := xyz2lab(in[0]*maxEncodableXYZ, in[1]*maxEncodableXYZ, in[2]*maxEncodableXYZ)
	out[0] = float64(float32(l / 100))
	out[1] = float64(float32((a + 128) / 255))
	out[2] = float64(float32((b + 128) / 255))
}

func diagMatrix(v float64) *matrixStage {
	return &matrixStage{rows: 3, cols: 3, m: []float64{v, 0, 0, 0, v, 0, 0, 0, v}}
}

// Lab v2 <-> v4 16-bit encodings differ by 65535/65280 (cmsSigLabV2toV4).
func labV2toV4() *matrixStage {
	m := diagMatrix(65535.0 / 65280.0)
	m.kind = kindV2toV4
	return m
}

func labV4toV2() *matrixStage {
	m := diagMatrix(65280.0 / 65535.0)
	m.kind = kindV4toV2
	return m
}

// preOptimize is LittleCMS's PreOptimize, which runs on every transform
// even when optimisation is off: it drops identities and inverse pairs
// and multiplies adjacent 3x3 matrices.
func (p *pipeline) preOptimize() {
	for {
		opt := false
		var keep []stage
		for _, s := range p.stages {
			if _, ok := s.(identityStage); ok {
				opt = true
				continue
			}
			keep = append(keep, s)
		}
		p.stages = keep
		opt = p.remove2(func(a, b stage) bool {
			_, ok1 := a.(xyz2labStage)
			_, ok2 := b.(lab2xyzStage)
			return ok1 && ok2
		}) || opt
		opt = p.remove2(func(a, b stage) bool {
			_, ok1 := a.(lab2xyzStage)
			_, ok2 := b.(xyz2labStage)
			return ok1 && ok2
		}) || opt
		opt = p.remove2(func(a, b stage) bool { return matKind(a) == kindV4toV2 && matKind(b) == kindV2toV4 }) || opt
		opt = p.remove2(func(a, b stage) bool { return matKind(a) == kindV2toV4 && matKind(b) == kindV4toV2 }) || opt
		opt = p.remove2(func(a, b stage) bool { return matKind(a) == kindLab2Float && matKind(b) == kindFloat2Lab }) || opt
		opt = p.remove2(func(a, b stage) bool { return matKind(a) == kindXYZ2Float && matKind(b) == kindFloat2XYZ }) || opt
		opt = p.multiplyMatrix() || opt
		if !opt {
			return
		}
	}
}

func matKind(s stage) int {
	if m, ok := s.(*matrixStage); ok {
		return m.kind
	}
	return -1
}

func (p *pipeline) remove2(match func(a, b stage) bool) bool {
	any := false
	for i := 0; i+1 < len(p.stages); {
		if match(p.stages[i], p.stages[i+1]) {
			p.stages = append(p.stages[:i:i], p.stages[i+2:]...)
			any = true
			continue
		}
		i++
	}
	return any
}

// multiplyMatrix is _MultiplyMatrix, including its early exit when a pair
// of matrices has offsets or is not 3x3.
func (p *pipeline) multiplyMatrix() bool {
	any := false
	for i := 0; i+1 < len(p.stages); {
		a, ok1 := p.stages[i].(*matrixStage)
		b, ok2 := p.stages[i+1].(*matrixStage)
		if !ok1 || !ok2 || a.kind != kindMatrix || b.kind != kindMatrix {
			i++
			continue
		}
		if a.off != nil || b.off != nil || a.rows != 3 || a.cols != 3 || b.rows != 3 || b.cols != 3 {
			return false
		}
		var am, bm mat3
		copy(am[:], a.m)
		copy(bm[:], b.m)
		res := bm.mul(am)
		rest := append([]stage(nil), p.stages[i+2:]...)
		p.stages = p.stages[:i]
		ident := true
		id := identity3()
		for k := range res {
			if math.Abs(res[k]-id[k]) >= float64(float32(0.00001)) {
				ident = false
			}
		}
		if !ident {
			p.stages = append(p.stages, &matrixStage{rows: 3, cols: 3, m: res[:]})
		}
		p.stages = append(p.stages, rest...)
		any = true
	}
	return any
}

func labF(t float64) float64 {
	const limit = (24.0 / 116.0) * (24.0 / 116.0) * (24.0 / 116.0)
	if t <= limit {
		return (841.0/108.0)*t + (16.0 / 116.0)
	}
	return math.Pow(t, 1.0/3)
}

func labF1(t float64) float64 {
	const limit = 24.0 / 116.0
	if t <= limit {
		return (108.0 / 841.0) * (t - (16.0 / 116.0))
	}
	return t * t * t
}

// lab2xyz is cmsLab2XYZ with a D50 white.
func lab2xyz(l, a, b float64) (x, y, z float64) {
	fy := (l + 16) / 116
	fx := fy + 0.002*a
	fz := fy - 0.005*b
	return labF1(fx) * d50X, labF1(fy) * d50Y, labF1(fz) * d50Z
}

// xyz2lab is cmsXYZ2Lab with a D50 white.
func xyz2lab(x, y, z float64) (l, a, b float64) {
	fx := labF(x / d50X)
	fy := labF(y / d50Y)
	fz := labF(z / d50Z)
	return 116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)
}
