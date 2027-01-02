// Package mjpeg decodes Motion JPEG video in pure Go: each packet is a JPEG
// image of its own. Cameras and webcams write it, and capture cards did, into
// AVI, QuickTime and Matroska files.
//
// The standard library's image/jpeg decodes such an image too. This package is
// for many of them, one after the other: it works on several at once, uses
// AVX2 or NEON where there is one, uses the memory of a frame again after
// Release, and knows what is special about video:
//
//   - images without Huffman tables, which are the usual ones then;
//   - interlaced video, whose packets have an image for each of the two
//     fields. They become one frame, and Frame.Interlaced is set;
//   - QuickTime's format A, and format B, which has no markers;
//   - chroma planes of 4:4:4, 4:2:2, 4:2:0 and 4:4:0, gray, and RGB. 4:1:1
//     becomes 4:2:2, with every sample of chroma twice.
//
// It takes the sequential images of 8 bits that all of these have. Progressive
// ones are left to image/jpeg. Arithmetic coding, lossless JPEG, samples of 12
// bits and CMYK give ErrUnsupported.
//
//	var d mjpeg.Decoder
//	for _, p := range packets {
//		frames, err := d.Push(p.Data, p.PTS)
//		...
//		for _, f := range frames {
//			// show f.Planes at the time f.Tag; then f.Release()
//		}
//	}
//	frames, err := d.Drain() // the last frames
//
// Packets come from a demuxer such as those of radlib/media. To play video
// use radlib/video/decode.
//
// # Damage
//
// An image that ends too early or has errors is decoded as far as it goes, and
// from the next restart marker on, if it has any. What is missing is gray, and
// Frame.Damaged is set. A missing field is made of the other. Errors are for
// packets that give no frame at all.
//
// # Exactness
//
// The standard leaves the rounding of the inverse transform open, within
// limits. Frames are the same, bit for bit, as those of FFmpeg with
// -idct simple.
//
// # Speed
//
// One core of a 2.1 GHz Xeon decodes about 160 frames of 1920x1080 in a second,
// four of them about 450, in 4:2:2 at 56 Mbit/s for 30 frames. The build tag
// purego leaves out the vector code.
//
// # Patents
//
// The JPEG standard is of 1992 and QuickTime's formats are of the 1990s, so
// patents on them have run out. The best known, US 4,698,672, ended in 2006.
// That is what we could find, not legal advice.
//
// # Status
//
// Experimental: new in 1.5.
package mjpeg

import (
	"errors"
	"fmt"
	"runtime"
	"sync"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
)

var (
	// ErrInvalid is wrapped by the errors for data that isn't valid Motion
	// JPEG.
	ErrInvalid = errors.New("mjpeg: invalid data")
	// ErrUnsupported is wrapped by the errors for images this package doesn't
	// decode. It matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("mjpeg: unsupported feature")
	// ErrTooLarge is wrapped by the errors for frames over
	// Decoder.MaxPixels.
	ErrTooLarge = errors.New("mjpeg: frame exceeds the pixel limit")
)

// DefaultMaxPixels bounds the area of a frame when Decoder.MaxPixels is zero:
// 8192x8192, as a few bytes can ask for a frame of any size.
const DefaultMaxPixels = 1 << 26

// Decoder decodes a Motion JPEG stream. The zero value is ready to use.
// A Decoder is for one goroutine at a time, though it starts others itself.
type Decoder struct {
	// MaxPixels bounds the area of a frame; a larger frame gives an error
	// wrapping ErrTooLarge. Zero means DefaultMaxPixels, a negative value no
	// limit, for trusted input only.
	MaxPixels int
	// Threads is how many goroutines decode. Zero means as many as there are
	// processors, up to 16 and fewer for frames beyond 4K; one starts none. The
	// frames are the same with any number.
	Threads int
	// Height is the height of the video as the file says it. It tells images
	// that are fields, with half of the height, from whole frames. Zero means
	// that it isn't known: then only images that say so are fields.
	Height int
	// FieldOrder is the second byte of a QuickTime file's fiel box, for
	// interlaced video whose images don't say which field they are: 1 if the
	// top field comes first in the packet and in time, 6 if the bottom field
	// does, 9 if the top field comes first in the packet but is the later one,
	// and 14 if the bottom field does and is. Zero means 1.
	FieldOrder int

	tables  tables
	outputs []*job // in their order; some may still be in work

	mu      sync.Mutex // guards what follows, and job.done
	keep    int        // how many pictures to keep for later frames
	changed sync.Cond  // a job is done
	running int
	free    []*job
	frames  []*picture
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
	// Gray says that there is only the first plane.
	Gray bool
	// RGB says that the planes are green, blue and red, not Y, Cb and Cr.
	RGB bool
	// Planes are rows of Strides bytes.
	Planes  [3][]byte
	Strides [3]int
	// Color is what JPEG images have: the matrix of BT.601, and mostly the full
	// range of numbers.
	Color media.ColorInfo
	// Interlaced says that even and odd rows were recorded one after the other,
	// and TopFirst that the first row is of the earlier field.
	Interlaced, TopFirst bool
	// Damaged says that some of the packet was missing or damaged.
	Damaged bool
	Tag     int64 // of the call of Push

	decoder *Decoder // for Release
	picture *picture
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrUnsupported}, args...)...)
}

// Decode decodes a packet as Push does, and waits for its frame.
//
// Corrupt or hostile data gives an error, never a panic.
func (d *Decoder) Decode(data []byte) ([]*Frame, error) {
	if err := d.push(data, 0); err != nil {
		return nil, err
	}
	return d.ready(true)
}

// Push decodes a packet, which gives one frame. data may be changed after the
// call.
//
// Push doesn't wait for the frame. While that is still in work, on another
// goroutine, it returns those of earlier calls that are ready, in their
// order. Call Drain at the end.
//
// The Tag of the frames is the tag of the call they came with, such as a time
// stamp. Release them when they were shown.
func (d *Decoder) Push(data []byte, tag int64) ([]*Frame, error) {
	if err := d.push(data, tag); err != nil {
		return nil, err
	}
	return d.ready(false)
}

// Drain waits for the frames that are left and returns them. After an error
// more may be left: call it until it returns neither.
func (d *Decoder) Drain() ([]*Frame, error) { return d.ready(true) }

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
	// Three planes of whole blocks have to fit into an int.
	pixels := int64(w) * int64(h)
	if limit > 0 && pixels > limit || pixels*4 != int64(int(pixels*4)) {
		return fmt.Errorf("%w: %dx%d", ErrTooLarge, w, h)
	}
	return nil
}
