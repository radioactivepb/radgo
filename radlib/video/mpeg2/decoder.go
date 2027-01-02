// Package mpeg2 decodes MPEG-2 and MPEG-1 video, as on DVDs, in recordings of
// television and in older files. It is written in Go alone, with
// vector instructions on amd64 and arm64, and needs nothing from the system.
//
// It decodes the Main, High and 4:2:2 profiles with interlaced pictures of
// every kind. The scalable profiles, which nothing uses, are not supported.
//
// # Quick start
//
//	var d mpeg2.Decoder
//	for each packet of the track {
//		frames, err := d.Push(packet.Data, packet.PTS)
//		if err != nil { ... } // go on with the next key frame
//		for _, f := range frames {
//			// show f.Planes at the time f.Tag; then f.Release()
//		}
//	}
//	frames, err := d.Drain()
//
// Packets come from a demuxer such as those of radlib/media. To play video
// use radlib/video/decode.
//
// # Interlaced video
//
// A frame of interlaced video holds two pictures, taken one after the other:
// its even rows and its odd rows. This package returns such frames as they
// are, with Frame.Interlaced set. A screen shows them best deinterlaced, which
// video.Frame does when it is drawn.
//
// # Damage
//
// Recordings of television often miss parts. Where macroblocks are missing or
// damaged the frame shows the one before it, and Frame.Damaged is set. Errors
// are for packets that give no frame at all.
//
// # Speed
//
// The decoder uses all processors, and AVX2 or NEON where there is one. On
// four cores of a 2.1 GHz server Push gives about 620 frames a second of
// interlaced 1920x1080 at 17 Mbit/s, and 185 on one. The build tag purego
// leaves out the vector code.
//
// # Exactness
//
// The standard leaves the rounding of the inverse transform open within
// limits. This package rounds as FFmpeg does, so that its frames are bit for
// bit the same.
//
// # Status
//
// Experimental: new in 1.3.
package mpeg2

import (
	"errors"
	"fmt"
	"runtime"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
)

var (
	// ErrInvalid is wrapped by the errors for data that isn't valid MPEG-2
	// or MPEG-1 video.
	ErrInvalid = errors.New("mpeg2: invalid data")
	// ErrUnsupported is wrapped by the errors for the scalable profiles. It
	// matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("mpeg2: unsupported feature")
	// ErrTooLarge is wrapped by the errors for frames over
	// Decoder.MaxPixels.
	ErrTooLarge = errors.New("mpeg2: frame exceeds the pixel limit")
)

// DefaultMaxPixels bounds the area of a frame when Decoder.MaxPixels is zero:
// 8192x8192, as a few bytes can ask for a frame of any size.
const DefaultMaxPixels = 1 << 26

// Decoder decodes an MPEG-2 or MPEG-1 stream. The zero value is ready to use.
// A Decoder is for one goroutine at a time, though it starts others itself.
type Decoder struct {
	// MaxPixels bounds the area of a frame; a larger frame gives an error
	// wrapping ErrTooLarge. Zero means DefaultMaxPixels, a negative value no
	// limit, for trusted input only.
	MaxPixels int
	// Threads is the number of goroutines that decode a frame. Zero means as
	// many as there are processors, up to 16; one starts none. The frames
	// are the same with any number.
	Threads int

	parser  parser
	current *work // the frame whose pictures are being collected

	before, last *decoded // the reference frames, the older one first
	held         *decoded // last while it waits to be shown
	broken       int      // see startFrame
	started      int      // frames of the packet at work

	pools   pools
	work    []<-chan struct{} // frames that may still be in work
	outputs []*decoded
}

// Frame is a decoded frame.
type Frame struct {
	Width, Height int
	// RenderWidth and RenderHeight are the size to show the frame in with
	// square pixels.
	RenderWidth, RenderHeight int
	// SubsamplingX and SubsamplingY are 1 if the second and third plane have
	// half the columns and half the rows, rounded up.
	SubsamplingX, SubsamplingY int
	// Planes are Y, U and V: rows of Strides bytes. They are only to be read:
	// the decoder predicts later frames from them.
	Planes  [3][]byte
	Strides [3]int
	// Color is what the stream says of its colors. Zeros are unknown.
	Color media.ColorInfo
	// Interlaced says that the even and the odd rows are two pictures from
	// different times. TopFirst says which of them comes first, the even ones
	// being the top field.
	Interlaced, TopFirst bool
	// Fields is how long the frame is to be shown, in halves of the frame
	// duration: 2, or 3 for some frames of film on television. In progressive
	// streams it can be 4 or 6 as well.
	Fields int
	// Damaged says that data for some of the frame was missing or damaged.
	Damaged bool
	Tag     int64 // of the call of Push

	decoder *Decoder // for Release
	source  *decoded
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}

// Decode decodes a packet as Push does, and waits for all frames that can be
// shown after it. That isn't always the frame of the packet: B pictures are
// shown before the frame that they follow in the stream.
//
// Corrupt or hostile data gives an error, never a panic.
func (d *Decoder) Decode(data []byte) ([]*Frame, error) {
	return d.ready(true, d.decode(data, 0))
}

// Push decodes a packet: one frame, or one field, with the headers before it.
// Headers may also come in a packet of their own, such as those that a
// container keeps for the track.
//
// Push doesn't wait for the frame. While that is still in work, on other
// goroutines, it returns those of earlier calls that are ready, in the order
// they are shown. Call Drain at the end.
//
// The Tag of the frames is the tag of the call they came with, such as a time
// stamp. Release them when they were shown.
//
// The stream has to start with a key frame. After it, B pictures that need
// frames from before the start are left out without an error. Frames of this
// and earlier calls may come with an error. After it the decoder can go on with
// the next key frame.
func (d *Decoder) Push(data []byte, tag int64) ([]*Frame, error) {
	return d.ready(false, d.decode(data, tag))
}

// Drain waits for the frames that are left and returns them.
func (d *Decoder) Drain() ([]*Frame, error) {
	d.launch()
	d.show()
	return d.ready(true, nil)
}

// asError returns what decoding failed with as an error. Other panics than
// those of the runtime go on.
func asError(failure any) error {
	switch e := failure.(type) {
	case runtime.Error:
		return fmt.Errorf("mpeg2: internal error: %v", e)
	case error:
		return e
	}
	panic(failure)
}

// threads is the number of goroutines to decode a frame with.
func (d *Decoder) threads(w, h int) int {
	n := d.Threads
	if n <= 0 {
		n = min(runtime.GOMAXPROCS(0), 16)
	}
	// Starting them would take longer than such a small frame.
	if w*h <= 128*128 {
		n = 1
	}
	return n
}

func (d *Decoder) checkSize(w, h int) error {
	limit := int64(d.MaxPixels)
	if limit == 0 {
		limit = DefaultMaxPixels
	}
	pixels := int64(w) * int64(h)
	if limit > 0 && pixels > limit || pixels*4 != int64(int(pixels*4)) {
		return fmt.Errorf("%w: %dx%d", ErrTooLarge, w, h)
	}
	return nil
}
