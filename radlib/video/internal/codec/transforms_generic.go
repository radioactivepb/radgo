//go:build (!amd64 && !arm64) || purego

package codec

// Lanes is the number of columns that a Transform does at once.
const Lanes = 4

// HaveTransforms says that the transforms can be used: not here.
const HaveTransforms = false

var (
	VP9DCT                    [4]Transform
	VP9ADST                   [3]Transform
	MPEG2Rows, MPEG2Columns   Transform
	TheoraRows, TheoraColumns Transform
)

func transpose(_, _ *int32, _, _ int)                       {}
func addSamples(_ *uint16, _ int, _ *int32, _, _, _, _ int) {}
func vp8Residual(_ *uint16, _ int, _ *int16)                {}
func addBytes(_ *byte, _ int, _ *int32)                     {}
func putBytes(_ *byte, _ int, _ *int32)                     {}
