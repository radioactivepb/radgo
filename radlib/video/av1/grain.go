package av1

// Film grain synthesis process (spec 7.18.3), applied to an output frame.

type grainState struct {
	g                  *filmGrainParams
	bitDepth           int
	subX, subY         int
	mono               bool
	random             grainRandom
	grainMin, grainMax int
	luma               [73][82]int
	cb, cr             [73][82]int
	scalingLut         [3][256]int
	scale              [3][]uint8 // scale_lut by sample value

	// noise is the noise of the planes, in stripes of 32 luma rows. Each
	// has the first two rows of the next as well.
	noise                        [3][]int16
	stride                       int
	minValue, maxLuma, maxChroma int32
}

// grainRandom is RandomRegister.
type grainRandom int

// next is get_random_number.
func (s *grainRandom) next(bits int) int {
	r := int(*s)
	bit := (r ^ r>>1 ^ r>>3 ^ r>>12) & 1
	r = r>>1 | bit<<15
	*s = grainRandom(r)
	return (r >> (16 - bits)) & (1<<bits - 1)
}

// newGrain prepares the grain of a frame of w x h.
func newGrain(d *Decoder, threads, w, h int, pic *picture, g *filmGrainParams, seq *SequenceHeader) *grainState {
	s := &grainState{g: g, bitDepth: pic.bitDepth, subX: pic.subX, subY: pic.subY, mono: pic.nplanes == 1}
	s.random = grainRandom(g.grainSeed)
	center := 128 << (s.bitDepth - 8)
	s.grainMin = -center
	s.grainMax = (256 << (s.bitDepth - 8)) - 1 - center
	s.generateGrain()
	s.scalingLookupInit()
	stripes := (h + 31) / 32
	s.stride = (w+31)/32*32 + 34
	for p := 0; p < pic.nplanes; p++ {
		s.scale[p] = make([]uint8, 1<<s.bitDepth)
		for i := range s.scale[p] {
			s.scale[p][i] = uint8(s.scaleLut(p, i))
		}
		s.noise[p] = make([]int16, stripes*34*s.stride)
	}
	bd := uint(s.bitDepth - 8)
	s.maxLuma = 256<<bd - 1
	s.maxChroma = s.maxLuma
	if g.clipToRestricted {
		s.minValue = 16 << bd
		s.maxLuma = 235 << bd
		s.maxChroma = 240 << bd
		if seq.MatrixCoefficients == mcIdentity {
			s.maxChroma = s.maxLuma
		}
	}
	d.parallel(threads, stripes, func(i int, _ *filterScratch) { s.makeNoise(i, w) })
	return s
}

// generateGrain is the generate grain process (7.18.3.3).
func (s *grainState) generateGrain() {
	g := s.g
	shift := uint(12 - s.bitDepth + g.grainScaleShift)
	for y := 0; y < 73; y++ {
		for x := 0; x < 82; x++ {
			v := 0
			if g.numYPoints > 0 {
				v = int(gaussianSequence[s.random.next(11)])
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
		s.random = grainRandom(seed)
		for y := 0; y < chromaH; y++ {
			for x := 0; x < chromaW; x++ {
				v := 0
				if on {
					v = int(gaussianSequence[s.random.next(11)])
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

// The first part of the add noise synthesis process (7.18.3.5) is
// makeNoise, the noise of a stripe, whose blocks of 32x32 luma samples
// overlap by two samples; the last is addNoise.

// mix mixes the noise of two blocks or stripes where they overlap.
func (s *grainState) mix(old, v int16, w0, w1 int) int16 {
	return int16(clip3(s.grainMin, s.grainMax, round2(int(old)*w0+int(v)*w1, 5)))
}

// overlaps has the weights of the samples in which blocks overlap, by
// subsampling.
var overlaps = [2][][2]int{{{27, 17}, {17, 27}}, {{23, 22}}}

func (s *grainState) makeNoise(n, w int) {
	g := s.g
	random := grainRandom(g.grainSeed ^ ((n*37+178)&255)<<8 ^ (n*173+105)&255)
	for x := 0; x < (w+1)/2; x += 16 {
		r := random.next(8)
		offsetX := r >> 4
		offsetY := r & 15
		for plane := 0; plane < 3 && s.noise[plane] != nil; plane++ {
			sx, sy := 0, 0
			if plane > 0 {
				sx, sy = s.subX, s.subY
			}
			px, py := 9+offsetX*2, 9+offsetY*2
			if sx != 0 {
				px = 6 + offsetX
			}
			if sy != 0 {
				py = 6 + offsetY
			}
			src := [3]*[73][82]int{&s.luma, &s.cb, &s.cr}[plane]
			for i := 0; i < 34>>sy; i++ {
				from := src[py+i][px:][:34>>sx]
				to := s.noise[plane][(n*34+i)*s.stride+2*x>>sx:][:len(from)]
				j := 0
				if g.overlapFlag && x > 0 {
					for ; j < len(overlaps[sx]); j++ {
						to[j] = s.mix(to[j], int16(from[j]), overlaps[sx][j][0], overlaps[sx][j][1])
					}
				}
				for ; j < len(from); j++ {
					to[j] = int16(from[j])
				}
			}
		}
	}
}

// addNoise adds the noise to stripe n of a frame whose planes have the
// widths w. rows are its samples, with the given strides, h the rows of each
// plane.
func (s *grainState) addNoise(n int, rows [3][]uint16, strides, w, h [3]int) {
	g := s.g
	for plane := 2; plane >= 0; plane-- { // luma last, as chroma depends on it
		if s.noise[plane] == nil {
			continue
		}
		points := [3]int{g.numYPoints, g.numCbPoints, g.numCrPoints}[plane]
		if points == 0 && (plane == 0 || !g.chromaScalingFromLuma) {
			continue
		}
		sx, sy := 0, 0
		if plane > 0 {
			sx, sy = s.subX, s.subY
		}
		for y := 0; y < h[plane]; y++ {
			noise := s.noise[plane][(n*34+y)*s.stride:][:w[plane]]
			if g.overlapFlag && n > 0 && y < len(overlaps[sy]) {
				last := s.noise[plane][((n-1)*34+32>>sy+y)*s.stride:][:len(noise)]
				for x := range noise {
					noise[x] = s.mix(last[x], noise[x], overlaps[sy][y][0], overlaps[sy][y][1])
				}
			}
			row := rows[plane][y*strides[plane]:][:len(noise)]
			if plane == 0 {
				s.addLuma(row, noise)
			} else {
				s.addChroma(plane, row, noise, rows[0][y<<sy*strides[0]:][:w[0]], sx)
			}
		}
	}
}

func (s *grainState) addLuma(row []uint16, noise []int16) {
	shift := uint(s.g.grainScalingMinus8+8) & 31
	rnd := int32(1) << shift >> 1
	lo, hi := s.minValue, s.maxLuma
	scale := s.scale[0]
	noise = noise[:len(row)]
	for x, v := range row {
		n := (int32(scale[v])*int32(noise[x]) + rnd) >> shift
		row[x] = uint16(max(lo, min(hi, int32(v)+n)))
	}
}

func (s *grainState) addChroma(plane int, row []uint16, noise []int16, luma []uint16, sx int) {
	g := s.g
	shift := uint(g.grainScalingMinus8+8) & 31
	rnd := int32(1) << shift >> 1
	lo, hi := s.minValue, s.maxChroma
	scale := s.scale[plane]
	lumaMult, mult, offset := int32(g.cbLumaMult-128), int32(g.cbMult-128), int32(g.cbOffset-256)
	if plane == 2 {
		lumaMult, mult, offset = int32(g.crLumaMult-128), int32(g.crMult-128), int32(g.crOffset-256)
	}
	offset <<= uint(s.bitDepth - 8)
	if g.chromaScalingFromLuma {
		lumaMult, mult, offset = 64, 0, 0
	}
	top := int32(len(scale) - 1)
	noise = noise[:len(row)]
	for x, v := range row {
		l := int32(luma[x<<(sx&1)])
		if sx != 0 {
			l = (l + int32(luma[min(2*x+1, len(luma)-1)]) + 1) >> 1
		}
		i := max(0, min(top, (l*lumaMult+int32(v)*mult)>>6+offset))
		n := (int32(scale[i])*int32(noise[x]) + rnd) >> shift
		row[x] = uint16(max(lo, min(hi, int32(v)+n)))
	}
}
