// Package vidframe lets the graphics card's renderer in radui/gfx/gpu and the
// decoders in radlib/video/decode see what a video.Frame holds inside,
// without exported API in radlib/video. That package fills the variables in
// when it is initialised; nothing else may set them.
package vidframe

import (
	"image"
	"sync/atomic"

	"git.radon.win/radon/radgo/internal/yuv"
)

// Of returns a number for the pixels of a frame (a *video.Frame): no other
// frame of this process has it but one that shares them (Split), and the same frame has another one after its
// memory was given back.
var Of func(frame any) uint64

// Conversion and Chroma return how a frame's samples become colours, and
// where its chroma samples are.
var (
	Conversion func(frame any) yuv.Conversion
	Chroma     func(frame any) yuv.Chroma
)

// Bright returns how the samples of a frame of HDR video become light for a
// screen that can be headroom times as bright as white (yuv.Conversion.Bright).
// It reports false for other frames. A headroom of 1 only asks.
var Bright func(frame any, headroom float64) (yuv.Conversion, bool)

// Rows returns which rows of each plane a frame shows, where the others have to
// be made up of them: 1 for the even ones, 2 for the odd ones, 0 for all.
var Rows func(frame any) int

// Whole returns the frame that has the pixels of one that video.Frame.Split
// has made, and that SharedOf knows; of other frames it returns themselves.
var Whole func(frame any) any

// Shared is memory with the planes of luma and of chroma pairs that a graphics
// card can draw from without a copy.
type Shared struct {
	// Handle is an IOSurface on macOS. On Windows it is an NT handle of a
	// texture of Direct3D 11, NV12 or P010, for shaders; what was copied into
	// it is there. It is good as long as the frame is kept, and so are the
	// descriptors in Memory.
	Handle uintptr
	// Card is which card has the memory: on Linux deviceUUID and driverUUID
	// of Vulkan, on Windows the adapter's LUID and zeros, on macOS only zeros.
	Card [32]byte
	// Memory is for Linux and has the memory of each plane. A plane
	// is an image of R8 and R8G8, or R16 and R16G16, of one level and layer,
	// with optimal tiling, for transfers in both directions and sampling. It
	// is in the general layout and belongs to VK_QUEUE_FAMILY_EXTERNAL.
	Memory [2]VulkanMemory
	// Buffers, if it isn't nil, takes the place of Memory: each plane is then in
	// a dma-buf that another driver than Vulkan's has made, also on Linux. It is
	// an image of the same formats and sizes, which belongs to
	// VK_QUEUE_FAMILY_FOREIGN_EXT and can only be read.
	Buffers *[2]DMABuf

	// ID is a number for the memory. Later frames in the same have it too,
	// but nothing else as long as somebody has the memory.
	ID    uint64
	Sizes [2]image.Point // of the planes, in samples and pairs
	At    image.Point    // the picture's first pixel, at even numbers
}

// VulkanMemory is memory of a card, all of it for one image.
type VulkanMemory struct {
	FD   int // VK_EXTERNAL_MEMORY_HANDLE_TYPE_OPAQUE_FD_BIT
	Size uint64
	Type uint32 // memoryTypeIndex
}

// DMABuf is a plane in memory of a card that the Linux kernel knows.
type DMABuf struct {
	FD     int // both planes may have the same
	Size   uint64
	Offset uint64
	Pitch  uint64
	// Modifier is DRM_FORMAT_MOD_...: how the card has the samples in order.
	Modifier uint64
}

// DrawsOn has both names of the card that draws the app's windows on Linux, for
// decoders that don't use Vulkan: Shared.Card, and the number of its render node
// (st_rdev). Nil if the driver doesn't say the latter.
var DrawsOn atomic.Pointer[DrawingCard]

// DrawingCard is a card as Vulkan and as the kernel know it.
type DrawingCard struct {
	Card [32]byte
	Node uint64
}

// DrawsWith is the Shared.Card of the card that draws the app's windows, if
// they are drawn on one: a decoder on the same card needs no copies.
var DrawsWith atomic.Pointer[[32]byte]

// AnyCard has a test on Windows give the decoders the device of a card that
// says that it doesn't decode the video. Some then decode on the processor into
// its textures, so that these can be tested without a video unit.
var AnyCard bool

// VideoNodes, if a test has set it, are the devices that VA-API tries on Linux in
// place of the computer's.
var VideoNodes []string

// NotKept, if a test has set it, is told why a picture that was to stay on the
// card goes to ordinary memory. Only the decoders of Windows do so.
var NotKept atomic.Pointer[func(why string)]

// SharedOf returns the memory of a frame. It reports false for one that is
// in ordinary memory only. It is nil if the program has no system decoder.
var SharedOf func(frame any) (Shared, bool)
