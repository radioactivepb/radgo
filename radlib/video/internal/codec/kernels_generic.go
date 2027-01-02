//go:build (!amd64 && !arm64) || purego

package codec

func Cdef(dst []uint16, ds int, src []uint16, pos, ss, w, h int, p *CdefParams) {
	cdefGo(dst, ds, src, pos, ss, w, h, p)
}

// Warp filters the 8x8 block at dst as p says, from 15 rows of 15 samples of
// src.
func Warp(dst []uint16, ds int, src []uint16, ss int, p *WarpParams) {
	warpGo(dst, ds, src, ss, p)
}

func PackBytes(dst []byte, src []uint16) { packBytesGo(dst, src) }

// DeblockH filters the 8 samples from pix[pos] and those above them, across a
// horizontal edge. size is one that deblockGo knows.
func DeblockH(pix []uint16, pos, stride, size int, l *DeblockLimits) {
	deblockGo(pix, pos, stride, 1, size, 8, l)
}

// DeblockV filters the 8 samples down from pix[pos] and those left of them,
// across a vertical edge.
func DeblockV(pix []uint16, pos, stride, size int, l *DeblockLimits) {
	deblockGo(pix, pos, 1, stride, size, 8, l)
}

const wordLanes = 8

const hasVectors = HaveTransforms

func transposeWords(dst *int16, ds int, src *int16, ss int) { panic("no vectors") }
