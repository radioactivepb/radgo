package av1

// upscale is the upscaling process (7.16).
func (t *frameState) upscale(in *picture) *picture {
	h := t.fh
	padW := (h.upscaledWidth + 127) &^ 127
	padH := (t.miRows*4 + 127) &^ 127
	out := t.d.newPicture(t.seq, h.upscaledWidth, h.frameHeight, padW, padH)
	mxv := 1<<t.bitDepth - 1
	for plane := 0; plane < t.numPlanes; plane++ {
		subX, subY := t.planeSub(plane)
		downW := round2(h.frameWidth, uint(subX))
		upW := round2(h.upscaledWidth, uint(subX))
		planeH := round2(h.frameHeight, uint(subY))
		stepX := ((downW << superresScaleBits) + upW/2) / upW
		err := upW*stepX - downW<<superresScaleBits
		initialSubpelX := (-((upW-downW)<<(superresScaleBits-1))+upW/2)/upW + 1<<(superresExtraBits-1) - err/2
		initialSubpelX &= superresScaleMask
		miW := t.miCols >> subX
		maxX := miW*miSize - 1
		src := &in.planes[plane]
		dst := &out.planes[plane]
		for y := 0; y < planeH; y++ {
			srow := src.pix[y*src.stride:]
			drow := dst.pix[y*dst.stride:]
			for x := 0; x < upW; x++ {
				srcX := -(1 << superresScaleBits) + initialSubpelX + x*stepX
				srcXPx := srcX >> superresScaleBits
				srcXSubpel := (srcX & superresScaleMask) >> superresExtraBits
				sum := 0
				f := &upscaleFilter[srcXSubpel]
				for k := 0; k < superresFilterTaps; k++ {
					sx := clip3(0, maxX, srcXPx+k-superresFilterOffset)
					sum += int(srow[sx]) * int(f[k])
				}
				drow[x] = uint16(clip3(0, mxv, round2(sum, filterBits)))
			}
		}
	}
	return out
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
