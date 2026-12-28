// Package vidframe lets the graphics card's renderer in radui/gfx/gpu and the
// decoders in radlib/video/decode see what a video.Frame holds inside,
// without exported API in radlib/video. That package fills the variables in
// when it is initialised; nothing else may set them.
package vidframe

import (
	"image"

	"git.radon.win/radon/radgo/internal/yuv"
)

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

// Shared is memory with the planes of luma and of chroma pairs that a graphics
// card can draw from without a copy.
type Shared struct {
	Handle uintptr // an IOSurface; it is good as long as the frame is kept
	// ID is a number for the memory. Later frames in the same have it too,
	// but nothing else as long as somebody has the memory.
	ID    uint64
	Sizes [2]image.Point // of the planes, in samples and pairs
	At    image.Point    // the picture's first pixel, at even numbers
}

// SharedOf returns the memory of a frame. It reports false for one that is
// in ordinary memory only. It is nil if the program has no system decoder.
var SharedOf func(frame any) (Shared, bool)
