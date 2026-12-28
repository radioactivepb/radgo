// Package h265 reads what a hardware video decoder has to be told about an
// H.265 (HEVC) stream: the parameter sets, the slice headers and the state of
// the decoded picture buffer. It decodes no pixels.
//
// The section and clause numbers in this package are those of ITU-T H.265.
// Fields have the names that the specification gives its syntax elements,
// written the Go way (sps_max_sub_layers_minus1 is SPSMaxSubLayersMinus1), so
// they also match the fields of Vulkan's StdVideoH265 structures. A flag
// array, such as used_by_curr_pic_s0_flag, is a bit mask with bit i for
// element i, as in those structures.
//
// A Decoder takes packets in decoding order and says for each picture which
// slot of the picture buffer it is written to, which slots it refers to and
// which slots are then to be shown.
package h265

import (
	"errors"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

var (
	// ErrData is wrapped by the errors for damaged streams.
	ErrData = errors.New("h265: damaged stream")
	// ErrUnsupported is wrapped by the errors for streams that use something
	// this package leaves out.
	ErrUnsupported = errs.Unsupported("h265: unsupported stream")
)
