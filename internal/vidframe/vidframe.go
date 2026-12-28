// Package vidframe lets the graphics card's renderer in radui/gfx/gpu and the
// decoders in radlib/video/decode see what a video.Frame holds inside,
// without exported API in radlib/video. That package fills the variables in
// when it is initialised; nothing else may set them.
package vidframe

import "git.radon.win/radon/radgo/internal/yuv"

// Of returns a number for the pixels of a frame (a *video.Frame): no other
// frame of this process has it, and the same frame has another one after its
// memory was given back.
var Of func(frame any) uint64

// Conversion and Chroma return how a frame's samples become colours, and
// where its chroma samples are.
var (
	Conversion func(frame any) yuv.Conversion
	Chroma     func(frame any) yuv.Chroma
)
