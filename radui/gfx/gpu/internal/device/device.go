// Package device is what the GPU canvas needs from a graphics API. The
// canvas fills a [Frame]; package vulkan carries it out. Metal and
// Direct3D can follow behind the same interface.
package device

import (
	"image"
	"time"
	"unsafe"
)

// Format is a texture's pixel format.
type Format uint8

const (
	// R8 has one byte a pixel, for coverage.
	R8 Format = iota
	// BGRA8 has blue, green, red and alpha bytes, as gfx.Surface does.
	BGRA8
)

// Size returns the bytes a pixel takes.
func (f Format) Size() int {
	if f == R8 {
		return 1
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
}

// Device is an open graphics card. Its methods can be called from any
// goroutine. When the driver fails, the device is lost: Err returns the
// reason, and so does everything else. Wrong arguments and memory that is
// used up are errors after which the device goes on.
type Device interface {
	Info() Info
	// NewTexture makes a texture. Only a target can be drawn on.
	NewTexture(f Format, w, h int, target bool) (Texture, error)
	// NewFrame returns an empty frame for this device. It waits if the
	// card is several frames behind.
	NewFrame() (*Frame, error)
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

// Shader names a program that draws instances.
type Shader uint8

const (
	// Fill draws rectangles in one colour, solid or through coverage from
	// the texture in slot 0. Its instances are of type [FillInstance].
	Fill Shader = iota
	NumShaders
)

// FillInstance is one rectangle for [Fill].
type FillInstance struct {
	X0, Y0, X1, Y1 int16  // device pixels
	U, V           uint16 // where the coverage of (X0, Y0) is
	Flags          uint32
	Color          uint32 // premultiplied; blue in the lowest byte
	_              uint32
}

// InstanceSize is the size of every shader's instances, so that they can
// share a stream. What doesn't fit goes into the paints.
const InstanceSize = 24

var _ [InstanceSize]byte = [unsafe.Sizeof(FillInstance{})]byte{}

// HasCoverage is the flag of a [FillInstance] that uses the texture.
const HasCoverage = 1

// Factor is what a colour is multiplied by when it is blended.
type Factor uint8

const (
	Zero Factor = iota
	One
	SrcAlpha
	OneMinusSrcAlpha
	DstAlpha
	OneMinusDstAlpha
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
const Slots = 4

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
