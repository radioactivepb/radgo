//go:build av1wip

package av1

// Film grain synthesis process (spec 7.18.3), applied to an output frame.

type grainState struct {
	g                  *filmGrainParams
	bitDepth           int
	subX, subY         int
	mono               bool
	random             int
	grainMin, grainMax int
	luma               [73][82]int
	cb, cr             [73][82]int
	scalingLut         [3][256]int
}

func (s *grainState) rand(bits int) int {
	r := s.random
	bit := (r ^ r>>1 ^ r>>3 ^ r>>12) & 1
	r = r>>1 | bit<<15
	s.random = r
	return (r >> (16 - bits)) & (1<<bits - 1)
}

func filmGrain(f *Frame, g *filmGrainParams, seq *SequenceHeader) {
	s := &grainState{g: g, bitDepth: f.BitDepth, subX: f.SubsamplingX, subY: f.SubsamplingY, mono: f.Monochrome}
	s.random = g.grainSeed
	center := 128 << (s.bitDepth - 8)
	s.grainMin = -center
	s.grainMax = (256 << (s.bitDepth - 8)) - 1 - center
	s.generateGrain()
	s.scalingLookupInit()
	s.addNoise(f, seq)
}

// generateGrain is the generate grain process (7.18.3.3).
func (s *grainState) generateGrain() {
	g := s.g
	shift := uint(12 - s.bitDepth + g.grainScaleShift)
	for y := 0; y < 73; y++ {
		for x := 0; x < 82; x++ {
			v := 0
			if g.numYPoints > 0 {
				v = int(gaussianSequence[s.rand(11)])
			}
			s.luma[y][x] = round2(v, shift)
		}
	}
	arShift := uint(g.arCoeffShiftMinus6 + 6)
	lag := g.arCoeffLag
	for y := 3; y < 73; y++ {
		for x := 3; x < 82-3; x++ {
			sum, pos := 0, 0
		rows:
			for dr := -lag; dr <= 0; dr++ {
				for dc := -lag; dc <= lag; dc++ {
					if dr == 0 && dc == 0 {
						break rows
					}
					sum += s.luma[y+dr][x+dc] * g.arCoeffsY[pos]
					pos++
				}
			}
			s.luma[y][x] = clip3(s.grainMin, s.grainMax, s.luma[y][x]+round2(sum, arShift))
		}
	}
	if s.mono {
		return
	}
	chromaW, chromaH := 82, 73
	if s.subX != 0 {
		chromaW = 44
	}
	if s.subY != 0 {
		chromaH = 38
	}
	fill := func(dst *[73][82]int, seed int, on bool) {
		s.random = seed
		for y := 0; y < chromaH; y++ {
			for x := 0; x < chromaW; x++ {
				v := 0
				if on {
					v = int(gaussianSequence[s.rand(11)])
				}
				dst[y][x] = round2(v, shift)
			}
		}
	}
	fill(&s.cb, g.grainSeed^0xb524, g.numCbPoints > 0 || g.chromaScalingFromLuma)
	fill(&s.cr, g.grainSeed^0x49d8, g.numCrPoints > 0 || g.chromaScalingFromLuma)
	for y := 3; y < chromaH; y++ {
		for x := 3; x < chromaW-3; x++ {
			s0, s1, pos := 0, 0, 0
		crows:
			for dr := -lag; dr <= 0; dr++ {
				for dc := -lag; dc <= lag; dc++ {
					c0 := g.arCoeffsCb[pos]
					c1 := g.arCoeffsCr[pos]
					if dr == 0 && dc == 0 {
						if g.numYPoints > 0 {
							luma := 0
							lumaX := ((x - 3) << s.subX) + 3
							lumaY := ((y - 3) << s.subY) + 3
							for i := 0; i <= s.subY; i++ {
								for j := 0; j <= s.subX; j++ {
									luma += s.luma[lumaY+i][lumaX+j]
								}
							}
							luma = round2(luma, uint(s.subX+s.subY))
							s0 += luma * c0
							s1 += luma * c1
						}
						break crows
					}
					s0 += s.cb[y+dr][x+dc] * c0
					s1 += s.cr[y+dr][x+dc] * c1
					pos++
				}
			}
			s.cb[y][x] = clip3(s.grainMin, s.grainMax, s.cb[y][x]+round2(s0, arShift))
			s.cr[y][x] = clip3(s.grainMin, s.grainMax, s.cr[y][x]+round2(s1, arShift))
		}
	}
}

// scalingLookupInit is the scaling lookup initialization process (7.18.3.4).
func (s *grainState) scalingLookupInit() {
	g := s.g
	numPlanes := 3
	if s.mono {
		numPlanes = 1
	}
	for plane := 0; plane < numPlanes; plane++ {
		var n int
		var xs, ys *[16]int
		switch {
		case plane == 0 || g.chromaScalingFromLuma:
			n, xs, ys = g.numYPoints, &g.pointYValue, &g.pointYScaling
		case plane == 1:
			n, xs, ys = g.numCbPoints, &g.pointCbValue, &g.pointCbScaling
		default:
			n, xs, ys = g.numCrPoints, &g.pointCrValue, &g.pointCrScaling
		}
		lut := &s.scalingLut[plane]
		if n == 0 {
			*lut = [256]int{}
			continue
		}
		for x := 0; x < xs[0]; x++ {
			lut[x] = ys[0]
		}
		for i := 0; i < n-1; i++ {
			dy := ys[i+1] - ys[i]
			dx := xs[i+1] - xs[i]
			if dx <= 0 {
				continue // point values must increase; header parsing enforces it
			}
			delta := dy * ((65536 + dx>>1) / dx)
			for x := 0; x < dx; x++ {
				lut[xs[i]+x] = ys[i] + ((x*delta + 32768) >> 16)
			}
		}
		for x := xs[n-1]; x < 256; x++ {
			lut[x] = ys[n-1]
		}
	}
}

func (s *grainState) scaleLut(plane, index int) int {
	shift := uint(s.bitDepth - 8)
	x := index >> shift
	rem := index - x<<shift
	if s.bitDepth == 8 || x == 255 {
		return s.scalingLut[plane][x]
	}
	start := s.scalingLut[plane][x]
	end := s.scalingLut[plane][x+1]
	return start + round2((end-start)*rem, shift)
}

// addNoise is the add noise synthesis process (7.18.3.5).
func (s *grainState) addNoise(f *Frame, seq *SequenceHeader) {
	g := s.g
	w, h := f.Width, f.Height
	subX, subY := s.subX, s.subY
	numPlanes := 3
	if s.mono {
		numPlanes = 1
	}
	nStripes := ((h+1)/2 + 15) / 16
	sw := ((w+1)/2+15)/16*32 + 34
	var stripes [3][]int32 // [plane][stripe*34*sw + i*sw + x]
	for p := 0; p < numPlanes; p++ {
		stripes[p] = make([]int32, nStripes*34*sw)
	}
	at := func(p, n, i, x int) *int32 { return &stripes[p][(n*34+i)*sw+x] }
	lumaNum := 0
	for y := 0; y < (h+1)/2; y += 16 {
		s.random = g.grainSeed
		s.random ^= ((lumaNum*37 + 178) & 255) << 8
		s.random ^= (lumaNum*173 + 105) & 255
		for x := 0; x < (w+1)/2; x += 16 {
			r := s.rand(8)
			offsetX := r >> 4
			offsetY := r & 15
			for plane := 0; plane < numPlanes; plane++ {
				psx, psy := 0, 0
				if plane > 0 {
					psx, psy = subX, subY
				}
				pox := 9 + offsetX*2
				if psx != 0 {
					pox = 6 + offsetX
				}
				poy := 9 + offsetY*2
				if psy != 0 {
					poy = 6 + offsetY
				}
				src := &s.luma
				if plane == 1 {
					src = &s.cb
				} else if plane == 2 {
					src = &s.cr
				}
				for i := 0; i < 34>>psy; i++ {
					for j := 0; j < 34>>psx; j++ {
						v := src[poy+i][pox+j]
						if psx == 0 {
							dst := at(plane, lumaNum, i, x*2+j)
							if j < 2 && g.overlapFlag && x > 0 {
								old := int(*dst)
								if j == 0 {
									v = old*27 + v*17
								} else {
									v = old*17 + v*27
								}
								v = clip3(s.grainMin, s.grainMax, round2(v, 5))
							}
							*dst = int32(v)
						} else {
							dst := at(plane, lumaNum, i, x+j)
							if j == 0 && g.overlapFlag && x > 0 {
								old := int(*dst)
								v = old*23 + v*22
								v = clip3(s.grainMin, s.grainMax, round2(v, 5))
							}
							*dst = int32(v)
						}
					}
				}
			}
		}
		lumaNum++
	}
	noise := func(plane, y, x int) int {
		psy := 0
		if plane > 0 {
			psy = subY
		}
		n := y >> (5 - psy)
		i := y - n<<(5-psy)
		v := int(*at(plane, n, i, x))
		if psy == 0 {
			if i < 2 && n > 0 && g.overlapFlag {
				old := int(*at(plane, n-1, i+32, x))
				if i == 0 {
					v = old*27 + v*17
				} else {
					v = old*17 + v*27
				}
				v = clip3(s.grainMin, s.grainMax, round2(v, 5))
			}
		} else if i < 1 && n > 0 && g.overlapFlag {
			old := int(*at(plane, n-1, i+16, x))
			v = old*23 + v*22
			v = clip3(s.grainMin, s.grainMax, round2(v, 5))
		}
		return v
	}
	bd := uint(s.bitDepth - 8)
	var minValue, maxLuma, maxChroma int
	if g.clipToRestricted {
		minValue = 16 << bd
		maxLuma = 235 << bd
		maxChroma = 240 << bd
		if seq.MatrixCoefficients == mcIdentity {
			maxChroma = maxLuma
		}
	} else {
		minValue = 0
		maxLuma = (256 << bd) - 1
		maxChroma = maxLuma
	}
	pixMax := 1<<s.bitDepth - 1
	scalingShift := uint(g.grainScalingMinus8 + 8)
	if !s.mono {
		cw := (w + subX) >> subX
		ch := (h + subY) >> subY
		for y := 0; y < ch; y++ {
			for x := 0; x < cw; x++ {
				lumaX := x << subX
				lumaY := y << subY
				lumaNextX := min(lumaX+1, w-1)
				var avg int
				if subX != 0 {
					avg = round2(int(f.Y[lumaY*f.YStride+lumaX])+int(f.Y[lumaY*f.YStride+lumaNextX]), 1)
				} else {
					avg = int(f.Y[lumaY*f.YStride+lumaX])
				}
				ci := y*f.CStride + x
				if g.numCbPoints > 0 || g.chromaScalingFromLuma {
					orig := int(f.U[ci])
					merged := avg
					if !g.chromaScalingFromLuma {
						combined := avg*(g.cbLumaMult-128) + orig*(g.cbMult-128)
						merged = clip3(0, pixMax, (combined>>6)+((g.cbOffset-256)<<bd))
					}
					n := round2(s.scaleLut(1, merged)*noise(1, y, x), scalingShift)
					f.U[ci] = uint16(clip3(minValue, maxChroma, orig+n))
				}
				if g.numCrPoints > 0 || g.chromaScalingFromLuma {
					orig := int(f.V[ci])
					merged := avg
					if !g.chromaScalingFromLuma {
						combined := avg*(g.crLumaMult-128) + orig*(g.crMult-128)
						merged = clip3(0, pixMax, (combined>>6)+((g.crOffset-256)<<bd))
					}
					n := round2(s.scaleLut(2, merged)*noise(2, y, x), scalingShift)
					f.V[ci] = uint16(clip3(minValue, maxChroma, orig+n))
				}
			}
		}
	}
	if g.numYPoints > 0 {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				i := y*f.YStride + x
				orig := int(f.Y[i])
				n := round2(s.scaleLut(0, orig)*noise(0, y, x), scalingShift)
				f.Y[i] = uint16(clip3(minValue, maxLuma, orig+n))
			}
		}
	}
}
