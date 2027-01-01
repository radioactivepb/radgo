// Package vp8 decodes VP8 video, as in older WebM files and video calls. It is
// written in Go alone, with vector instructions on amd64 and arm64, and needs
// nothing from the system.
//
// Its frames are bit for bit those of libvpx, the reference decoder.
//
// # Quick start
//
//	var d vp8.Decoder
//	for each packet of the track {
//		frames, err := d.Push(packet.Data, packet.PTS)
//		if err != nil { ... } // go on with the next key frame
//		for _, f := range frames {
//			// show f.Planes at the time f.Tag; then f.Release()
//		}
//	}
//	frames, err := d.Drain()
//
// Packets come from a demuxer such as radlib/media/matroska (WebM). To play
// video use radlib/video/decode, which prefers the decoder of the graphics
// card and comes back to this package without one. For lossy WebP pictures,
// which are key frames of VP8, there is radlib/image/webp.
//
// # Speed
//
// The decoder uses all processors, and AVX2 or NEON where there is one. On
// four cores of a 2.1 GHz server Push gives 220 to 255 frames a second of
// 1920x1080 at 5 to 9 Mbit/s. The build tag purego leaves out the vector code.
//
// # Status
//
// Experimental: new in 1.3.
package vp8

import (
	"errors"
	"fmt"
	"runtime"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
)

var (
	// ErrInvalid is wrapped by the errors for data that isn't valid VP8.
	ErrInvalid = errors.New("vp8: invalid data")
	// ErrUnsupported is wrapped by the errors for streams of a later
	// version of VP8. It matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("vp8: unsupported feature")
	// ErrTooLarge is wrapped by the errors for frames over
	// Decoder.MaxPixels.
	ErrTooLarge = errors.New("vp8: frame exceeds the pixel limit")
)

// DefaultMaxPixels bounds the area of a frame when Decoder.MaxPixels is zero:
// 8192x8192, as a few bytes can ask for a frame of any size.
const DefaultMaxPixels = 1 << 26

// Decoder decodes a VP8 stream. The zero value is ready to use. A Decoder is
// for one goroutine at a time, though it starts others itself.
type Decoder struct {
	// MaxPixels bounds the area of a frame; a larger frame gives an error
	// wrapping ErrTooLarge. Zero means DefaultMaxPixels, a negative value no
	// limit, for trusted input only.
	MaxPixels int
	// Threads is the number of goroutines that decode a frame. Zero means as
	// many as there are processors, up to 16; one starts none. The frames
	// are the same with any number.
	Threads int

	stream stream
	refs   [4]*decoded // from lastFrame on

	pools   pools
	work    []<-chan struct{} // frames and outputs that may still be in work
	frames  []*decoded        // since the last call returned
	outputs []*output
}

// Frame is a decoded frame.
type Frame struct {
	Width, Height int
	// RenderWidth and RenderHeight are the size that the stream asks to show
	// the frame in.
	RenderWidth, RenderHeight int
	// Planes are Y, U and V: rows of Strides bytes. U and V have half the
	// columns and half the rows, rounded up.
	Planes  [3][]byte
	Strides [3]int
	Color   media.ColorInfo // always BT.601 in limited range
	Tag     int64           // of the call of Push

	decoder *Decoder // for Release
	mem     []byte
}

// decodeError carries an error out of the goroutines of a frame.
type decodeError struct{ err error }

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}

// Decode decodes a packet, which is one frame, and returns that frame unless
// it is one that is not to be shown.
//
// Corrupt or hostile data gives an error, never a panic.
func (d *Decoder) Decode(data []byte) ([]*Frame, error) {
	err := d.decode(data, 0)
	if e := d.settle(); e != nil && err == nil {
		err = asError(e)
	}
	var frames []*Frame
	for err == nil && len(d.outputs) > 0 {
		var f []*Frame
		f, err = d.ready(true)
		frames = append(frames, f...)
	}
	clear(d.outputs)
	d.outputs = d.outputs[:0]
	if err != nil {
		return nil, err
	}
	return frames, nil
}

// Push decodes a packet as Decode does, but for playback: it doesn't wait for
// its frame. While that is still in work, on other goroutines, it returns
// those of earlier calls that are ready, in the order they are shown. Call
// Drain at the end.
//
// The Tag of the frames is the tag of the call they came with, such as a time
// stamp. Release them when they were shown.
//
// An error may be about data of an earlier call. The decoder can go on after
// it with the next key frame.
func (d *Decoder) Push(data []byte, tag int64) ([]*Frame, error) {
	err := d.decode(data, tag)
	clear(d.frames)
	d.frames = d.frames[:0]
	if err != nil {
		return nil, err
	}
	return d.ready(false)
}

// Drain waits for the frames that are still in work and returns them. After
// an error the next call returns those that follow.
func (d *Decoder) Drain() ([]*Frame, error) { return d.ready(true) }

// decode decodes a packet. Its frame may still be in work then.
func (d *Decoder) decode(data []byte, tag int64) (err error) {
	f := take(&d.pools, &d.pools.frames)
	h := &f.hdr
	// The coefficients are read after the call, when the caller may use its
	// memory again.
	f.packet = append(f.packet[:0], data...)
	first, rest, err := d.readTag(f.packet, h)
	if err == nil {
		err = d.stream.readHeader(first, rest, h)
	}
	if err != nil {
		give(&d.pools, &d.pools.frames, f)
		// What it would have changed is not known.
		for i := range d.refs {
			d.setRef(i, nil)
		}
		return err
	}
	for i := lastFrame; i <= altrefFrame && !h.key; i++ {
		if d.refs[i] == nil {
			give(&d.pools, &d.pools.frames, f)
			return invalid("no key frame before this frame")
		}
	}
	d.startFrame(f)
	result, refresh, show := f.result, h.refresh, h.show
	copyGolden, copyAltref := h.copyGolden, h.copyAltref
	d.frames = append(d.frames, result)
	f.findReferences()
	f.readModes(d.stream.segmentMap)
	f.decode() // f may be used for another frame from here on
	d.working(result.done)

	// The copies come first, that to the altref frame before the other.
	switch copyAltref {
	case 1:
		d.setRef(altrefFrame, d.refs[lastFrame])
	case 2:
		d.setRef(altrefFrame, d.refs[goldenFrame])
	}
	switch copyGolden {
	case 1:
		d.setRef(goldenFrame, d.refs[lastFrame])
	case 2:
		d.setRef(goldenFrame, d.refs[altrefFrame])
	}
	for i, yes := range refresh {
		if yes {
			d.setRef(i, result)
		}
	}
	if show {
		d.output(result, tag)
	}
	d.release(result)
	return nil
}

// asError returns what decoding failed with as an error. Other panics than
// those of the decoder and of the runtime go on.
func asError(failure any) error {
	switch e := failure.(type) {
	case decodeError:
		return e.err
	case runtime.Error:
		return fmt.Errorf("vp8: internal error: %v", e)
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
	// Planes of 16 bits with their borders.
	padded := (int64(w) + 64) * (int64(h) + 64) * 3
	if limit > 0 && pixels > limit || padded != int64(int(padded)) {
		return fmt.Errorf("%w: %dx%d", ErrTooLarge, w, h)
	}
	return nil
}
