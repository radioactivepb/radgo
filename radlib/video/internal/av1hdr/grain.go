package av1hdr

import "slices"

// FilmGrain is film_grain_params. The autoregressive coefficients are as
// coded, with 128 added.
type FilmGrain struct {
	ApplyGrain  bool
	GrainSeed   uint16
	UpdateGrain bool
	// ParamsRefIdx is film_grain_params_ref_idx, the reference the
	// parameters were copied from when UpdateGrain is false.
	ParamsRefIdx uint8

	NumYPoints            uint8
	PointYValue           [14]uint8
	PointYScaling         [14]uint8
	ChromaScalingFromLuma bool
	NumCbPoints           uint8
	PointCbValue          [10]uint8
	PointCbScaling        [10]uint8
	NumCrPoints           uint8
	PointCrValue          [10]uint8
	PointCrScaling        [10]uint8
	GrainScalingMinus8    uint8
	ArCoeffLag            uint8
	ArCoeffsYPlus128      [24]uint8
	ArCoeffsCbPlus128     [25]uint8
	ArCoeffsCrPlus128     [25]uint8
	ArCoeffShiftMinus6    uint8
	GrainScaleShift       uint8
	CbMult, CbLumaMult    uint8
	CbOffset              uint16
	CrMult, CrLumaMult    uint8
	CrOffset              uint16
	OverlapFlag           bool
	ClipToRestrictedRange bool
}

// points reads a scaling function of at most len(value) points.
func points(r *bitReader, value, scaling []uint8) (uint8, error) {
	n := int(r.u8(4))
	if n > len(value) {
		return 0, invalid("%d film grain points", n)
	}
	for i := range n {
		value[i] = r.u8(8)
		scaling[i] = r.u8(8)
	}
	return uint8(n), nil
}

// filmGrain is film_grain_params.
func (p *frameParser) filmGrain() error {
	s, h, r := p.seq, &p.h, &p.r
	if !s.FilmGrainParamsPresent || (!h.ShowFrame && !h.ShowableFrame) {
		return nil
	}
	g := &h.FilmGrain
	g.ApplyGrain = r.flag()
	if !g.ApplyGrain {
		return nil
	}
	g.GrainSeed = uint16(r.f(16))
	g.UpdateGrain = h.FrameType != InterFrame || r.flag()
	if !g.UpdateGrain {
		idx := r.u8(3)
		if !slices.Contains(h.RefFrameIdx[:], idx) {
			return invalid("film grain from reference %d, which the frame does not use", idx)
		}
		ref, err := p.ref(idx) // load_grain_params
		if err != nil {
			return err
		}
		// If that has none, neither has this picture: ApplyGrain is false then.
		// libaom refers to pictures that are never shown, which have none.
		seed := g.GrainSeed
		*g = ref.grain
		g.GrainSeed, g.UpdateGrain, g.ParamsRefIdx = seed, false, idx
		return nil
	}
	var err error
	if g.NumYPoints, err = points(r, g.PointYValue[:], g.PointYScaling[:]); err != nil {
		return err
	}
	c := &s.Color
	if !c.Monochrome {
		g.ChromaScalingFromLuma = r.flag()
	}
	if !(c.Monochrome || g.ChromaScalingFromLuma || (c.SubsamplingX == 1 && c.SubsamplingY == 1 && g.NumYPoints == 0)) {
		if g.NumCbPoints, err = points(r, g.PointCbValue[:], g.PointCbScaling[:]); err != nil {
			return err
		}
		if g.NumCrPoints, err = points(r, g.PointCrValue[:], g.PointCrScaling[:]); err != nil {
			return err
		}
	}
	g.GrainScalingMinus8 = r.u8(2)
	g.ArCoeffLag = r.u8(2)
	luma := 2 * int(g.ArCoeffLag) * (int(g.ArCoeffLag) + 1)
	chroma := luma
	if g.NumYPoints != 0 {
		chroma++
		for i := range luma {
			g.ArCoeffsYPlus128[i] = r.u8(8)
		}
	}
	if g.ChromaScalingFromLuma || g.NumCbPoints != 0 {
		for i := range chroma {
			g.ArCoeffsCbPlus128[i] = r.u8(8)
		}
	}
	if g.ChromaScalingFromLuma || g.NumCrPoints != 0 {
		for i := range chroma {
			g.ArCoeffsCrPlus128[i] = r.u8(8)
		}
	}
	g.ArCoeffShiftMinus6 = r.u8(2)
	g.GrainScaleShift = r.u8(2)
	if g.NumCbPoints != 0 {
		g.CbMult, g.CbLumaMult = r.u8(8), r.u8(8)
		g.CbOffset = uint16(r.f(9))
	}
	if g.NumCrPoints != 0 {
		g.CrMult, g.CrLumaMult = r.u8(8), r.u8(8)
		g.CrOffset = uint16(r.f(9))
	}
	g.OverlapFlag = r.flag()
	g.ClipToRestrictedRange = r.flag()
	return nil
}
