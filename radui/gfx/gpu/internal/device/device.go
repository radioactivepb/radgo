// Package device is what the GPU canvas needs from a graphics API. The
// canvas fills a [Frame]; package vulkan carries it out. Metal and
// Direct3D can follow behind the same interface.
package device

import (
	"errors"
	"image"
	"math"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/internal/vidframe"
)

// ErrBusy means that the card is still at work on as many frames as may be
// in flight. The device goes on; [Device.Ready] says when to try again.
var ErrBusy = errors.New("device: the card is busy with earlier frames")

// Format is a texture's pixel format.
type Format uint8

const (
	// R8 has one byte a pixel, for coverage.
	R8 Format = iota
	// BGRA8 has blue, green, red and alpha bytes, as gfx.Surface does.
	BGRA8
	// RG8, R16 and RG16 have one or two numbers of 8 or 16 bits: the planes
	// of videos. A shader reads them as 0 to 1. Not every card has those of
	// 16 bits, see [Info.Has].
	RG8
	R16
	RG16
	// RGBA16F has red, green, blue and alpha as floats of 16 bits. Every
	// device that has programs has it, also as a target.
	RGBA16F
	NumFormats
)

// Size returns the bytes a pixel takes.
func (f Format) Size() int {
	switch f {
	case R8:
		return 1
	case RG8, R16:
		return 2
	case RGBA16F:
		return 8
	}
	return 4
}

// Texture is a picture in the graphics card's memory. What is in a new one
// is undefined.
type Texture interface {
	Size() image.Point
	Format() Format
	// Free gives the memory back once the frames that use the texture are
	// done. The texture can't be used in new ones.
	Free()
}

// Info describes a device.
type Info struct {
	Name       string
	Software   bool // no graphics card, only a program
	MaxTexture int  // longest side of a texture
	// DualSource: a shader may give each colour channel an alpha of its
	// own, which RGB text needs.
	DualSource bool
	// Missing has the bit 1<<f for each format f that textures can't have.
	Missing uint32
	// Programs is what NewProgram takes, or NoPrograms.
	Programs Language
	// Card is which card it is, as in vidframe.Shared. It is zero on macOS.
	Card [32]byte
	// Node is the number (st_rdev) of the card's render node in /dev/dri on
	// Linux, or zero.
	Node uint64
	// NoHelper is why the driver runs in the app and not in a helper
	// process, where that is meant to be.
	NoHelper error
}

// Has reports whether textures can have the format. All cards have R8, BGRA8
// and RG8. Of those that aren't missing R8, BGRA8 and RGBA16F can be drawn on.
func (i Info) Has(f Format) bool { return f < NumFormats && i.Missing&(1<<f) == 0 }

// Device is an open graphics card. Its methods can be called from any
// goroutine. When the driver fails, the device is lost: Err returns the
// reason, and so does everything else. Wrong arguments and memory that is
// used up are errors after which the device goes on.
type Device interface {
	Info() Info
	// NewTexture makes a texture. Only a target can be drawn on.
	NewTexture(f Format, w, h int, target bool) (Texture, error)
	// NewProgram has the driver make a program from code in the language
	// Info.Programs, for targets of the format. It returns at once, and
	// meanwhile frames can be drawn: a driver can take seconds.
	NewProgram(code []byte, f Format) (Program, error)
	// NewFrame returns an empty frame for this device. It waits if the
	// card is several frames behind, and returns [ErrBusy] when that takes
	// seconds.
	NewFrame() (*Frame, error)
	// Ready reports whether NewFrame would return without waiting. If it
	// wouldn't and wake isn't nil, wake is called once from another
	// goroutine when it is time to ask again. A later call by the same
	// caller, which can be of any comparable type, replaces the function.
	Ready(caller any, wake func()) (bool, error)
	// Submit sends the frame off without waiting for the card. The frame
	// belongs to the device from then on, also after an error. Frames are
	// drawn in the order they were submitted.
	Submit(f *Frame) (Ticket, error)
	// Drop gives back a frame that won't be submitted.
	Drop(f *Frame)
	// Read waits until everything submitted is drawn and copies a part of
	// a texture to pix, whose rows are stride bytes apart. It is slow, and
	// meant for tests and screenshots.
	Read(t Texture, r image.Rectangle, pix []byte, stride int) error
	Err() error
	Close()
}

// Ticket stands for a submitted frame. Its methods can be called from any
// goroutine. The frames of a device that is lost or closed count as done,
// though they may not be drawn: before showing one look at the device's
// Err.
type Ticket interface {
	Done() bool
	// Wait waits until the card has drawn the frame. It reports whether it
	// did so in time.
	Wait(timeout time.Duration) bool
}

// Importer is a [Device] that can draw from memory of the caller's without a
// copy.
type Importer interface {
	// Import has a stream of f hold the first n bytes of mem: whole pages
	// that stay there and aren't changed until the frame is drawn. The
	// streams are 0 Instances, 1 Paints, 2 Texels.
	Import(f *Frame, stream int, mem []byte, n int) error
	// Forget says that mem will go away. No frame in flight uses it.
	Forget(mem []byte)
}

// Sharer is a [Device] that can draw from the memory of a video decoder.
type Sharer interface {
	// Planes returns textures with the memory of the two planes of a frame,
	// which are of these formats. They keep the memory. Nobody may write to
	// it while a frame that draws them is in flight.
	Planes(s vidframe.Shared, formats [2]Format) ([2]Texture, error)
	// Refilled says that the memory of textures from Planes has another frame
	// in it than when they were last drawn.
	Refilled(ts [2]Texture)
}

// WindowChain shows what a card draws in a window of Windows. Its methods
// belong on the window's thread.
type WindowChain interface {
	// Resize gives the picture another size, if it has another one. What was
	// in it is gone, but the window keeps what it shows.
	Resize(size image.Point) error
	// Texture returns the picture, to copy a frame to. Resize makes a new
	// one.
	Texture() Texture
	// Show shows the picture once the frame is drawn that t stands for, or
	// at once if t is nil. Only the parts in dirty have changed, or anything
	// if that is empty. It may return before the window shows it.
	Show(t Ticket, dirty []image.Rectangle) error
	// Missed reports whether Windows left out the last picture, which it
	// does while nobody could see it: the screen is locked or off.
	Missed() bool
	// Finish waits until the card has done everything so far, what was shown
	// included, or until the time is up.
	Finish(timeout time.Duration) error
	// Close ends the chain. The window keeps what it shows.
	Close()
	// Gone returns a channel that is closed once the chain is gone after
	// Close. That takes longer if the driver hangs in another process, and
	// until then whoever draws on the window waits for the driver too.
	Gone() <-chan struct{}
	// Late reports whether the driver, in another process, hasn't answered
	// for a while. It may hang, and drawing on the window then waits for it.
	Late() bool
}

// Shader names a program that draws instances. All of them use the type
// [Instance], so that they can share a stream, and round to 8 bits as
// gfx.Surface does, but for Encode and a Video on a target of RGBA16F.
type Shader uint8

const (
	// Paint draws rectangles in a colour, gradient or image.
	Paint Shader = iota
	// Composite puts a part of the texture [Image] on one of [Below] and
	// draws the result, for blend modes and clips that the card can't
	// blend. The gfx.BlendMode is in bits 16 to 20 of the flags.
	Composite
	// PaintLCD is Paint for a Solid colour whose coverage can differ between
	// the colour channels: with the flag [ThreeCoverages] it is three bytes a
	// pixel, red first, in the texture or the paints. Its second output, for
	// [OneMinusSrc1Color], is how much of the target each channel covers, so
	// it needs Info.DualSource. With one coverage it draws as Paint does
	// under [Over], so both can be in one draw.
	PaintLCD
	// Effects runs one pass of a blur, shadow or colour filter on the
	// texture [Image], as the paint's words say.
	Effects
	// Video draws a frame of a video, whose luma is in the texture [Image]
	// and whose chroma is in [Below], as the paint's words say.
	Video
	// Encode copies pixels of the texture [Image], with the numbers that the
	// screen needs for their light. It is for targets of RGBA16F. The draw's
	// Args are those of an [Encoding].
	Encode
	NumShaders
)

// Pages is how many textures of coverage a draw can read from.
const Pages = 4

// The slots of the textures that shaders use.
const (
	// Atlas is the first of the Pages slots for coverage. The bits of an
	// instance's flags from [AtlasPage] on say which of them it reads.
	Atlas = 0
	Image = Atlas + Pages
	Below = Image + 1 // what the target holds
)

// Instance is one rectangle to draw.
type Instance struct {
	X0, Y0, X1, Y1 int16 // pixels of the target
	// Coverage says where the coverage of (X0, Y0) is: x and y in one of the
	// textures from [Atlas] on, see [At], or the number of a byte in the paints,
	// from which on one row of the rectangle follows the other.
	Coverage uint32
	Flags    uint32
	// Paint is the colour (premultiplied, blue in the lowest byte), the
	// place in [Image] of (X0, Y0), or the number of the paint's first
	// word in the paints.
	Paint uint32
	More  uint32 // for Composite: the place in Below
}

// InstanceSize is the size of an Instance.
const InstanceSize = 24

var _ [InstanceSize]byte = [unsafe.Sizeof(Instance{})]byte{}

// At packs a place in a texture.
func At(x, y int) uint32 { return uint32(x)&0xffff | uint32(y)<<16 }

// The flags of an [Instance]. Bits 8 to 15 are 255 minus the opacity.
const (
	AtlasCoverage uint32 = 1 // without these two all pixels are covered
	BytesCoverage uint32 = 2

	Solid  uint32 = 0 << 2
	Blit   uint32 = 1 << 2 // the image's own pixels
	Linear uint32 = 2 << 2 // these are described in package paint
	Radial uint32 = 3 << 2
	Conic  uint32 = 4 << 2
	Sample uint32 = 5 << 2
	Grid   uint32 = 6 << 2
	// A colour, covered as far as a blurred shape in the image is.
	Blurred uint32 = 7 << 2

	// Layered scales the colour by the coverage and then by the opacity,
	// not by their product: the two round differently.
	Layered uint32 = 1 << 5
	// AtlasPage is the shift of the two bits that number the atlas's page.
	AtlasPage = 6
	// ThreeCoverages is for PaintLCD, see there.
	ThreeCoverages uint32 = 1 << 21
)

// Curve is how the numbers of colours stand for light, in which 1 is white. In
// a texture of RGBA16F they go on beyond 1, and below 0 for colours outside of
// sRGB, where the curve is the same the other way round.
type Curve uint32

const (
	SRGB    Curve = iota // that of IEC 61966-2-1, with its straight part
	Gamma22              // light is the 2.2nd power
)

// Encoding is what numbers a screen wants for light.
type Encoding struct {
	Output Output
	Curve  Curve // of what is encoded
	// White is what the light of white is multiplied by: for PQ its cd/m²
	// divided by 10000, for LinearSRGB what the screen takes for white.
	White float32
}

// Output is a kind of numbers.
type Output uint32

const (
	AsIs       Output = iota // the same numbers
	PQ2020                   // the curve of SMPTE ST 2084, with the primaries of BT.2020
	LinearSRGB               // light itself, with the primaries of sRGB
	NumOutputs
)

// Args returns the encoding as the shader wants it.
func (e Encoding) Args() [6]uint32 {
	return [6]uint32{uint32(e.Output), uint32(e.Curve), math.Float32bits(e.White)}
}

// Factor is what a colour is multiplied by when it is blended.
type Factor uint8

const (
	Zero Factor = iota
	One
	SrcAlpha
	OneMinusSrcAlpha
	DstAlpha
	OneMinusDstAlpha
	// OneMinusSrc1Color is by the shader's second output, channel by
	// channel.
	OneMinusSrc1Color
	NumFactors
)

// Blend is how a shader's premultiplied colour and the target's are added
// up. The zero value clears; [Replace] and [Over] are the usual ones.
type Blend struct{ Src, Dst Factor }

var (
	Replace = Blend{One, Zero}
	Over    = Blend{One, OneMinusSrcAlpha}
)

// Slots is how many textures a draw can use.
const Slots = Pages + 2

// Draw draws instances.
type Draw struct {
	Shader   Shader
	Blend    Blend
	Textures [Slots]Texture // nil where the shader needs none
	Clip     image.Rectangle
	Args     [6]uint32 // for the shader
	First    int       // instance
	Count    int
}

// Load is what a pass starts with.
type Load uint8

const (
	Keep    Load = iota // what the target holds
	Clear               // a colour
	Discard             // anything: all of the target will be drawn over
)
