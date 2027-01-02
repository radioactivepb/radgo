//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"image"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
)

// This file is the seam between the codecs and Vulkan: a codec turns packets
// into steps, and the Decoder carries them out without knowing the codec.

// codec follows a stream. There is one implementation for each of H.264,
// H.265, VP9 and AV1.
type codec interface {
	// stream says what the stream needs, from the track's configuration.
	// It is false if only the packets tell.
	stream() (stream, bool)
	// next returns what to do for a packet. Steps that come with an error
	// are good. They refer to the packet's data.
	next(p media.Packet) ([]step, error)
	// drain returns what is left at the end. After it, and after reset, the
	// next packet is one that can be decoded without others.
	drain() []step
	reset()
}

// step is a picture to decode, or an event, in this order: the events are for
// after the picture.
type step struct {
	pic    *picture // or nil
	events []event
}

// event says that a frame is to be shown now, that nothing will ask for it any
// more, or both.
type event struct {
	frame uint64
	show  bool
	last  bool
	// at is the packet with the time to show it at; nil means the one it
	// was decoded from.
	at *media.Packet
}

// stream is what a video session and its images are made for.
type stream struct {
	op           uint32 // VkVideoCodecOperationFlagBitsKHR
	profile      uint32 // of the codec, a Std number
	interlaced   bool   // H.264: fields may come
	grain        bool   // AV1: the driver adds the film grain
	chroma, bits uint32
	size         image.Point // the largest coded size
	slots        int         // of the decoded picture buffer
	refs         int         // the most active reference pictures
	level        uint32      // a Std number, for the log
	// grows says that pictures may be of another size than the ones they
	// refer to: VP9 and AV1.
	grows bool
}

// picture is a frame or a field to decode.
type picture struct {
	stream stream
	coded  image.Point // the size to decode
	look   *look
	// params is a comparable value that stands for the parameter sets, and
	// makeParams writes them for vkCreateVideoSessionParametersKHR.
	params     any
	makeParams func(b *chelper.Batch) ptr

	frame uint64
	// fields is 0 for a frame, else which field it is: 1 the upper one, 2
	// the lower. more says that the other field is the next picture.
	fields uint8
	more   bool
	scan   scan

	slot int
	ref  bool // it can be referred to; else the slot is empty after it
	refs []reference
	// grain says that the driver adds film grain, so what is shown isn't
	// what later pictures refer to.
	grain bool

	// data are the pieces of the bitstream, each with a start code before it
	// if startCodes is set.
	data       [][]byte
	startCodes bool

	// info writes the codec's picture info. offsets says where each piece of
	// data is in the bitstream buffer, from the start of the picture, and
	// known which slots are among the reference slots of the operation.
	info func(b *chelper.Batch, offsets []uint32, known func(slot int) bool) ptr
	// setup writes the codec's slot info of the picture itself.
	setup func(b *chelper.Batch) ptr
}

// scan is what video.Frame says of interlaced frames.
type scan struct{ interlaced, topFirst bool }

// reference is a picture that another one may refer to.
type reference struct {
	slot int
	n    int // what it counts for: 2 if it is both fields of a frame
	info func(b *chelper.Batch) ptr
	// optional says that the stream doesn't promise the picture, so it is
	// no error if it isn't there.
	optional bool
}

// look is what a frame looks like once it is decoded.
type look struct {
	crop   image.Rectangle // of the coded picture
	render image.Point     // zero: the size of crop
	gray   bool
	color  media.ColorInfo
	chroma video.ChromaSite
}
