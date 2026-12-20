package icc

import (
	"errors"
	"fmt"
	"math"
)

// Profile linking, ported from LittleCMS's cmsio1.c, cmscnvrt.c and
// cmssamp.c.

type mat3 [9]float64 // row-major

func identity3() mat3 { return mat3{1, 0, 0, 0, 1, 0, 0, 0, 1} }

func (a mat3) mul(b mat3) mat3 {
	var r mat3
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			r[i*3+j] = a[i*3]*b[j] + a[i*3+1]*b[3+j] + a[i*3+2]*b[6+j]
		}
	}
	return r
}

func (a mat3) eval(v [3]float64) [3]float64 {
	return [3]float64{
		a[0]*v[0] + a[1]*v[1] + a[2]*v[2],
		a[3]*v[0] + a[4]*v[1] + a[5]*v[2],
		a[6]*v[0] + a[7]*v[1] + a[8]*v[2],
	}
}

// inverse is _cmsMAT3inverse, which refuses determinants under 0.0001.
func (a mat3) inverse() (mat3, bool) {
	c0 := a[4]*a[8] - a[5]*a[7]
	c1 := -a[3]*a[8] + a[5]*a[6]
	c2 := a[3]*a[7] - a[4]*a[6]
	det := a[0]*c0 + a[1]*c1 + a[2]*c2
	if math.Abs(det) < detTolerance {
		return mat3{}, false
	}
	return mat3{
		c0 / det, (a[2]*a[7] - a[1]*a[8]) / det, (a[1]*a[5] - a[2]*a[4]) / det,
		c1 / det, (a[0]*a[8] - a[2]*a[6]) / det, (a[2]*a[3] - a[0]*a[5]) / det,
		c2 / det, (a[1]*a[6] - a[0]*a[7]) / det, (a[0]*a[4] - a[1]*a[3]) / det,
	}, true
}

var bradford = mat3{0.8951, 0.2664, -0.1614, -0.7502, 1.7135, 0.0367, 0.0389, -0.0685, 1.0296}

// adaptationMatrix is _cmsAdaptationMatrix with the Bradford cone matrix.
func adaptationMatrix(from, to xyz) (mat3, bool) {
	inv, ok := bradford.inverse()
	if !ok {
		return mat3{}, false
	}
	src := bradford.eval([3]float64{from.X, from.Y, from.Z})
	dst := bradford.eval([3]float64{to.X, to.Y, to.Z})
	for _, v := range src {
		if math.Abs(v) < detTolerance {
			return mat3{}, false
		}
	}
	cone := mat3{dst[0] / src[0], 0, 0, 0, dst[1] / src[1], 0, 0, 0, dst[2] / src[2]}
	return inv.mul(cone.mul(bradford)), true
}

func (p *Profile) xyzTag(s string) (xyz, bool) {
	v, ok := p.tag(s).(xyz)
	return v, ok
}

func (p *Profile) curveTag(s string) *curve {
	c, _ := p.tag(s).(*curve)
	return c
}

// mediaWhitePoint is _cmsReadMediaWhitePoint.
func (p *Profile) mediaWhitePoint() xyz {
	w, ok := p.xyzTag("wtpt")
	if !ok {
		return d50
	}
	if p.Version < 0x04000000 && p.Class == ClassDisplay {
		return d50
	}
	return w
}

func (p *Profile) rgbToXYZ() (mat3, bool) {
	r, ok1 := p.xyzTag("rXYZ")
	g, ok2 := p.xyzTag("gXYZ")
	b, ok3 := p.xyzTag("bXYZ")
	if !ok1 || !ok2 || !ok3 {
		return mat3{}, false
	}
	return mat3{r.X, g.X, b.X, r.Y, g.Y, b.Y, r.Z, g.Z, b.Z}, true
}

var errNoModel = errors.New("icc: profile has no usable model for this direction")

const inpAdj = 1 / maxEncodableXYZ

func matStage(m mat3, scale float64) *matrixStage {
	s := &matrixStage{rows: 3, cols: 3, m: make([]float64, 9)}
	for i, v := range m {
		s.m[i] = v * scale
	}
	return s
}

func (p *Profile) grayInput() (*pipeline, error) {
	trc := p.curveTag("kTRC")
	if trc == nil {
		return nil, errNoModel
	}
	l := &pipeline{}
	if p.PCS == SpaceLab {
		empty := tableCurve([]uint16{0x8080, 0x8080})
		l.add(&matrixStage{rows: 3, cols: 1, m: []float64{1, 1, 1}})
		l.add(curvesStage{trc, empty, empty})
	} else {
		l.add(curvesStage{trc})
		l.add(&matrixStage{rows: 3, cols: 1, m: []float64{inpAdj * d50X, inpAdj * d50Y, inpAdj * d50Z}})
	}
	return l, nil
}

func (p *Profile) rgbInput() (*pipeline, error) {
	m, ok := p.rgbToXYZ()
	r, g, b := p.curveTag("rTRC"), p.curveTag("gTRC"), p.curveTag("bTRC")
	if !ok || r == nil || g == nil || b == nil {
		return nil, errNoModel
	}
	l := &pipeline{}
	l.add(curvesStage{r, g, b})
	l.add(matStage(m, inpAdj))
	if p.PCS == SpaceLab {
		l.add(xyz2labStage{})
	}
	return l, nil
}

func (p *Profile) grayOutput() (*pipeline, error) {
	trc := p.curveTag("kTRC")
	if trc == nil {
		return nil, errNoModel
	}
	rev := trc.reverse()
	l := &pipeline{}
	if p.PCS == SpaceLab {
		l.add(&matrixStage{rows: 1, cols: 3, m: []float64{1, 0, 0}})
	} else {
		l.add(&matrixStage{rows: 1, cols: 3, m: []float64{0, maxEncodableXYZ * d50Y, 0}})
	}
	l.add(curvesStage{rev})
	return l, nil
}

func (p *Profile) rgbOutput() (*pipeline, error) {
	m, ok := p.rgbToXYZ()
	if !ok {
		return nil, errNoModel
	}
	inv, ok := m.inverse()
	if !ok {
		return nil, errNoModel
	}
	r, g, b := p.curveTag("rTRC"), p.curveTag("gTRC"), p.curveTag("bTRC")
	if r == nil || g == nil || b == nil {
		return nil, errNoModel
	}
	l := &pipeline{}
	if p.PCS == SpaceLab {
		l.add(lab2xyzStage{})
	}
	l.add(matStage(inv, maxEncodableXYZ))
	l.add(curvesStage{r.reverse(), g.reverse(), b.reverse()})
	return l, nil
}

var (
	a2bTags = [4]string{"A2B0", "A2B1", "A2B2", "A2B1"}
	b2aTags = [4]string{"B2A0", "B2A1", "B2A2", "B2A1"}
	d2bTags = [4]string{"D2B0", "D2B1", "D2B2", "D2B3"}
	b2dTags = [4]string{"B2D0", "B2D1", "B2D2", "B2D3"}
)

// lut returns a copy of a LUT tag, or an error if the tag is present but
// unreadable.
func (p *Profile) lut(s string) (*pipeline, error) {
	l, ok := p.tag(s).(*pipeline)
	if !ok {
		return nil, fmt.Errorf("icc: unreadable %s tag", s)
	}
	return l.dup(), nil
}

func setTrilinear(l *pipeline) {
	for _, s := range l.stages {
		if c, ok := s.(*clutStage); ok {
			c.c.trilinear = true
		}
	}
}

// inputLUT is _cmsReadInputLUT.
func (p *Profile) inputLUT(intent Intent) (*pipeline, error) {
	if p.Class == ClassNamedColor {
		return nil, fmt.Errorf("%w: named colour profile", ErrUnsupported)
	}
	if intent <= AbsoluteColorimetric {
		if p.has(d2bTags[intent]) {
			l, err := p.lut(d2bTags[intent])
			if err != nil {
				return nil, err
			}
			return floatLUT(l, p.ColorSpace, p.PCS), nil
		}
		t := a2bTags[intent]
		if !p.has(t) {
			t = a2bTags[0]
		}
		if p.has(t) {
			l, err := p.lut(t)
			if err != nil {
				return nil, err
			}
			if l.origTyp != typMft2 || p.PCS != SpaceLab {
				return l, nil
			}
			if p.ColorSpace == SpaceLab {
				l.prepend(labV4toV2())
			}
			l.add(labV2toV4())
			return l, nil
		}
	}
	if p.ColorSpace == SpaceGray {
		return p.grayInput()
	}
	return p.rgbInput()
}

// outputLUT is _cmsReadOutputLUT.
func (p *Profile) outputLUT(intent Intent) (*pipeline, error) {
	if intent <= AbsoluteColorimetric {
		if p.has(b2dTags[intent]) {
			l, err := p.lut(b2dTags[intent])
			if err != nil {
				return nil, err
			}
			return floatLUT(l, p.PCS, p.ColorSpace), nil
		}
		t := b2aTags[intent]
		if !p.has(t) {
			t = b2aTags[0]
		}
		if p.has(t) {
			l, err := p.lut(t)
			if err != nil {
				return nil, err
			}
			if p.PCS == SpaceLab {
				setTrilinear(l)
			}
			if l.origTyp != typMft2 || p.PCS != SpaceLab {
				return l, nil
			}
			l.prepend(labV4toV2())
			if p.ColorSpace == SpaceLab {
				l.add(labV2toV4())
			}
			return l, nil
		}
	}
	if p.ColorSpace == SpaceGray {
		return p.grayOutput()
	}
	return p.rgbOutput()
}

// devicelinkLUT is _cmsReadDevicelinkLUT.
func (p *Profile) devicelinkLUT(intent Intent) (*pipeline, error) {
	if intent > AbsoluteColorimetric {
		return nil, errNoModel
	}
	if p.Class == ClassNamedColor {
		return nil, fmt.Errorf("%w: named colour profile", ErrUnsupported)
	}
	if p.has(d2bTags[intent]) {
		l, err := p.lut(d2bTags[intent])
		if err != nil {
			return nil, err
		}
		return floatLUT(l, p.ColorSpace, p.PCS), nil
	}
	if p.has(d2bTags[0]) {
		// LittleCMS returns this fallback without the normalisations.
		return p.lut(d2bTags[0])
	}
	t := a2bTags[intent]
	if !p.has(t) {
		t = a2bTags[0]
		if !p.has(t) {
			return nil, errNoModel
		}
	}
	l, err := p.lut(t)
	if err != nil {
		return nil, err
	}
	if p.PCS == SpaceLab {
		setTrilinear(l)
	}
	if l.origTyp != typMft2 {
		return l, nil
	}
	if p.ColorSpace == SpaceLab {
		l.prepend(labV4toV2())
	}
	if p.PCS == SpaceLab {
		l.add(labV2toV4())
	}
	return l, nil
}

const (
	usedAsInput  = 0
	usedAsOutput = 1
)

// isCLUT is cmsIsCLUT.
func (p *Profile) isCLUT(intent Intent, dir int) bool {
	if p.Class == ClassLink {
		return p.Intent == intent
	}
	if intent > AbsoluteColorimetric {
		return false
	}
	if dir == usedAsInput {
		return p.has(a2bTags[intent])
	}
	return p.has(b2aTags[intent])
}

// intentSupported is cmsIsIntentSupported.
func (p *Profile) intentSupported(intent Intent, dir int) bool {
	return p.isCLUT(intent, dir) || p.IsMatrixShaper()
}

func isPCS(s Signature) bool { return s == SpaceXYZ || s == SpaceLab }

func compatibleSpaces(a, b Signature) bool {
	if a == b {
		return true
	}
	if (a == sig("4CLR") && b == SpaceCMYK) || (a == SpaceCMYK && b == sig("4CLR")) {
		return true
	}
	return isPCS(a) && isPCS(b)
}

// maxDepth bounds the nesting of black point detection, which builds
// transforms of its own.
const maxDepth = 4

var errDepth = errors.New("icc: black point detection nested too deeply")

// link is _cmsLinkProfiles plus DefaultICCintents with an adaptation state
// of 1. It returns the pipeline and its entry and exit colour spaces.
func link(profiles []*Profile, intents []Intent, bpc []bool, depth int) (*pipeline, Signature, Signature, error) {
	if depth > maxDepth {
		return nil, 0, 0, errDepth
	}
	bpc = append([]bool(nil), bpc...)
	for i, p := range profiles {
		if intents[i] == AbsoluteColorimetric {
			bpc[i] = false
		}
		if (intents[i] == Perceptual || intents[i] == Saturation) && p.Version >= 0x04000000 {
			bpc[i] = true
		}
	}
	if intents[0] > AbsoluteColorimetric {
		return nil, 0, 0, fmt.Errorf("%w: intent %d", ErrUnsupported, intents[0])
	}
	result := &pipeline{}
	current := profiles[0].ColorSpace
	entry := current
	var spaceOut Signature
	for i, p := range profiles {
		isLink := p.Class == ClassLink || p.Class == ClassAbstract
		var isInput bool
		if i == 0 && !isLink {
			isInput = true
		} else {
			isInput = !isPCS(current)
		}
		var spaceIn Signature
		if isInput || isLink {
			spaceIn, spaceOut = p.ColorSpace, p.PCS
		} else {
			spaceIn, spaceOut = p.PCS, p.ColorSpace
		}
		if !compatibleSpaces(spaceIn, current) {
			return nil, 0, 0, fmt.Errorf("icc: colour space mismatch (%v to %v)", current, spaceIn)
		}
		var l *pipeline
		var err error
		if isLink || (p.Class == ClassNamedColor && len(profiles) == 1) {
			l, err = p.devicelinkLUT(intents[i])
			if err != nil {
				return nil, 0, 0, err
			}
			m, off := identity3(), [3]float64{}
			if p.Class == ClassAbstract && i > 0 {
				m, off, err = computeConversion(i, profiles, intents[i], bpc[i], depth)
				if err != nil {
					return nil, 0, 0, err
				}
			}
			if err := addConversion(result, current, spaceIn, m, off); err != nil {
				return nil, 0, 0, err
			}
		} else if isInput {
			l, err = p.inputLUT(intents[i])
			if err != nil {
				return nil, 0, 0, err
			}
		} else {
			l, err = p.outputLUT(intents[i])
			if err != nil {
				return nil, 0, 0, err
			}
			m, off, err := computeConversion(i, profiles, intents[i], bpc[i], depth)
			if err != nil {
				return nil, 0, 0, err
			}
			if err := addConversion(result, current, spaceIn, m, off); err != nil {
				return nil, 0, 0, err
			}
		}
		if len(result.stages) == 0 && len(l.stages) == 0 {
			result.nIn, result.nOut = l.nIn, l.nOut
		}
		result.cat(l)
		if !result.consistent() {
			return nil, 0, 0, errBadLUT
		}
		current = spaceOut
	}
	if Channels(spaceOut) != result.nOut {
		return nil, 0, 0, fmt.Errorf("icc: pipeline gives %d channels for %v", result.nOut, spaceOut)
	}
	if Channels(entry) != result.nIn {
		return nil, 0, 0, fmt.Errorf("icc: pipeline takes %d channels for %v", result.nIn, entry)
	}
	result.preOptimize()
	return result, entry, spaceOut, nil
}

// computeConversion is ComputeConversion: the PCS-to-PCS step between
// profile i-1 and profile i.
func computeConversion(i int, profiles []*Profile, intent Intent, bpc bool, depth int) (mat3, [3]float64, error) {
	m, off := identity3(), [3]float64{}
	if intent == AbsoluteColorimetric {
		wIn := profiles[i-1].mediaWhitePoint()
		wOut := profiles[i].mediaWhitePoint()
		m = mat3{wIn.X / wOut.X, 0, 0, 0, wIn.Y / wOut.Y, 0, 0, 0, wIn.Z / wOut.Z}
	} else if bpc {
		in := detectBlackPoint(profiles[i-1], intent, depth+1)
		out := detectDestinationBlackPoint(profiles[i], intent, depth+1)
		if in != out {
			m, off = blackPointCompensation(in, out)
		}
	}
	for k := range off {
		off[k] /= maxEncodableXYZ
	}
	return m, off, nil
}

func blackPointCompensation(in, out xyz) (mat3, [3]float64) {
	tx, ty, tz := in.X-d50X, in.Y-d50Y, in.Z-d50Z
	ax := (out.X - d50X) / tx
	ay := (out.Y - d50Y) / ty
	az := (out.Z - d50Z) / tz
	bx := -d50X * (out.X - in.X) / tx
	by := -d50Y * (out.Y - in.Y) / ty
	bz := -d50Z * (out.Z - in.Z) / tz
	return mat3{ax, 0, 0, 0, ay, 0, 0, 0, az}, [3]float64{bx, by, bz}
}

func isEmptyLayer(m mat3, off [3]float64) bool {
	id := identity3()
	diff := 0.0
	for i := range m {
		diff += math.Abs(m[i] - id[i])
	}
	for _, v := range off {
		diff += math.Abs(v)
	}
	return diff < 0.002
}

func addConversion(l *pipeline, in, out Signature, m mat3, off [3]float64) error {
	mat := func() *matrixStage {
		s := &matrixStage{rows: 3, cols: 3, m: append([]float64(nil), m[:]...), off: append([]float64(nil), off[:]...)}
		return s
	}
	switch in {
	case SpaceXYZ:
		switch out {
		case SpaceXYZ:
			if !isEmptyLayer(m, off) {
				l.add(mat())
			}
		case SpaceLab:
			if !isEmptyLayer(m, off) {
				l.add(mat())
			}
			l.add(xyz2labStage{})
		default:
			return errors.New("icc: colour space mismatch")
		}
	case SpaceLab:
		switch out {
		case SpaceXYZ:
			l.add(lab2xyzStage{})
			if !isEmptyLayer(m, off) {
				l.add(mat())
			}
		case SpaceLab:
			if !isEmptyLayer(m, off) {
				l.add(lab2xyzStage{})
				l.add(mat())
				l.add(xyz2labStage{})
			}
		default:
			return errors.New("icc: colour space mismatch")
		}
	default:
		if in != out {
			return errors.New("icc: colour space mismatch")
		}
	}
	return nil
}

// Black point detection (cmssamp.c).

var perceptualBlack = xyz{0.00336, 0.0034731, 0.00287}

func isInkSpace(s Signature) bool {
	switch s {
	case SpaceCMYK, SpaceCMY:
		return true
	}
	str := s.String()
	if len(str) == 4 && str[:3] == "MCH" {
		return true
	}
	if len(str) == 4 && str[1:] == "CLR" {
		return true
	}
	return false
}

func detectBlackPoint(p *Profile, intent Intent, depth int) xyz {
	if p.Class == ClassLink || p.Class == ClassAbstract || p.Class == ClassNamedColor {
		return xyz{}
	}
	if intent != Perceptual && intent != RelativeColorimetric && intent != Saturation {
		return xyz{}
	}
	if p.Version >= 0x04000000 && (intent == Perceptual || intent == Saturation) {
		if p.IsMatrixShaper() {
			return blackPointAsDarkerColorant(p, RelativeColorimetric, depth)
		}
		return perceptualBlack
	}
	if intent == RelativeColorimetric && p.Class == ClassOutput && isInkSpace(p.ColorSpace) {
		return blackPointUsingPerceptualBlack(p, depth)
	}
	return blackPointAsDarkerColorant(p, intent, depth)
}

// darkestColorant is _cmsEndPointsBySpace's black, in 16-bit units.
func darkestColorant(s Signature) []uint16 {
	switch s {
	case SpaceGray:
		return []uint16{0}
	case SpaceRGB:
		return []uint16{0, 0, 0}
	case SpaceLab:
		return []uint16{0, 0x8080, 0x8080}
	case SpaceCMYK:
		return []uint16{0xffff, 0xffff, 0xffff, 0xffff}
	case SpaceCMY:
		return []uint16{0xffff, 0xffff, 0xffff}
	}
	return nil
}

func blackPointAsDarkerColorant(p *Profile, intent Intent, depth int) xyz {
	if !p.intentSupported(intent, usedAsInput) {
		return xyz{}
	}
	black := darkestColorant(p.ColorSpace)
	if black == nil || len(black) != Channels(p.ColorSpace) {
		return xyz{}
	}
	l, _, _, err := link([]*Profile{p, lab2Profile}, []Intent{intent, intent}, []bool{false, false}, depth)
	if err != nil || l.nIn != len(black) {
		return xyz{}
	}
	in := make([]float64, len(black))
	for i, v := range black {
		in[i] = float64(float32(float64(v) / 65535))
	}
	var out [maxStageChannels]float64
	l.eval(in, out[:])
	L := out[0] * 100
	if L > 95 || L < 0 {
		L = 0
	} else if L > 50 {
		L = 50
	}
	x, y, z := lab2xyz(L, 0, 0)
	return xyz{x, y, z}
}

func roundTrip(p *Profile, intent Intent, depth int) (*pipeline, error) {
	l, _, _, err := link([]*Profile{lab4Profile, p, p, lab4Profile},
		[]Intent{RelativeColorimetric, intent, RelativeColorimetric, RelativeColorimetric},
		[]bool{false, false, false, false}, depth)
	return l, err
}

func evalLab(l *pipeline, L, a, b float64) (float64, float64, float64) {
	in := []float64{L / 100, (a + 128) / 255, (b + 128) / 255}
	for i := range in {
		in[i] = float64(float32(in[i]))
	}
	var out [maxStageChannels]float64
	l.eval(in, out[:])
	return out[0] * 100, out[1]*255 - 128, out[2]*255 - 128
}

func blackPointUsingPerceptualBlack(p *Profile, depth int) xyz {
	if !p.intentSupported(Perceptual, usedAsInput) {
		return xyz{}
	}
	l, err := roundTrip(p, Perceptual, depth)
	if err != nil {
		return xyz{}
	}
	L, _, _ := evalLab(l, 0, 0, 0)
	if L > 50 {
		L = 50
	}
	x, y, z := lab2xyz(L, 0, 0)
	return xyz{x, y, z}
}

func detectDestinationBlackPoint(p *Profile, intent Intent, depth int) xyz {
	if p.Class == ClassLink || p.Class == ClassAbstract || p.Class == ClassNamedColor {
		return xyz{}
	}
	if intent != Perceptual && intent != RelativeColorimetric && intent != Saturation {
		return xyz{}
	}
	if p.Version >= 0x04000000 && (intent == Perceptual || intent == Saturation) {
		if p.IsMatrixShaper() {
			return blackPointAsDarkerColorant(p, RelativeColorimetric, depth)
		}
		return perceptualBlack
	}
	cs := p.ColorSpace
	if !p.isCLUT(intent, usedAsOutput) || (cs != SpaceGray && cs != SpaceRGB && !isInkSpace(cs)) {
		return detectBlackPoint(p, intent, depth)
	}
	var iniL, iniA, iniB float64
	if intent == RelativeColorimetric {
		ini := detectBlackPoint(p, intent, depth)
		iniL, iniA, iniB = xyz2lab(ini.X, ini.Y, ini.Z)
	}
	rt, err := roundTrip(p, intent, depth)
	if err != nil {
		return xyz{}
	}
	var inRamp, outRamp [256]float64
	a := math.Min(50, math.Max(-50, iniA))
	b := math.Min(50, math.Max(-50, iniB))
	for l := 0; l < 256; l++ {
		L := float64(l) * 100 / 255
		outL, _, _ := evalLab(rt, L, a, b)
		inRamp[l], outRamp[l] = L, outL
	}
	for l := 254; l > 0; l-- {
		outRamp[l] = math.Min(outRamp[l], outRamp[l+1])
	}
	if !(outRamp[0] < outRamp[255]) {
		return xyz{}
	}
	minL, maxL := outRamp[0], outRamp[255]
	if intent == RelativeColorimetric {
		straight := true
		for l := 0; l < 256; l++ {
			if !(inRamp[l] <= minL+0.2*(maxL-minL) || math.Abs(inRamp[l]-outRamp[l]) < 4) {
				straight = false
			}
		}
		if straight {
			x, y, z := lab2xyz(iniL, iniA, iniB)
			return xyz{x, y, z}
		}
	}
	lo, hi := 0.03, 0.25
	if intent == RelativeColorimetric {
		lo, hi = 0.1, 0.5
	}
	var xs, ys []float64
	for l := 0; l < 256; l++ {
		ff := (outRamp[l] - minL) / (maxL - minL)
		if ff >= lo && ff < hi {
			xs = append(xs, inRamp[l])
			ys = append(ys, ff)
		}
	}
	if len(xs) < 3 {
		return xyz{}
	}
	L := quadraticRoot(xs, ys)
	if L < 0 {
		L = 0
	}
	x, y, z := lab2xyz(L, iniA, iniB)
	return xyz{x, y, z}
}

// quadraticRoot is RootOfLeastSquaresFitQuadraticCurve.
func quadraticRoot(x, y []float64) float64 {
	n := len(x)
	if n < 4 {
		return 0
	}
	var sx, sx2, sx3, sx4, sy, syx, syx2 float64
	for i := range x {
		xn, yn := x[i], y[i]
		sx += xn
		sx2 += xn * xn
		sx3 += xn * xn * xn
		sx4 += xn * xn * xn * xn
		sy += yn
		syx += yn * xn
		syx2 += yn * xn * xn
	}
	m := mat3{float64(n), sx, sx2, sx, sx2, sx3, sx2, sx3, sx4}
	inv, ok := m.inverse()
	if !ok {
		return 0
	}
	res := inv.eval([3]float64{sy, syx, syx2})
	a, b, c := res[2], res[1], res[0]
	if math.Abs(a) < 1e-10 {
		if math.Abs(b) < 1e-10 {
			return 0
		}
		return math.Max(0, math.Min(50, -c/b))
	}
	d := b*b - 4*a*c
	if d <= 0 {
		return 0
	}
	return math.Max(0, math.Min(50, (-b+math.Sqrt(d))/(2*a)))
}
