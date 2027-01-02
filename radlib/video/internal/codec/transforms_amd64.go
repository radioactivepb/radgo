//go:build !purego

package codec

//go:noescape
func vp8ResidualAVX2(dst *uint16, ds int, coefs *int16)

//go:noescape
func mpeg2RowsAVX2(dst, src *int32)

//go:noescape
func mpeg2ColumnsAVX2(dst, src *int32)

//go:noescape
func theoraRowsAVX2(dst, src *int32)

//go:noescape
func theoraColumnsAVX2(dst, src *int32)

//go:noescape
func transpose8AVX2(dst, src *int32, stride int)

//go:noescape
func transpose4AVX2(dst, src *int32, stride int)

//go:noescape
func addSamplesAVX2(dst *uint16, ds int, src *int32, n, rnd, shift, hi int)

//go:noescape
func addBytesAVX2(dst *byte, ds int, src *int32)

//go:noescape
func putBytesAVX2(dst *byte, ds int, src *int32)

// The transforms of MPEG-2 and of Theora.
var (
	MPEG2Rows     = Transform(mpeg2RowsAVX2)
	MPEG2Columns  = Transform(mpeg2ColumnsAVX2)
	TheoraRows    = Transform(theoraRowsAVX2)
	TheoraColumns = Transform(theoraColumnsAVX2)
)

func addSamples(dst *uint16, ds int, src *int32, n, rnd, shift, hi int) {
	addSamplesAVX2(dst, ds, src, n, rnd, shift, hi)
}

func vp8Residual(dst *uint16, ds int, coefs *int16) { vp8ResidualAVX2(dst, ds, coefs) }

func addBytes(dst *byte, ds int, src *int32) { addBytesAVX2(dst, ds, src) }

func putBytes(dst *byte, ds int, src *int32) { putBytesAVX2(dst, ds, src) }

// Lanes is the number of columns that a Transform does at once, if the block
// has as many.
const Lanes = 8

// HaveTransforms says that the transforms can be used.
var HaveTransforms = hasAVX2

func transpose(dst, src *int32, stride, lanes int) {
	if lanes == 8 {
		transpose8AVX2(dst, src, stride)
	} else {
		transpose4AVX2(dst, src, stride)
	}
}
