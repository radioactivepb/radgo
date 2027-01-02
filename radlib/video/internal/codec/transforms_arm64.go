//go:build !purego

package codec

//go:noescape
func vp8ResidualNEON(dst *uint16, ds int, coefs *int16)

//go:noescape
func mpeg2RowsNEON(dst, src *int32)

//go:noescape
func mpeg2ColumnsNEON(dst, src *int32)

//go:noescape
func theoraRowsNEON(dst, src *int32)

//go:noescape
func theoraColumnsNEON(dst, src *int32)

//go:noescape
func transpose4NEON(dst, src *int32, stride int)

//go:noescape
func addSamplesNEON(dst *uint16, ds int, src *int32, n, rnd, shift, hi int)

//go:noescape
func addBytesNEON(dst *byte, ds int, src *int32)

//go:noescape
func putBytesNEON(dst *byte, ds int, src *int32)

// The transforms of MPEG-2 and of Theora.
var (
	MPEG2Rows     = Transform(mpeg2RowsNEON)
	MPEG2Columns  = Transform(mpeg2ColumnsNEON)
	TheoraRows    = Transform(theoraRowsNEON)
	TheoraColumns = Transform(theoraColumnsNEON)
)

func addSamples(dst *uint16, ds int, src *int32, n, rnd, shift, hi int) {
	addSamplesNEON(dst, ds, src, n, rnd, shift, hi)
}

func vp8Residual(dst *uint16, ds int, coefs *int16) { vp8ResidualNEON(dst, ds, coefs) }

func addBytes(dst *byte, ds int, src *int32) { addBytesNEON(dst, ds, src) }

func putBytes(dst *byte, ds int, src *int32) { putBytesNEON(dst, ds, src) }

// Lanes is the number of columns that a Transform does at once.
const Lanes = 4

// HaveTransforms says that the transforms can be used.
const HaveTransforms = true

func transpose(dst, src *int32, stride, _ int) { transpose4NEON(dst, src, stride) }
