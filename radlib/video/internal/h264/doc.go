// Package h264 reads the headers of H.264 video (ITU-T H.264, ISO/IEC
// 14496-10) and keeps its decoded picture buffer, for decoders in hardware:
// they decode the slices of a picture, but have to be told which pictures it
// refers to, where those are, and when a picture is to be shown.
//
// A [Decoder] takes the packets of a track and says for each what to decode
// ([Picture]) and which frames to show. It decodes no pixels and knows no
// system's interface.
//
// What a hardware decoder can't do either is reported as [ErrUnsupported]:
// flexible macroblock ordering, data partitioning and the scalable and
// multiview extensions, whose base view is decoded.
package h264

import "errors"

var (
	// ErrData is wrapped by the errors for damaged streams. The decoder goes
	// on with the next packet.
	ErrData = errors.New("h264: damaged data")
	// ErrUnsupported is wrapped by the errors for what this package and
	// hardware decoders don't do.
	ErrUnsupported = errors.New("h264: unsupported")
)
