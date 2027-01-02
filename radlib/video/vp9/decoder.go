// Package vp9 decodes VP9 video: all four profiles, with 8, 10 and 12 bits
// and every kind of chroma subsampling. It is written in Go alone, with
// vector instructions on amd64 and arm64, and needs nothing from the system.
//
// Its frames are bit for bit those of libvpx, the reference decoder.
//
// # Quick start
//
//	var d vp9.Decoder
//	for each packet of the track {
//		frames, err := d.Push(packet.Data, packet.PTS)
//		if err != nil { ... } // go on with the next key frame
//		for _, f := range frames {
//			// show f.Planes at the time f.Tag; then f.Release()
//		}
//	}
//	frames, err := d.Drain()
//
// Packets come from a demuxer such as radlib/media/matroska (WebM) or
// radlib/media/mp4. To play video use radlib/video/decode, which prefers the
// decoder of the graphics card and comes back to this package without one.
//
// # Speed
//
// The decoder uses all processors, and AVX2 or NEON where there is one. On
// four cores of a 2.1 GHz server Push gives 200 to 290 frames a second of
// 1920x1080 at 5 to 9 Mbit/s. The build tag purego leaves out the vector code.
//
// # Status
//
// Experimental: new in 1.3.
package vp9

import (
	"errors"
	"fmt"
	"runtime"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
	hdr "git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

var (
	// ErrInvalid is wrapped by the errors for data that isn't valid VP9.
	ErrInvalid = errors.New("vp9: invalid data")
	// ErrUnsupported is wrapped by the errors for streams of a later
	// version of VP9. It matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("vp9: unsupported feature")
	// ErrTooLarge is wrapped by the errors for frames over
	// Decoder.MaxPixels.
	ErrTooLarge = errors.New("vp9: frame exceeds the pixel limit")
)

// DefaultMaxPixels bounds the area of a frame when Decoder.MaxPixels is zero:
// 8192x8192, as a few bytes can ask for a frame of any size.
const DefaultMaxPixels = 1 << 26

// Decoder decodes a VP9 stream. The zero value is ready to use. A Decoder is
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

	headers  hdr.Decoder
	refs     [8]*decoded
	contexts [4]probTables
	counts   counters
	// What the frame before left.
	prevModes  *modes
	segMap     []uint8 // PrevSegmentIds
	spareMap   []uint8
	lastSize   [2]int
	lastWasKey bool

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
	BitDepth                  int // 8, 10 or 12
	// SubsamplingX and SubsamplingY are 1 if the second and third plane have
	// half the columns and half the rows.
	SubsamplingX, SubsamplingY int
	// Planes are Y, U and V, or G, B and R if the color space is sRGB: rows
	// of Strides bytes. Samples of more than 8 bits take two bytes, the low
	// one first.
	Planes  [3][]byte
	Strides [3]int
	// Color is what the stream says of its colors. Zeros are unknown.
	Color media.ColorInfo
	Tag   int64 // of the call of Push

	decoder *Decoder // for Release
	mem     []uint16
}

// decodeError carries an error out of the deeply nested tile decoder.
type decodeError struct{ err error }

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}

func (f *frame) failf(format string, args ...any) {
	panic(decodeError{invalid(format, args...)})
}

// Decode decodes a packet and returns the frame that it shows, if any. Of a
// packet that shows several, the spatial layers of a scalable stream, that is
// the last one, as with libvpx.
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
// its frames. While they are still in work, on other goroutines, it returns
// those of earlier calls that are ready, in the order they are shown. Call
// Drain at the end.
//
// The Tag of the frames is the tag of the call they came with, such as a time
// stamp. Release them when they were shown.
//
// An error may be about data of an earlier call, and frames may come with it.
// The decoder can go on after it with the next key frame.
func (d *Decoder) Push(data []byte, tag int64) ([]*Frame, error) {
	err := d.decode(data, tag)
	clear(d.frames)
	d.frames = d.frames[:0]
	frames, earlier := d.ready(false)
	if err == nil {
		err = earlier
	}
	return frames, err
}

// Drain waits for the frames that are still in work and returns them, with the
// first error if some failed.
func (d *Decoder) Drain() ([]*Frame, error) { return d.ready(true) }

// decode decodes a packet. Its frames may still be in work then.
func (d *Decoder) decode(data []byte, tag int64) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(runtime.Error); ok && codec.DebugPanics {
				panic(r)
			}
			err = asError(r)
		}
	}()
	pictures, damage := d.headers.Decode(data) // of the frame after them
	last := len(pictures) - 1                  // the last one to show
	for last > 0 && !pictures[last].Show {
		last--
	}
	for i := range pictures {
		p := &pictures[i]
		h := &p.Header
		var f *decoded
		if h.ShowExistingFrame {
			f = d.refs[h.FrameToShowMapIdx]
		} else {
			f, err = d.decodeFrame(data, p)
			for i := range d.refs {
				if h.RefreshFrameFlags>>i&1 != 0 {
					d.setRef(i, f)
				}
			}
			if err != nil {
				return err
			}
		}
		if p.Show && i == last {
			if f == nil {
				err = invalid("a frame to show could not be decoded")
			} else {
				d.output(f, p, tag)
			}
		}
		if f != nil && !h.ShowExistingFrame {
			d.release(f)
		}
		if err != nil {
			return err
		}
	}
	return headerError(damage)
}

// headerError makes an error of the header parser one of this package.
func headerError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, hdr.ErrUnsupported):
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	return fmt.Errorf("%w: %v", ErrInvalid, err)
}

// asError returns what decoding failed with as an error. Other panics than
// those of the decoder and of the runtime go on.
func asError(failure any) error {
	switch e := failure.(type) {
	case decodeError:
		return e.err
	case runtime.Error:
		return fmt.Errorf("vp9: internal error: %v", e)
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

func (d *Decoder) checkSize(h *hdr.Header) error {
	limit := int64(d.MaxPixels)
	if limit == 0 {
		limit = DefaultMaxPixels
	}
	pixels := int64(h.Width) * int64(h.Height)
	// Three planes of 16 bits, padded to 64 samples.
	padded := (int64(h.Width) + 63) * (int64(h.Height) + 63) * 6
	if limit > 0 && pixels > limit || padded != int64(int(padded)) {
		return fmt.Errorf("%w: %dx%d", ErrTooLarge, h.Width, h.Height)
	}
	return nil
}

// decodeFrame reads the frame of p and starts to rebuild it.
func (d *Decoder) decodeFrame(packet []byte, p *hdr.Picture) (result *decoded, err error) {
	h := &p.Header
	if err := d.checkSize(h); err != nil {
		d.forget()
		return nil, err
	}
	intra := h.FrameType == hdr.KeyFrame || h.IntraOnly
	if intra || h.ErrorResilientMode {
		d.resetContexts(h)
	}
	if size := [2]int{(h.Width + 7) >> 3, (h.Height + 7) >> 3}; size != d.lastSize || intra || h.ErrorResilientMode {
		n := size[0] * size[1]
		d.segMap, d.spareMap = sized(d.segMap, n), sized(d.spareMap, n)
		d.lastSize = size
	}

	f := d.startFrame(h)
	result = f.result
	defer func() {
		if r := recover(); r != nil {
			f.drop(r)
			d.release(result)
			result = nil
			d.forget()
			if _, ok := r.(runtime.Error); ok && codec.DebugPanics {
				panic(r)
			}
			err = asError(r)
		}
	}()
	d.frames = append(d.frames, result)
	f.findReferences()
	if h.UsePrevFrameMVs && d.prevModes != nil && len(d.prevModes.mis) == len(f.mis) {
		f.prevModes = d.prevModes.mis
	}
	f.prevSegMap, f.segMap = d.segMap, d.spareMap
	probs := d.contexts[h.FrameContextIdx&3]
	if f.comp, err = readCompressedHeader(packet[p.CompressedHeaderOffset:p.TilesOffset], h, &probs); err != nil {
		panic(decodeError{err})
	}
	d.counts = counters{}
	f.decodeTiles(packet, p, &probs, &d.counts)

	// The frame is read. What it leaves for the next one:
	d.keepModes(f.modes)
	if h.Segmentation.Enabled && h.Segmentation.UpdateMap {
		d.segMap, d.spareMap = d.spareMap, d.segMap
	}
	if !h.ErrorResilientMode && !h.FrameParallelDecodingMode {
		d.adapt(h, &probs, f.comp.txMode, intra)
	}
	if h.RefreshFrameContext {
		d.contexts[h.FrameContextIdx&3] = probs
	}
	d.lastWasKey = h.FrameType == hdr.KeyFrame

	if f.started {
		close(f.queue)
	} else {
		f.finish()
		f.end()
	}
	d.working(result.done)
	return result, nil
}

// forget drops what a frame that could not be decoded would have left.
func (d *Decoder) forget() { d.keepModes(nil) }

func (d *Decoder) keepModes(m *modes) {
	if m != nil {
		d.retainModes(m)
	}
	if d.prevModes != nil {
		d.releaseModes(d.prevModes)
	}
	d.prevModes = m
}

// resetContexts is the part of setup_past_independence and reset_frame_context
// that is about probabilities.
func (d *Decoder) resetContexts(h *hdr.Header) {
	switch {
	case h.FrameType == hdr.KeyFrame || h.ErrorResilientMode || h.ResetFrameContext == 3:
		for i := range d.contexts {
			d.contexts[i] = defaultProbs
		}
	case h.ResetFrameContext == 2:
		d.contexts[h.CodedFrameContextIdx&3] = defaultProbs
	}
}

// adapt is the adaptation of the probabilities to what was counted (8.4).
func (d *Decoder) adapt(h *hdr.Header, probs *probTables, txMode int, intra bool) {
	next := d.contexts[h.FrameContextIdx&3]
	factor := uint32(112)
	if !intra && d.lastWasKey {
		factor = 128
	}
	next.adaptCoefs(&d.counts, factor)
	if intra {
		probs.coef = next.coef
		return
	}
	next.adaptModes(&d.counts, h, txMode)
	*probs = next
}
