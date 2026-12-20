package webp

// YUV 4:2:0 to RGB with libwebp's "fancy" upsampler and fixed-point
// conversion, so lossy output matches libwebp exactly.

func multHi(v, coeff int) int { return (v * coeff) >> 8 }

func clipYUV(v int) uint8 {
	const mask = (256 << 6) - 1
	if v&^mask == 0 {
		return uint8(v >> 6)
	}
	if v < 0 {
		return 0
	}
	return 255
}

// upsamplePair converts one or two output rows. topU/topV are the chroma
// row nearer the top row, curU/curV the one nearer the bottom row.
func upsamplePair(topY, botY, topU, topV, curU, curV []uint8, topDst, botDst []uint8, n int) {
	last := (n - 1) >> 1
	tlu, tlv := int(topU[0]), int(topV[0])
	lu, lv := int(curU[0]), int(curV[0])
	yuvToRGBA(int(topY[0]), (3*tlu+lu+2)>>2, (3*tlv+lv+2)>>2, topDst[0:4])
	if botY != nil {
		yuvToRGBA(int(botY[0]), (3*lu+tlu+2)>>2, (3*lv+tlv+2)>>2, botDst[0:4])
	}
	for x := 1; x <= last; x++ {
		tu, tv := int(topU[x]), int(topV[x])
		cu, cv := int(curU[x]), int(curV[x])
		au := tlu + tu + lu + cu + 8
		av := tlv + tv + lv + cv + 8
		d12u := (au + 2*(tu+lu)) >> 3
		d12v := (av + 2*(tv+lv)) >> 3
		d03u := (au + 2*(tlu+cu)) >> 3
		d03v := (av + 2*(tlv+cv)) >> 3
		i := 4 * (2*x - 1)
		yuvToRGBA(int(topY[2*x-1]), (d12u+tlu)>>1, (d12v+tlv)>>1, topDst[i:i+4])
		yuvToRGBA(int(topY[2*x]), (d03u+tu)>>1, (d03v+tv)>>1, topDst[i+4:i+8])
		if botY != nil {
			yuvToRGBA(int(botY[2*x-1]), (d03u+lu)>>1, (d03v+lv)>>1, botDst[i:i+4])
			yuvToRGBA(int(botY[2*x]), (d12u+cu)>>1, (d12v+cv)>>1, botDst[i+4:i+8])
		}
		tlu, tlv, lu, lv = tu, tv, cu, cv
	}
	if n&1 == 0 {
		i := 4 * (n - 1)
		yuvToRGBA(int(topY[n-1]), (3*tlu+lu+2)>>2, (3*tlv+lv+2)>>2, topDst[i:i+4])
		if botY != nil {
			yuvToRGBA(int(botY[n-1]), (3*lu+tlu+2)>>2, (3*lv+tlv+2)>>2, botDst[i:i+4])
		}
	}
}

func yuvToRGBA(y, u, v int, dst []uint8) {
	_ = dst[3]
	yy := multHi(y, 19077)
	dst[0] = clipYUV(yy + multHi(v, 26149) - 14234)
	dst[1] = clipYUV(yy - multHi(u, 6419) - multHi(v, 13320) + 8708)
	dst[2] = clipYUV(yy + multHi(u, 33050) - 17685)
	dst[3] = 255
}

// toRGBA writes the frame as RGBA (alpha 255) into pix with the given stride.
func (f *vp8Frame) toRGBA(pix []uint8, stride int) {
	w, h := f.w, f.h
	yrow := func(y int) []uint8 { return f.y[y*f.ystride : y*f.ystride+w] }
	urow := func(y int) []uint8 { return f.u[y*f.uvs:] }
	vrow := func(y int) []uint8 { return f.v[y*f.uvs:] }
	out := func(y int) []uint8 { return pix[y*stride : y*stride+4*w] }
	upsamplePair(yrow(0), nil, urow(0), vrow(0), urow(0), vrow(0), out(0), nil, w)
	y := 1
	for ; y+1 < h; y += 2 {
		c := (y + 1) >> 1
		upsamplePair(yrow(y), yrow(y+1), urow(c-1), vrow(c-1), urow(c), vrow(c), out(y), out(y+1), w)
	}
	if y < h { // even height: the last row on its own
		c := (h - 1) >> 1
		upsamplePair(yrow(h-1), nil, urow(c), vrow(c), urow(c), vrow(c), out(h-1), nil, w)
	}
}
