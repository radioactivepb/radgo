package av1

// upscaler is the upscaling process (7.16) for rows of a plane.
type upscaler struct {
	out         int // the width of a row
	first, step int // the position of the first sample, and from each to the next
	lastX, hi   int
}

func (t *frameState) newUpscaler(plane int) *upscaler {
	h := t.fh
	subX, _ := t.planeSub(plane)
	downW := round2(h.frameWidth, uint(subX))
	upW := round2(h.upscaledWidth, uint(subX))
	step := ((downW << superresScaleBits) + upW/2) / upW
	err := upW*step - downW<<superresScaleBits
	subpel := (-((upW-downW)<<(superresScaleBits-1))+upW/2)/upW + 1<<(superresExtraBits-1) - err/2
	return &upscaler{
		out: upW, first: subpel&superresScaleMask - 1<<superresScaleBits, step: step,
		lastX: t.miCols>>subX*miSize - 1, hi: 1<<t.bitDepth - 1,
	}
}

func (u *upscaler) row(dst, src []uint16) {
	at := u.first
	for x := range dst[:u.out] {
		px := at >> superresScaleBits
		f := &upscaleFilter[(at&superresScaleMask)>>superresExtraBits]
		sum := 0
		for k := range superresFilterTaps {
			sum += int(src[clip3(0, u.lastX, px+k-superresFilterOffset)]) * int(f[k])
		}
		dst[x] = uint16(clip3(0, u.hi, round2(sum, filterBits)))
		at += u.step
	}
}

func wienerCoeff(coeff [3]int8, f *[8]int16) {
	f[3] = 128
	for i := 0; i < 3; i++ {
		c := int16(coeff[i])
		f[i] = c
		f[6-i] = c
		f[3] -= 2 * c
	}
}
