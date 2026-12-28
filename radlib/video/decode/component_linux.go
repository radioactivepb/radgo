//go:build linux && (amd64 || arm64)

package decode

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
	"git.radon.win/radon/radgo/radlib/video/internal/openh264"
)

// All that knows of OpenH264 is this file and package openh264. For a decoder
// of our own, return nil here and delete the rest.
func components() []Component {
	return []Component{{
		ID:      "openh264",
		Name:    "OpenH264",
		Codecs:  []string{media.CodecH264},
		Credit:  openh264.Credit,
		License: openh264.License,
		check: func() error {
			d, err := openh264.Open(openh264.Options{})
			if err != nil {
				return openH264Error(err)
			}
			d.Close()
			return nil
		},
		open: openOpenH264,
	}}
}

// openH264 is package openh264 as a backend. Package h264 reads the headers: it
// knows in what order pictures are shown, which the library only guesses, and
// keeps damaged ones away from it.
type openH264 struct {
	d      *openh264.Decoder
	opts   Options
	heads  *h264.Decoder
	track  media.Track
	params *h264.Params // the library has them
	sps    *h264.SPS    // of the last picture
	packet map[uint64]waiting
	show   []h264.Output // frames whose turn it is, in their order
	buf    []byte
}

// waiting is a frame that hasn't been shown.
type waiting struct {
	pkt media.Packet // without Data
	sps *h264.SPS
	pic *video.Frame // nil until the library gives it out
}

// maxBehind is how many frames can wait for one that the library hasn't given
// out. It holds 16 at most, so after more the frame isn't coming.
const maxBehind = 17

func openOpenH264(t media.Track, opts Options) (backend, error) {
	h, err := h264.New(t.CodecPrivate)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	for _, s := range h.Params().SPS {
		if err := openH264Takes(s, &opts); err != nil {
			return nil, err
		}
	}
	d, err := openh264.Open(openh264.Options{})
	if err != nil {
		return nil, openH264Error(err)
	}
	return &openH264{d: d, opts: opts, heads: h, track: t, packet: map[uint64]waiting{}}, nil
}

// openH264Takes says whether the library decodes a stream.
func openH264Takes(s *h264.SPS, opts *Options) error {
	what := ""
	w, h := s.CodedSize()
	if err := opts.fits(w, h); err != nil {
		return err
	}
	switch {
	case !s.FrameMbsOnly:
		what = "interlaced video"
	case s.BitDepthLuma > 8 || s.BitDepthChroma > 8:
		what = "more than 8 bits"
	case s.ChromaFormatIdc != 1:
		what = "4:2:2, 4:4:4 and gray"
	case w*h > 36864*256: // level 5.2, its highest
		what = fmt.Sprintf("pictures of %d x %d", w, h)
	default:
		return nil
	}
	return fmt.Errorf("%w: OpenH264 doesn't decode %s", ErrUnsupported, what)
}

// openH264Error makes an error of package openh264 one of this package's.
func openH264Error(err error) error {
	switch {
	case errors.Is(err, openh264.ErrData):
		return fmt.Errorf("%w: %w", ErrData, err)
	case errors.Is(err, openh264.ErrLost):
		return fmt.Errorf("%w: %w", ErrLost, err)
	case errors.Is(err, openh264.ErrMissing):
		return fmt.Errorf("%w: %w. On Fedora: sudo dnf install openh264", ErrUnsupported, err)
	}
	return fmt.Errorf("%w: %w", ErrUnsupported, err)
}

func (o *openH264) info() Info { return Info{Name: "OpenH264 " + o.d.Version()} }

func (o *openH264) decode(p media.Packet) ([]*video.Frame, error) {
	pics, show, err := o.heads.Decode(p.Data)
	if err != nil {
		kind := ErrData
		if errors.Is(err, h264.ErrUnsupported) {
			kind = ErrLost
		}
		err = fmt.Errorf("%w: %w", kind, err)
	}
	p.Data = nil
	for i := range pics {
		pic := &pics[i]
		if e := openH264Takes(pic.SPS, &o.opts); e != nil {
			return nil, fmt.Errorf("%w: %w", ErrLost, e)
		}
		if pic.SPS != o.sps && o.sps != nil && pic.Header.IDR {
			// The library forgets what it holds if the size changes.
			left, e := o.d.Drain()
			for _, p := range left {
				o.arrived(p)
			}
			if e != nil {
				return nil, openH264Error(e)
			}
			o.params = nil
		}
		o.sps = pic.SPS
		o.buf = o.buf[:0]
		if pic.Params != o.params {
			o.params = pic.Params
			o.units(pic.Params.Units)
		}
		o.units(pic.Slices)
		o.packet[pic.Frame] = waiting{pkt: p, sps: pic.SPS}
		got, e := o.d.Push(o.buf, int64(pic.Frame))
		o.arrived(got)
		if e != nil && err == nil {
			err = openH264Error(e)
		}
	}
	o.show = append(o.show, show...)
	return o.ready(false), err
}

// units appends NAL units to buf, each with a start code.
func (o *openH264) units(units [][]byte) {
	for _, u := range units {
		o.buf = append(append(o.buf, 0, 0, 0, 1), u...)
	}
}

func (o *openH264) arrived(p *openh264.Picture) {
	if p == nil {
		return
	}
	w, ok := o.packet[uint64(p.Tag)]
	if !ok || w.pic != nil {
		p.Frame.Release()
		return
	}
	w.pic = p.Frame
	o.packet[uint64(p.Tag)] = w
}

// ready returns the frames whose turn it is, as far as they are there. At the
// end of a stream, all that are missing are given up.
func (o *openH264) ready(end bool) []*video.Frame {
	var out []*video.Frame
	for len(o.show) > 0 {
		s := o.show[0]
		w, ok := o.packet[s.Frame]
		if ok && w.pic == nil && !end && len(o.show) <= maxBehind {
			break
		}
		o.show = o.show[1:]
		delete(o.packet, s.Frame)
		switch {
		case w.pic == nil:
		case s.Hidden || w.pkt.Discard:
			w.pic.Release()
		default:
			o.describe(w)
			out = append(out, w.pic)
		}
	}
	return out
}

// describe fills in what the headers and the container say of a frame.
func (o *openH264) describe(w waiting) {
	f, c := w.pic, o.track.Color
	f.Time, f.Duration, f.Key = timeOf(w.pkt.PTS, o.track.Timescale), timeOf(w.pkt.Duration, o.track.Timescale), w.pkt.Key
	if v := w.sps.VUI; v != nil {
		if v.VideoSignalTypePresent {
			c.FullRange = v.VideoFullRange
		}
		if v.ColourDescriptionPresent {
			c.Primaries, c.Transfer, c.Matrix = int(v.ColourPrimaries), int(v.TransferCharacteristics), int(v.MatrixCoefficients)
		}
		if v.ChromaLocInfoPresent && v.ChromaSampleLocTypeTop < 3 {
			f.Chroma = [...]video.ChromaSite{video.ChromaLeft, video.ChromaCenter, video.ChromaTopLeft}[v.ChromaSampleLocTypeTop]
		}
	}
	c.BitDepth = 8
	f.Color = c
	if x, y := w.sps.SampleAspect(); x > y && y > 0 {
		f.RenderWidth = min((f.Width*x+y/2)/y, 1<<16)
	} else if y > x && x > 0 {
		f.RenderHeight = min((f.Height*y+x/2)/x, 1<<16)
	}
}

func (o *openH264) drain() ([]*video.Frame, error) {
	pics, err := o.d.Drain()
	for _, p := range pics {
		o.arrived(p)
	}
	o.show = append(o.show, o.heads.Drain()...)
	out := o.ready(true)
	o.begin()
	if err != nil {
		err = openH264Error(err)
	}
	return out, err
}

// begin makes o ready for the beginning of a stream.
func (o *openH264) begin() {
	o.heads.Reset()
	for _, w := range o.packet {
		if w.pic != nil {
			w.pic.Release()
		}
	}
	clear(o.packet)
	o.show, o.params, o.sps = nil, nil, nil
}

func (o *openH264) reset() error {
	o.begin()
	if err := o.d.Reset(); err != nil {
		return openH264Error(err)
	}
	return nil
}

func (o *openH264) close() {
	o.begin()
	o.d.Close()
}
