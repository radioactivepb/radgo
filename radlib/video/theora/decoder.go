// Package theora decodes Theora video, the free format of Xiph.Org that came
// before VP8: .ogv files, and Theora tracks of Matroska files. It is written in
// Go alone, with vector instructions on amd64 and arm64, and needs nothing from
// the system.
//
// It follows the Theora specification and decodes all of it: every pixel
// format (4:2:0, 4:2:2 and 4:4:4), any quantization matrices and Huffman
// codes, several quality levels in a frame, and frames that are cropped.
//
// # Quick start
//
//	var d theora.Decoder
//	err := d.SetHeaders(track.CodecPrivate) // of an Ogg or Matroska track
//	for each packet of the track {
//		frames, err := d.Push(packet.Data, packet.PTS)
//		if err != nil { ... } // go on with the next packet
//		for _, f := range frames {
//			// show f.Planes at the time f.Tag; then f.Release()
//		}
//	}
//	frames, err := d.Drain()
//
// Packets come from a demuxer such as those of radlib/media. To play video
// use radlib/video/decode.
//
// # Damage
//
// A packet that ends too early, or whose lists of blocks don't fit the frame,
// is decoded as far as it goes, and Frame.Damaged is set. Errors are for
// packets that give no frame at all.
//
// # Speed
//
// The decoder works on several frames at once, and on the three planes of each.
// It uses AVX2 or NEON where there is one; the build tag purego leaves that
// out. One core of a 2.1 GHz Xeon decodes 170 frames of 1920x1080 in a second,
// four of them 620, at 12 Mbit/s.
//
// # Exactness
//
// The specification leaves nothing open: all decoders give the same samples.
//
// # Patents
//
// Theora began in 2001 as VP3, when On2 Technologies gave that format's code
// away and promised not to assert its patents against those who use it and
// what they make of it (the text is in the LICENSE file of Xiph.Org's
// libtheora). The format was fixed in 2004; patents from before VP3 have run
// out since. This is not legal advice.
//
// # Status
//
// Experimental: new in 1.5.
package theora

import (
	"errors"
	"fmt"
	"runtime"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

var (
	// ErrInvalid is wrapped by the errors for data that isn't valid Theora.
	ErrInvalid = errors.New("theora: invalid data")
	// ErrUnsupported is wrapped by the errors for streams of another version
	// of the format. It matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("theora: unsupported feature")
	// ErrTooLarge is wrapped by the errors for frames over
	// Decoder.MaxPixels.
	ErrTooLarge = errors.New("theora: frame exceeds the pixel limit")
)

// DefaultMaxPixels bounds the area of a frame when Decoder.MaxPixels is zero:
// 8192x8192, as a few bytes can ask for a frame of any size.
const DefaultMaxPixels = 1 << 26

// Decoder decodes a Theora stream. The zero value is ready to use.
// A Decoder is for one goroutine at a time, though it starts others itself.
type Decoder struct {
	// MaxPixels bounds the area of a frame; a larger frame gives an error
	// wrapping ErrTooLarge. Zero means DefaultMaxPixels, a negative value no
	// limit, for trusted input only.
	MaxPixels int
	// Threads is how many goroutines decode. Zero means as many as there are
	// processors, up to 16, with fewer frames in work at once beyond 4K; one
	// starts none. The frames are the same with any
	// number.
	Threads int

	info   info
	setup  *setup // nil before both headers were read
	layout *layout

	golden, last *decoded // the reference frames, nil before a key frame

	pools   pools
	work    []<-chan struct{} // frames that may still be in work
	outputs []output
}

// Frame is a decoded frame.
type Frame struct {
	Width, Height int
	// RenderWidth and RenderHeight are the size to show the frame in with
	// square pixels.
	RenderWidth, RenderHeight int
	// SubsamplingX and SubsamplingY are 1 if the second and third plane have
	// half the columns and half the rows, rounded up. Their samples are in the
	// middle between those of the first.
	SubsamplingX, SubsamplingY int
	// Planes are Y, U and V: rows of Strides bytes. They are only to be read:
	// the decoder predicts later frames from them.
	Planes  [3][]byte
	Strides [3]int
	// Color is what the stream says of its colors. Zeros are unknown.
	Color media.ColorInfo
	// Key says that the frame was decoded without others.
	Key bool
	// Damaged says that some of the packet was missing or damaged.
	Damaged bool
	Tag     int64 // of the call of Push

	decoder *Decoder // for Release
	source  *decoded
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}

// SetHeaders reads the stream's three header packets as Track.CodecPrivate has
// them: joined with Xiph lacing. Without it they have to be given to Push, one
// by one, before the first frame.
func (d *Decoder) SetHeaders(private []byte) error {
	headers, err := ogg.XiphUnlace(private)
	if err != nil || len(headers) < 3 {
		return invalid("not three headers")
	}
	for _, h := range headers {
		if err := d.decode(h, 0); err != nil {
			return err
		}
	}
	if d.setup == nil {
		return invalid("a header is missing")
	}
	return nil
}

// Decode decodes a packet as Push does, and waits for its frame.
//
// Corrupt or hostile data gives an error, never a panic.
func (d *Decoder) Decode(data []byte) ([]*Frame, error) {
	if err := d.decode(data, 0); err != nil {
		return nil, err
	}
	return d.ready(true)
}

// Push decodes a packet. Each gives one frame, but header packets give none. An
// empty packet repeats the frame before it. data may be changed after the call.
//
// Push doesn't wait for the frame. While that is still in work, on other
// goroutines, it returns those of earlier calls that are ready, in their
// order. Call Drain at the end.
//
// The Tag of the frames is the tag of the call they came with, such as a time
// stamp. Release them when they were shown.
//
// The stream has to start with a key frame.
func (d *Decoder) Push(data []byte, tag int64) ([]*Frame, error) {
	if err := d.decode(data, tag); err != nil {
		return nil, err
	}
	return d.ready(false)
}

// Drain waits for the frames that are left and returns them.
func (d *Decoder) Drain() ([]*Frame, error) { return d.ready(true) }

// asError returns what decoding failed with as an error. Other panics than
// those of the runtime go on.
func asError(failure any) error {
	switch e := failure.(type) {
	case runtime.Error:
		return fmt.Errorf("theora: internal error: %v", e)
	case error:
		return e
	}
	panic(failure)
}

// threads is the number of goroutines to decode with.
func (d *Decoder) threads() int {
	n := d.Threads
	if n <= 0 {
		n = min(runtime.GOMAXPROCS(0), 16)
	}
	// Starting them would take longer than such a small frame.
	if d.info.codedWidth*d.info.codedHeight <= 128*128 {
		n = 1
	}
	return n
}

func (d *Decoder) checkSize(w, h int) error {
	limit := int64(d.MaxPixels)
	if limit == 0 {
		limit = DefaultMaxPixels
	}
	// Tables take up to a byte for each sample, and the numbers of blocks
	// have to fit into 32 bits.
	pixels := int64(w) * int64(h)
	if limit > 0 && pixels > limit || pixels*4 != int64(int(pixels*4)) || pixels >= 1<<36 {
		return fmt.Errorf("%w: %dx%d", ErrTooLarge, w, h)
	}
	return nil
}
