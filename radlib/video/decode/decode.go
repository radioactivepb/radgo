// Package decode decodes video with the decoder that comes with the system:
// VideoToolbox on macOS, Media Foundation on Windows, Vulkan Video on Linux, or
// VA-API for graphics cards from before it.
// They use the graphics card's video unit where there is one, so a film costs
// next to no processor time. Where the system has none, AV1, VP9, VP8, MPEG-2,
// MPEG-1, MPEG-4 Part 2 (DivX, Xvid), Theora and Motion JPEG fall back to this
// module's own decoders (radlib/video/av1, vp9, vp8, mpeg2, mpeg4, theora and
// mjpeg), which need nothing from it.
//
// # Quick start
//
//	r, err := mp4.NewReader(file)
//	...
//	d, err := decode.Open(track, nil) // a video track of r.Tracks()
//	if err != nil { ... }
//	defer d.Close()
//	for {
//		p, err := r.ReadPacket()
//		if err != nil { break } // io.EOF at the end; then d.Drain()
//		if p.Track != track.ID { continue }
//		frames, err := d.Decode(p)
//		if err != nil { ... }
//		for _, f := range frames {
//			// show f at f.Time, see video.Frame.Draw; then f.Release()
//		}
//	}
//
// # Interlaced video
//
// H.265 can send interlaced video with one field, every second row of a frame,
// in each picture, and the system's decoders then give out pictures of half the
// height. The Decoder puts two of them together, so that such video comes out
// as frames like other interlaced video; see [video.Frame].Interlaced. These
// frames are in the processor's memory also with [Options].KeepOnCard.
//
// # Components
//
// On Linux, where no graphics card decodes H.264, a library that the user has
// installed can: OpenH264, whose maker pays the patent fees for it. Its licence
// asks an app for a switch, a line of text next to it and the licence's text, so
// Open uses it only if [Options].Allow says so; see [Component]. It is slower
// than the other decoders and not exact.
//
// # Status
//
// Experimental: new in 1.3 and not yet tried on many machines.
package decode

import (
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
)

var (
	// ErrUnsupported is wrapped by Open's error when nothing on this
	// computer decodes the track. It matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("decode: no decoder for this video")
	// ErrData is wrapped by the errors for packets that are damaged. The
	// decoder goes on; pictures may be wrong until the next key frame.
	ErrData = errors.New("decode: damaged video")
	// ErrTooLarge is wrapped by the errors for pictures larger than
	// Options.MaxPixels. The decoder goes on unless the error wraps ErrLost
	// too; later pictures may be smaller.
	ErrTooLarge = errors.New("decode: the picture is too large")
	// ErrLost is wrapped by the errors after which a decoder is of no more
	// use, as when the graphics card's driver was restarted. Open another
	// one and begin at a key frame.
	ErrLost = errors.New("decode: the decoder is lost")
	// ErrClosed is returned by a Decoder after Close.
	ErrClosed = errors.New("decode: the decoder is closed")
)

// DefaultMaxPixels is the largest area of a picture when Options.MaxPixels is
// zero: 8192 x 8192, twice what 8K has.
const DefaultMaxPixels = 1 << 26

// Options are for Open. The zero value is what a player wants.
type Options struct {
	// OnlyHardware refuses decoders that run on the processor.
	OnlyHardware bool
	// OnlySoftware uses decoders that run on the processor, for tests and
	// for graphics cards that decode wrongly.
	OnlySoftware bool
	// KeepOnCard lets frames stay on the graphics card that decoded them: their
	// Planes are empty until video.Frame.Load. It is for frames that radui draws
	// in a window on the same card, which then needs no copy through the
	// processor's memory. Whatever else reads them has to call Load first, and
	// that takes longer than without this. Decoders that can't do it give frames
	// as always.
	KeepOnCard bool
	// Allow is asked before Open uses a [Component], with its ID, and says
	// whether the app's user has it turned on. Nil allows none: an app has to
	// do what the component's licence asks of it first.
	Allow func(id string) bool
	// MaxPixels bounds the area of a picture, and so the memory that a hostile
	// file can take: a few bytes can ask for the largest picture there is.
	// Larger ones give an error that wraps ErrTooLarge. Zero means
	// DefaultMaxPixels, a negative value no limit but that of the decoders.
	MaxPixels int
}

// Info says what decodes.
type Info struct {
	Name     string // such as "VideoToolbox"
	Hardware bool   // the graphics card's video unit does the work
}

// Decoder decodes one track. Its methods are for one goroutine at a time; the
// frames that it returns can be used in any.
type Decoder struct {
	b    backend
	info Info
}

// backend is a system's decoder.
type backend interface {
	info() Info
	// decode takes one packet in decoding order and returns the frames that
	// are ready, in the order they are shown.
	decode(p media.Packet) ([]*video.Frame, error)
	// drain returns the frames that are still inside. Then the next packet
	// is a key frame.
	drain() ([]*video.Frame, error)
	// reset throws away what is inside. The next packet is a key frame.
	reset() error
	close()
}

// Open returns a decoder for a video track of a demuxer such as mp4.Reader or
// matroska.Reader. Close it when it is no longer needed.
func Open(t media.Track, o *Options) (*Decoder, error) {
	if o == nil {
		o = new(Options)
	}
	if t.Kind != media.KindVideo && t.Kind != media.KindUnknown || o.OnlyHardware && o.OnlySoftware {
		return nil, fmt.Errorf("%w: %v track %q", ErrUnsupported, t.Kind, t.Codec)
	}
	if o.MaxPixels == 0 {
		c := *o
		c.MaxPixels = DefaultMaxPixels
		o = &c
	}
	if err := o.fits(t.Width, t.Height); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	scan := newFieldScanner(t)
	if scan != nil && scan.Fields() {
		// Fields are woven into frames in the processor's memory.
		c := *o
		c.KeepOnCard = false
		o = &c
	}
	b, err := openSystem(t, *o)
	if errors.Is(err, ErrTooLarge) {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	if err != nil && !o.OnlyHardware {
		if own := openOwn(t, o.MaxPixels); own != nil {
			b, err = own, nil
		}
	}
	if err != nil && !o.OnlyHardware {
		b, err = openComponent(t, *o, err)
	}
	if err != nil {
		if !errors.Is(err, ErrUnsupported) {
			err = fmt.Errorf("%w: %w", ErrUnsupported, err)
		}
		return nil, err
	}
	b = newFields(b, scan, t.Timescale, o.MaxPixels)
	return &Decoder{b: b, info: b.info()}, nil
}

// fits returns an error for a picture larger than MaxPixels.
func (o *Options) fits(width, height int) error {
	if o.MaxPixels > 0 && width > 0 && height > o.MaxPixels/width {
		return fmt.Errorf("%w: %d x %d", ErrTooLarge, width, height)
	}
	return nil
}

// Info says what decodes.
func (d *Decoder) Info() Info { return d.info }

// Decode decodes a packet. Packets come in the order of the file, beginning
// with a key frame. It returns the frames that are ready, in the order they are
// to be shown: none at first, since a decoder works on several at once and
// some are shown later than others that follow them. The Time of a frame is
// that of its packet. The packet's Data is the caller's again when Decode
// returns.
//
// A packet with Discard set is decoded, for others that need it, but gives no
// frame. Set it on the way from a key frame to the place that a user jumps to.
//
// Frames hold memory of the decoder: Release them soon, or it has to get more.
// After an error that wraps ErrData, go on; frames may come with it.
func (d *Decoder) Decode(p media.Packet) ([]*video.Frame, error) {
	if d.b == nil {
		return nil, ErrClosed
	}
	if len(p.Data) == 0 {
		return nil, nil
	}
	return d.b.decode(p)
}

// Drain returns the frames that are left at the end of the track.
func (d *Decoder) Drain() ([]*video.Frame, error) {
	if d.b == nil {
		return nil, ErrClosed
	}
	return d.b.drain()
}

// Reset throws away the frames that are left, for a jump to another place. The
// next packet has to be a key frame.
func (d *Decoder) Reset() error {
	if d.b == nil {
		return ErrClosed
	}
	return d.b.reset()
}

// Close ends the decoder. Frames that it has returned stay as they are.
func (d *Decoder) Close() error {
	if d.b != nil {
		d.b.close()
		d.b = nil
	}
	return nil
}

var _ io.Closer = (*Decoder)(nil)
