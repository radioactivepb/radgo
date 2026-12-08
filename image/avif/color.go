package avif

import (
	"image"
	"math"
)

// This file converts decoded YUV planes to RGBA the way libavif does when
// it is built without libyuv (src/reformat.c and src/alpha.c): float32
// arithmetic through lookup tables, bilinear chroma upsampling with
// 9/16, 3/16, 3/16, 1/16 weights, and rounding by truncating 0.5 + v*max.
// Every float32 product is converted explicitly so that no platform fuses
// it into a multiply-add, which would change results.

// planes is a decoded image (one AV1 frame, or a grid of them) with an
// optional alpha plane of the same size and depth.
type planes struct {
	w, h       int
	depth      int
	subX, subY int
	mono       bool
	y, u, v    []uint16
	ys, cs     int // strides
	a          []uint16
	as         int

	fullRange     bool
	cp, mc        int
	premultiplied bool
}

// Matrix coefficients (ITU-T H.273).
const (
	mcIdentity       = 0
	mcBT709          = 1
	mcFCC            = 4
	mcBT470BG        = 5
	mcBT601          = 6
	mcSMPTE240       = 7
	mcYCgCo          = 8
	mcBT2020NCL      = 9
	mcBT2020CL       = 10
	mcSMPTE2085      = 11
	mcChromaNCL      = 12
	mcChromaCL       = 13
	mcICtCp          = 14
	mcYCgCoRe        = 16
	mcYCgCoRo        = 17
	mcLast           = 18
	modeCoeffs       = 0
	modeIdentity     = 1
	modeYCgCo        = 2
	colorPrimDefault = 1
)

// primaries holds rX, rY, gX, gY, bX, bY, wX, wY per colour primaries code.
var primaries = map[int][8]float32{
	1:  {0.64, 0.33, 0.3, 0.6, 0.15, 0.06, 0.3127, 0.329},
	4:  {0.67, 0.33, 0.21, 0.71, 0.14, 0.08, 0.310, 0.316},
	5:  {0.64, 0.33, 0.29, 0.60, 0.15, 0.06, 0.3127, 0.3290},
	6:  {0.630, 0.340, 0.310, 0.595, 0.155, 0.070, 0.3127, 0.3290},
	7:  {0.630, 0.340, 0.310, 0.595, 0.155, 0.070, 0.3127, 0.3290},
	8:  {0.681, 0.319, 0.243, 0.692, 0.145, 0.049, 0.310, 0.316},
	9:  {0.708, 0.292, 0.170, 0.797, 0.131, 0.046, 0.3127, 0.3290},
	10: {1.0, 0.0, 0.0, 1.0, 0.0, 0.0, 0.3333, 0.3333},
	11: {0.680, 0.320, 0.265, 0.690, 0.150, 0.060, 0.314, 0.351},
	12: {0.680, 0.320, 0.265, 0.690, 0.150, 0.060, 0.3127, 0.3290},
	22: {0.630, 0.340, 0.295, 0.605, 0.155, 0.077, 0.3127, 0.3290},
}

func mul(a, b float32) float32 { return float32(a * b) }

// yCoeffs is avifColorPrimariesComputeYCoeffs.
func yCoeffs(cp int) (kr, kb float32) {
	p, ok := primaries[cp]
	if !ok {
		p = primaries[colorPrimDefault]
	}
	rX, rY, gX, gY, bX, bY, wX, wY := p[0], p[1], p[2], p[3], p[4], p[5], p[6], p[7]
	rZ := 1 - (rX + rY)
	gZ := 1 - (gX + gY)
	bZ := 1 - (bX + bY)
	wZ := 1 - (wX + wY)
	den := mul(wY, mul(rX, mul(gY, bZ)-mul(bY, gZ))+mul(gX, mul(bY, rZ)-mul(rY, bZ))+mul(bX, mul(rY, gZ)-mul(gY, rZ)))
	kr = mul(rY, mul(wX, mul(gY, bZ)-mul(bY, gZ))+mul(wY, mul(bX, gZ)-mul(gX, bZ))+mul(wZ, mul(gX, bY)-mul(bX, gY))) / den
	kb = mul(bY, mul(wX, mul(rY, gZ)-mul(gY, rZ))+mul(wY, mul(gX, rZ)-mul(rX, gZ))+mul(wZ, mul(rX, gY)-mul(gX, rY))) / den
	return
}

// coefficients is avifCalcYUVCoefficients.
func coefficients(cp, mc int) (kr, kg, kb float32) {
	kr, kb = 0.299, 0.114
	switch mc {
	case mcBT709:
		kr, kb = 0.2126, 0.0722
	case mcFCC:
		kr, kb = 0.30, 0.11
	case mcBT470BG, mcBT601:
		kr, kb = 0.299, 0.114
	case mcSMPTE240:
		kr, kb = 0.212, 0.087
	case mcBT2020NCL:
		kr, kb = 0.2627, 0.0593
	case mcChromaNCL:
		kr, kb = yCoeffs(cp)
	}
	return kr, 1 - kr - kb, kb
}

// conversionMode reports how libavif converts p, or an error for the
// matrices it cannot convert (avifGetYUVColorSpaceInfo).
func (p *planes) conversionMode() (int, error) {
	mc := p.mc
	switch {
	case mc == 3, mc == mcBT2020CL, mc == mcSMPTE2085, mc == mcChromaCL, mc == mcICtCp, mc >= mcLast,
		(mc == mcYCgCo || mc == mcYCgCoRe || mc == mcYCgCoRo) && !p.fullRange:
		return 0, errUnsupported("matrix coefficients")
	case mc == mcYCgCoRe, mc == mcYCgCoRo:
		// These need an RGB depth tied to the YUV depth; not supported.
		return 0, errUnsupported("YCgCo-R matrix coefficients")
	case mc == mcIdentity && !p.mono && (p.subX != 0 || p.subY != 0):
		return 0, errUnsupported("identity matrix with subsampled chroma")
	case mc == mcIdentity:
		return modeIdentity, nil
	case mc == mcYCgCo:
		return modeYCgCo, nil
	}
	return modeCoeffs, nil
}

// toRGBA converts p to an *image.NRGBA (outDepth 8) or *image.NRGBA64
// (outDepth 16), unpremultiplying alpha when it is stored premultiplied.
func (p *planes) toRGBA(outDepth int) (image.Image, error) {
	mode, err := p.conversionMode()
	if err != nil {
		return nil, err
	}
	w, h := p.w, p.h
	maxCh := 1<<p.depth - 1
	maxF := float32(maxCh)
	var biasY, rangeY, rangeUV float32
	biasUV := float32(int(1) << (p.depth - 1))
	if p.fullRange {
		rangeY, rangeUV = maxF, maxF
	} else {
		biasY = float32(int(16) << (p.depth - 8))
		rangeY = float32(int(219) << (p.depth - 8))
		rangeUV = float32(int(224) << (p.depth - 8))
	}
	tY := make([]float32, maxCh+1)
	tUV := tY
	for cp := range tY {
		tY[cp] = (float32(cp) - biasY) / rangeY
	}
	if mode != modeIdentity {
		tUV = make([]float32, maxCh+1)
		for cp := range tUV {
			tUV[cp] = (float32(cp) - biasUV) / rangeUV
		}
	}
	var kr, kg, kb float32
	if mode == modeCoeffs {
		kr, kg, kb = coefficients(p.cp, p.mc)
	}
	crR := 2 * (1 - kr)
	cbB := 2 * (1 - kb)
	gR := kr * (1 - kr)
	gB := kb * (1 - kb)

	hasColor := !p.mono
	sub := hasColor && (p.subX != 0 || p.subY != 0)
	// libavif's built-in fast paths cover unsubsampled or monochrome input
	// in coefficient mode (and 8-bit full-range identity); everything else
	// goes through the slow path, which also unpremultiplies in float.
	slow := sub || mode == modeYCgCo || (mode == modeIdentity && !(p.depth == 8 && outDepth == 8 && !p.mono && p.fullRange))
	unpremul := p.a != nil && p.premultiplied

	outMax := 1<<outDepth - 1
	outMaxF := float32(outMax)
	var pix8 []uint8
	var pix16 []uint8
	var img image.Image
	if outDepth == 8 {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		pix8, img = m.Pix, m
	} else {
		m := image.NewNRGBA64(image.Rect(0, 0, w, h))
		pix16, img = m.Pix, m
	}
	store := func(i int, v float32) {
		if pix8 != nil {
			pix8[i] = uint8(int32(0.5 + mul(v, outMaxF)))
		} else {
			x := uint16(int32(0.5 + mul(v, outMaxF)))
			pix16[2*i], pix16[2*i+1] = uint8(x>>8), uint8(x)
		}
	}
	storeInt := func(i int, x int) {
		if pix8 != nil {
			pix8[i] = uint8(x)
		} else {
			pix16[2*i], pix16[2*i+1] = uint8(x>>8), uint8(x)
		}
	}
	clampY := func(v uint16) uint16 {
		if int(v) > maxCh {
			return uint16(maxCh)
		}
		return v
	}
	cw := (w + p.subX) >> p.subX
	_ = cw
	for j := 0; j < h; j++ {
		uvJ := j >> p.subY
		yRow := p.y[j*p.ys:]
		var uRow, vRow []uint16
		if hasColor {
			uRow, vRow = p.u[uvJ*p.cs:], p.v[uvJ*p.cs:]
		}
		// Row offsets for the bilinear neighbour (in samples).
		adjRow := 0
		if sub && !(j == 0 || (j == h-1 && j%2 != 0) || p.subY == 0) {
			if j%2 != 0 {
				adjRow = p.cs
			} else {
				adjRow = -p.cs
			}
		}
		for i := 0; i < w; i++ {
			unormY := clampY(yRow[i])
			Y := tY[unormY]
			Cb, Cr := float32(0.5), float32(0.5)
			if hasColor {
				uvI := i >> p.subX
				if !sub {
					Cb = tUV[clampY(uRow[uvI])]
					Cr = tUV[clampY(vRow[uvI])]
				} else {
					adjCol := 0
					if !(i == 0 || (i == w-1 && i%2 != 0)) {
						if i%2 != 0 {
							adjCol = 1
						} else {
							adjCol = -1
						}
					}
					base := uvJ*p.cs + uvI
					u00, v00 := clampY(p.u[base]), clampY(p.v[base])
					u10, v10 := clampY(p.u[base+adjCol]), clampY(p.v[base+adjCol])
					u01, v01 := clampY(p.u[base+adjRow]), clampY(p.v[base+adjRow])
					u11, v11 := clampY(p.u[base+adjCol+adjRow]), clampY(p.v[base+adjCol+adjRow])
					Cb = mul(tUV[u00], 9.0/16) + mul(tUV[u10], 3.0/16) + mul(tUV[u01], 3.0/16) + mul(tUV[u11], 1.0/16)
					Cr = mul(tUV[v00], 9.0/16) + mul(tUV[v10], 3.0/16) + mul(tUV[v01], 3.0/16) + mul(tUV[v11], 1.0/16)
				}
			}
			var R, G, B float32
			switch {
			case !hasColor:
				R, G, B = Y, Y, Y
			case mode == modeIdentity:
				G, B, R = Y, Cb, Cr
			case mode == modeYCgCo:
				t := Y - Cb
				G = Y + Cb
				B = t - Cr
				R = t + Cr
			default:
				R = Y + mul(crR, Cr)
				B = Y + mul(cbB, Cb)
				G = Y - mul(2, mul(gR, Cr)+mul(gB, Cb))/kg
			}
			R, G, B = clamp01(R), clamp01(G), clamp01(B)
			o := (j*w + i) * 4
			if p.a != nil && unpremul && slow {
				A := float32(clampY(p.a[j*p.as+i])) / maxF
				A = clamp01(A)
				if A == 0 {
					R, G, B = 0, 0, 0
				} else if A < 1 {
					R, G, B = min(R/A, 1), min(G/A, 1), min(B/A, 1)
				}
			}
			store(o, R)
			store(o+1, G)
			store(o+2, B)
			// Alpha: copied when depths match, else rescaled.
			if p.a == nil {
				storeInt(o+3, outMax)
			} else {
				a := int(p.a[j*p.as+i])
				if p.depth != outDepth {
					a = int(int32(0.5 + mul(float32(a)/maxF, outMaxF)))
					a = max(0, min(a, outMax))
				}
				storeInt(o+3, a)
			}
		}
	}
	if unpremul && !slow {
		unpremultiply(pix8, pix16, outMax)
	}
	return img, nil
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// unpremultiply is avifRGBImageUnpremultiplyAlpha on RGBA output.
func unpremultiply(pix8, pix16 []uint8, outMax int) {
	maxF := float32(outMax)
	f := func(c, a int) int {
		v := float32(math.Round(float64(mul(float32(c), maxF) / float32(a))))
		return int(min(v, maxF))
	}
	if pix8 != nil {
		for i := 0; i < len(pix8); i += 4 {
			a := int(pix8[i+3])
			switch {
			case a >= outMax:
			case a == 0:
				pix8[i], pix8[i+1], pix8[i+2] = 0, 0, 0
			default:
				for k := 0; k < 3; k++ {
					pix8[i+k] = uint8(f(int(pix8[i+k]), a))
				}
			}
		}
		return
	}
	get := func(i int) int { return int(pix16[i])<<8 | int(pix16[i+1]) }
	for i := 0; i < len(pix16); i += 8 {
		a := get(i + 6)
		switch {
		case a >= outMax:
		case a == 0:
			for k := 0; k < 6; k++ {
				pix16[i+k] = 0
			}
		default:
			for k := 0; k < 6; k += 2 {
				v := f(get(i+k), a)
				pix16[i+k], pix16[i+k+1] = uint8(v>>8), uint8(v)
			}
		}
	}
}
