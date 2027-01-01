// Package mpeg4 decodes MPEG-4 Part 2 video, which DivX and Xvid write: most AVI
// files of the 2000s, and MP4 files from before H.264. It is written in Go
// alone, with vector instructions on amd64 and arm64, and needs nothing from
// the system.
//
// It decodes the Simple and the Advanced Simple profile: B pictures, motion in
// quarters of a sample, global motion, both kinds of quantization, interlaced
// pictures, resynchronization markers and data partitioning. Partitions whose
// codes can be read backwards aren't supported, as no encoder is known that
// writes them. Nor is what only other profiles have: objects with a shape,
// static sprites and scalable video. Nor are the short headers of H.263, and
// DivX 3, which is another format.
//
// # Quick start
//
//	d := mpeg4.Decoder{FromAVI: len(track.CodecPrivate) == 0}
//	d.Push(track.CodecPrivate, 0) // if the container keeps the headers there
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
// # Times
//
// B pictures come after the picture that is shown after them. AVI has no times
// for that, and DivX moves them into the packet before ("packed bitstream"),
// with an empty packet in their place. So frames don't get the tag of their own
// packet: they come in the order they are shown, and each takes the smallest
// tag that is left. With times as tags that is right for all files.
//
// # Encoders with faults
//
// Early versions of DivX, Xvid and FFmpeg read the standard in their own way in
// places. Streams say who wrote them, and those are decoded as their encoder
// meant them.
//
// # Damage
//
// Where macroblocks are missing or damaged the frame shows the one before it,
// and Frame.Damaged is set. Errors are for packets that give no frame at all.
//
// # Exactness
//
// The standard leaves the rounding of the inverse transform open within
// limits. This package rounds as FFmpeg does with "-idct simple", so that its
// frames are bit for bit the same. Xvid rounds in another way; after hundreds
// of frames without a key frame that makes single samples a few steps of 255
// brighter or darker, which can hardly be seen.
//
// # Speed
//
// Each frame is decoded by one goroutine, as its macroblocks depend on each other,
// and several frames at once. On four cores of a cloud server Push gives about
// 580 frames a second of 1280x720 with quarter samples and global motion, and 170
// on one. AVX2 and NEON are used for the transform.
//
// # Status
//
// Experimental: new in 1.4.
package mpeg4

import (
	"errors"
	"fmt"
	"runtime"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
)

var (
	// ErrInvalid is wrapped by the errors for data that isn't valid MPEG-4
	// Part 2 video.
	ErrInvalid = errors.New("mpeg4: invalid data")
	// ErrUnsupported is wrapped by the errors for what other profiles than
	// Simple and Advanced Simple have. It matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("mpeg4: unsupported feature")
	// ErrTooLarge is wrapped by the errors for frames over
	// Decoder.MaxPixels.
	ErrTooLarge = errors.New("mpeg4: frame exceeds the pixel limit")
)

// DefaultMaxPixels bounds the area of a frame when Decoder.MaxPixels is zero:
// 8192x8192, which is about the largest that there can be.
const DefaultMaxPixels = 1 << 26

// Decoder decodes an MPEG-4 Part 2 stream. The zero value is ready to use.
// A Decoder is for one goroutine at a time, though it starts others itself.
type Decoder struct {
	// MaxPixels bounds the area of a frame; a larger frame gives an error
	// wrapping ErrTooLarge. Zero means DefaultMaxPixels, a negative value no
	// limit, for trusted input only.
	MaxPixels int
	// Threads is the number of frames that are decoded at once, each on a
	// goroutine. Zero means as many as there are processors, up to 16 and
	// fewer for frames beyond 4K; one starts none. The frames are the same
	// with any number.
	Threads int
	// FromAVI says that the stream is from an AVI file, or has the codec name
	// of one. The streams of DivX 4 don't say what they are; there a stream
	// that looks like those is taken for one. It is for streams without headers
	// outside the packets.
	FromAVI bool

	parser       parser
	before, last *decoded // the reference frames, the older one first
	held         *decoded // last while it waits to be shown
	reordered    bool     // there are B pictures, whatever the header says
	broken       int      // see start
	owed         int      // pictures that came in a packet with others
	tags         []int64  // that no frame has yet, the smallest first
	timeBefore   int64    // of before, in ticks
	timeLast     int64
	frameTicks   int64 // between two frames, for fields; 0 is unknown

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
	// Planes are Y, U and V: rows of Strides bytes. U and V have half the
	// columns and half the rows, rounded up. They are only to be read: the
	// decoder predicts later frames from them.
	Planes  [3][]byte
	Strides [3]int
	// Color is what the stream says of its colors. Zeros are unknown.
	Color media.ColorInfo
	// Interlaced says that the even and the odd rows are two pictures from
	// different times. TopFirst says which of them comes first, the even ones
	// being the top field.
	Interlaced, TopFirst bool
	// Key says that the frame needs no other.
	Key bool
	// Damaged says that data for some of the frame was missing or damaged.
	Damaged bool
	Tag     int64 // of a call of Push, see the package's notes on times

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
	if err := d.decode(data, 0); err != nil {
		return nil, err
	}
	return d.ready(true)
}

// Push decodes a packet: one picture with the headers before it, or several.
// Headers may also come in a packet of their own, such as those that a
// container keeps for the track.
//
// Push doesn't wait for the frame. While that is still in work, on other
// goroutines, it returns those of earlier calls that are ready, in the order
// they are shown. Call Drain at the end.
//
// The tag is the time of the packet, or a number that grows with it; each
// frame gets one of them, as the package's notes say. Release the frames when
// they were shown.
//
// The stream has to start with a key frame. After it, B pictures that need
// frames from before the start are left out without an error. After an error
// the decoder can go on with the next key frame.
func (d *Decoder) Push(data []byte, tag int64) ([]*Frame, error) {
	if err := d.decode(data, tag); err != nil {
		return nil, err
	}
	return d.ready(false)
}

// Drain waits for the frames that are left and returns them.
func (d *Decoder) Drain() ([]*Frame, error) {
	d.show()
	return d.ready(true)
}

// asError returns what decoding failed with as an error. Other panics than
// those of the runtime go on.
func asError(failure any) error {
	switch e := failure.(type) {
	case runtime.Error:
		return fmt.Errorf("mpeg4: internal error: %v", e)
	case error:
		return e
	}
	panic(failure)
}

// maxAtOnce bounds the samples of luma of the frames that are in work at once.
// A frame can take a few bytes of the stream and 100 MB of memory.
const maxAtOnce = 1 << 27

// threads is the number of frames of a size to decode at once.
func (d *Decoder) threads(w, h int) int {
	if d.Threads > 0 {
		return d.Threads
	}
	return max(1, min(runtime.GOMAXPROCS(0), 16, maxAtOnce/(w*h)))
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
