package decode

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/av1"
	"git.radon.win/radon/radgo/radlib/video/mjpeg"
	"git.radon.win/radon/radgo/radlib/video/mpeg2"
	"git.radon.win/radon/radgo/radlib/video/mpeg4"
	"git.radon.win/radon/radgo/radlib/video/theora"
	"git.radon.win/radon/radgo/radlib/video/vp8"
	"git.radon.win/radon/radgo/radlib/video/vp9"
)

// openOwn returns this module's own decoder for the track, or nil.
func openOwn(t media.Track, maxPixels int) backend {
	var name string
	var make func() pusher
	switch t.Codec {
	case media.CodecAV1:
		name, make = "radgo AV1", func() pusher { return &ownAV1{av1.Decoder{MaxPixels: maxPixels}} }
	case media.CodecVP9:
		name, make = "radgo VP9", func() pusher { return &ownVP9{vp9.Decoder{MaxPixels: maxPixels}} }
	case media.CodecVP8:
		name, make = "radgo VP8", func() pusher { return &ownVP8{vp8.Decoder{MaxPixels: maxPixels}} }
	case media.CodecMPEG2, media.CodecMPEG1:
		name, make = "radgo MPEG-2", func() pusher { return newMPEG2(t.CodecPrivate, maxPixels) }
	case media.CodecMPEG4:
		name, make = "radgo MPEG-4", func() pusher { return newMPEG4(t.CodecPrivate, maxPixels) }
	case media.CodecTheora:
		name, make = "radgo Theora", func() pusher { return newTheora(t.CodecPrivate, maxPixels) }
	case media.CodecMJPEG:
		name, make = "radgo Motion JPEG", func() pusher { return newMJPEG(t, maxPixels) }
	default:
		return nil
	}
	return &own{name: name, make: make, d: make(), track: t, byTime: t.Codec == media.CodecMPEG4}
}

// pusher is one of this module's decoders.
type pusher interface {
	push(data []byte, tag int64) ([]ownFrame, error)
	drain() ([]ownFrame, error)
}

// ownFrame is a frame with the tag of its packet.
type ownFrame struct {
	*video.Frame
	tag int64
}

// own decodes with one of this module's decoders.
type own struct {
	name    string
	make    func() pusher
	d       pusher
	track   media.Track
	byTime  bool // tags are the packets' times, and the decoder knows key frames
	next    int64
	packets []ownPacket // whose frames may still come, in the order they came
}

// ownPacket is what a frame gets from its packet.
type ownPacket struct {
	tag            int64
	time, duration time.Duration
	key, discard   bool
}

func (s *own) info() Info { return Info{Name: s.name} }

func (s *own) decode(p media.Packet) ([]*video.Frame, error) {
	s.next++
	tag := s.next
	if s.byTime {
		tag = p.PTS
	}
	s.packets = append(s.packets, ownPacket{tag, timeOf(p.PTS, s.track.Timescale), timeOf(p.Duration, s.track.Timescale), p.Key, p.Discard})
	// The decoders are many frames behind at most; a packet without a frame
	// would stay forever.
	if len(s.packets) > 256 {
		s.packets = append(s.packets[:0], s.packets[1:]...)
	}
	fs, err := s.d.push(p.Data, tag)
	return s.finish(fs), ownError(err)
}

func (s *own) drain() ([]*video.Frame, error) {
	var out []*video.Frame
	var errs error
	for {
		// After an error there may be more: some decoders give it alone, before
		// the frames that follow the damaged packet.
		fs, err := s.d.drain()
		if out = append(out, s.finish(fs)...); err == nil && len(fs) == 0 {
			break
		}
		errs = errors.Join(errs, err)
	}
	return out, errors.Join(ownError(errs), s.reset())
}

func (s *own) reset() error {
	s.d, s.packets = s.make(), s.packets[:0]
	return nil
}

func (s *own) close() { s.d, s.packets = nil, nil }

// finish gives the frames what their packets say of them.
func (s *own) finish(fs []ownFrame) []*video.Frame {
	var out []*video.Frame
	for _, f := range fs {
		// MPEG-2's frames come in the order shown, which is not that of the
		// packets.
		if i := slices.IndexFunc(s.packets, func(p ownPacket) bool { return p.tag == f.tag }); i >= 0 {
			p := s.packets[i] // it stays, for a packet of two frames
			if p.discard {
				f.Release()
				continue
			}
			f.Time, f.Duration = p.time, p.duration
			if !s.byTime {
				f.Key = p.key
			}
		}
		f.Color = trackColor(s.track.Color, f.Color)
		out = append(out, f.Frame)
	}
	return out
}

// trackColor returns the colours of a stream, with what the file says of them
// going first.
func trackColor(file, stream media.ColorInfo) media.ColorInfo {
	if file.Primaries == 0 && file.Transfer == 0 && file.Matrix == 0 {
		return stream
	}
	known := func(a, b int) int {
		if a == 0 || a == 2 {
			return b
		}
		return a
	}
	return media.ColorInfo{
		Primaries: known(file.Primaries, stream.Primaries), Transfer: known(file.Transfer, stream.Transfer),
		Matrix: known(file.Matrix, stream.Matrix), FullRange: file.FullRange || stream.FullRange, BitDepth: stream.BitDepth,
	}
}

func ownError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, av1.ErrTooLarge), errors.Is(err, vp9.ErrTooLarge), errors.Is(err, vp8.ErrTooLarge), errors.Is(err, mpeg2.ErrTooLarge),
		errors.Is(err, mpeg4.ErrTooLarge), errors.Is(err, theora.ErrTooLarge), errors.Is(err, mjpeg.ErrTooLarge):
		return fmt.Errorf("%w: %w", ErrTooLarge, err)
	case errors.Is(err, errors.ErrUnsupported):
		return fmt.Errorf("%w: %w", ErrLost, err)
	}
	return fmt.Errorf("%w: %w", ErrData, err)
}

// timeOf returns ticks of a track as a time.
func timeOf(ticks, scale int64) time.Duration {
	if scale <= 0 {
		return 0
	}
	return media.ToDuration(ticks, scale)
}

// ownFormat returns the format for planes of the kind that the decoders give.
func ownFormat(bits, subX, subY int, gray, gbr bool) video.Format {
	var of [3]video.Format
	switch {
	case gray:
		of = [3]video.Format{video.Gray, video.GrayP10, video.GrayP12}
	case gbr && subX == 0 && subY == 0:
		of = [3]video.Format{video.GBR, video.GBRP10, video.GBRP12}
	case subX == 0 && subY == 0:
		of = [3]video.Format{video.I444, video.I444P10, video.I444P12}
	case subX == 0:
		of = [3]video.Format{video.I440, video.I440P10, video.I440P12}
	case subY == 0:
		of = [3]video.Format{video.I422, video.I422P10, video.I422P12}
	default:
		of = [3]video.Format{video.I420, video.I420P10, video.I420P12}
	}
	return of[min(max(bits-8, 0)/2, 2)]
}

type ownAV1 struct{ d av1.Decoder }

func (s *ownAV1) push(data []byte, tag int64) ([]ownFrame, error) {
	fs, err := s.d.Push(data, tag)
	return framesOfAV1(fs), err
}

func (s *ownAV1) drain() ([]ownFrame, error) {
	fs, err := s.d.Drain()
	return framesOfAV1(fs), err
}

func framesOfAV1(fs []*av1.Frame) []ownFrame {
	out := make([]ownFrame, len(fs))
	for i, f := range fs {
		v := &video.Frame{
			Width: f.Width, Height: f.Height, RenderWidth: f.RenderWidth, RenderHeight: f.RenderHeight,
			Format: ownFormat(f.BitDepth, f.SubsamplingX, f.SubsamplingY, f.Monochrome, f.MatrixCoefficients == 0),
			Planes: f.Planes, Stride: f.Strides, Color: f.Color,
			OnRelease: func(*video.Frame) { f.Release() },
		}
		switch f.ChromaSamplePosition {
		case 1:
			v.Chroma = video.ChromaLeft
		case 2:
			v.Chroma = video.ChromaTopLeft
		}
		out[i] = ownFrame{v, f.Tag}
	}
	return out
}

type ownVP9 struct{ d vp9.Decoder }

func (s *ownVP9) push(data []byte, tag int64) ([]ownFrame, error) {
	fs, err := s.d.Push(data, tag)
	return framesOfVP9(fs), err
}

func (s *ownVP9) drain() ([]ownFrame, error) {
	fs, err := s.d.Drain()
	return framesOfVP9(fs), err
}

func framesOfVP9(fs []*vp9.Frame) []ownFrame {
	out := make([]ownFrame, len(fs))
	for i, f := range fs {
		const sRGB = 13
		out[i] = ownFrame{&video.Frame{
			Width: f.Width, Height: f.Height, RenderWidth: f.RenderWidth, RenderHeight: f.RenderHeight,
			Format: ownFormat(f.BitDepth, f.SubsamplingX, f.SubsamplingY, false, f.Color.Matrix == 0 && f.Color.Transfer == sRGB),
			Planes: f.Planes, Stride: f.Strides, Color: f.Color,
			OnRelease: func(*video.Frame) { f.Release() },
		}, f.Tag}
	}
	return out
}

type ownVP8 struct{ d vp8.Decoder }

func (s *ownVP8) push(data []byte, tag int64) ([]ownFrame, error) {
	fs, err := s.d.Push(data, tag)
	return framesOfVP8(fs), err
}

func (s *ownVP8) drain() ([]ownFrame, error) {
	fs, err := s.d.Drain()
	return framesOfVP8(fs), err
}

func framesOfVP8(fs []*vp8.Frame) []ownFrame {
	out := make([]ownFrame, len(fs))
	for i, f := range fs {
		out[i] = ownFrame{&video.Frame{
			Width: f.Width, Height: f.Height, RenderWidth: f.RenderWidth, RenderHeight: f.RenderHeight,
			Format: video.I420, Planes: f.Planes, Stride: f.Strides, Color: f.Color,
			OnRelease: func(*video.Frame) { f.Release() },
		}, f.Tag}
	}
	return out
}

type ownMPEG2 struct{ d mpeg2.Decoder }

// newMPEG2 returns a decoder that has the file's headers, if it has them apart
// from the packets.
func newMPEG2(private []byte, maxPixels int) *ownMPEG2 {
	s := &ownMPEG2{mpeg2.Decoder{MaxPixels: maxPixels}}
	if len(private) > 0 {
		s.d.Push(private, 0) // what is wrong with them shows with the packets
	}
	return s
}

func (s *ownMPEG2) push(data []byte, tag int64) ([]ownFrame, error) {
	fs, err := s.d.Push(data, tag)
	return framesOfMPEG2(fs), err
}

func (s *ownMPEG2) drain() ([]ownFrame, error) {
	fs, err := s.d.Drain()
	return framesOfMPEG2(fs), err
}

func framesOfMPEG2(fs []*mpeg2.Frame) []ownFrame {
	out := make([]ownFrame, len(fs))
	for i, f := range fs {
		out[i] = ownFrame{&video.Frame{
			Width: f.Width, Height: f.Height, RenderWidth: f.RenderWidth, RenderHeight: f.RenderHeight,
			Format: ownFormat(8, f.SubsamplingX, f.SubsamplingY, false, false),
			Planes: f.Planes, Stride: f.Strides, Color: f.Color,
			Interlaced: f.Interlaced, TopFirst: f.TopFirst,
			OnRelease: func(*video.Frame) { f.Release() },
		}, f.Tag}
	}
	return out
}

type ownMPEG4 struct {
	d   mpeg4.Decoder
	err error // what is wrong with the file's headers, until it is told
}

// newMPEG4 returns a decoder that has the file's headers, if it has them apart
// from the packets: AVI files mostly don't.
func newMPEG4(private []byte, maxPixels int) *ownMPEG4 {
	s := &ownMPEG4{d: mpeg4.Decoder{MaxPixels: maxPixels, FromAVI: len(private) == 0}}
	if len(private) > 0 {
		_, s.err = s.d.Push(private, 0)
	}
	return s
}

func (s *ownMPEG4) push(data []byte, tag int64) ([]ownFrame, error) {
	fs, err := s.d.Push(data, tag)
	err, s.err = errors.Join(s.err, err), nil
	return framesOfMPEG4(fs), err
}

func (s *ownMPEG4) drain() ([]ownFrame, error) {
	fs, err := s.d.Drain()
	return framesOfMPEG4(fs), err
}

func framesOfMPEG4(fs []*mpeg4.Frame) []ownFrame {
	out := make([]ownFrame, len(fs))
	for i, f := range fs {
		out[i] = ownFrame{&video.Frame{
			Width: f.Width, Height: f.Height, RenderWidth: f.RenderWidth, RenderHeight: f.RenderHeight,
			Format: video.I420, Planes: f.Planes, Stride: f.Strides, Color: f.Color, Key: f.Key,
			Interlaced: f.Interlaced, TopFirst: f.TopFirst,
			OnRelease: func(*video.Frame) { f.Release() },
		}, f.Tag}
	}
	return out
}

type ownTheora struct {
	d   theora.Decoder
	err error // what is wrong with the file's headers
}

func newTheora(private []byte, maxPixels int) *ownTheora {
	s := &ownTheora{d: theora.Decoder{MaxPixels: maxPixels}}
	s.err = s.d.SetHeaders(private)
	return s
}

func (s *ownTheora) push(data []byte, tag int64) ([]ownFrame, error) {
	if s.err != nil {
		return nil, s.err
	}
	fs, err := s.d.Push(data, tag)
	return framesOfTheora(fs), err
}

func (s *ownTheora) drain() ([]ownFrame, error) {
	fs, err := s.d.Drain()
	return framesOfTheora(fs), err
}

func framesOfTheora(fs []*theora.Frame) []ownFrame {
	out := make([]ownFrame, len(fs))
	for i, f := range fs {
		out[i] = ownFrame{&video.Frame{
			Width: f.Width, Height: f.Height, RenderWidth: f.RenderWidth, RenderHeight: f.RenderHeight,
			Format: ownFormat(8, f.SubsamplingX, f.SubsamplingY, false, false),
			Planes: f.Planes, Stride: f.Strides, Color: f.Color, Chroma: video.ChromaCenter,
			OnRelease: func(*video.Frame) { f.Release() },
		}, f.Tag}
	}
	return out
}

type ownMJPEG struct{ d mjpeg.Decoder }

// newMJPEG returns a decoder that knows what the file says of fields.
func newMJPEG(t media.Track, maxPixels int) *ownMJPEG {
	s := &ownMJPEG{mjpeg.Decoder{MaxPixels: maxPixels, Height: t.Height}}
	if f := t.CodecPrivate; len(f) == 2 && f[0] == 2 {
		s.d.FieldOrder = int(f[1])
	}
	return s
}

func (s *ownMJPEG) push(data []byte, tag int64) ([]ownFrame, error) {
	fs, err := s.d.Push(data, tag)
	return framesOfMJPEG(fs), err
}

func (s *ownMJPEG) drain() ([]ownFrame, error) {
	fs, err := s.d.Drain()
	return framesOfMJPEG(fs), err
}

func framesOfMJPEG(fs []*mjpeg.Frame) []ownFrame {
	out := make([]ownFrame, len(fs))
	for i, f := range fs {
		out[i] = ownFrame{&video.Frame{
			Width: f.Width, Height: f.Height, RenderWidth: f.RenderWidth, RenderHeight: f.RenderHeight,
			Format: ownFormat(8, f.SubsamplingX, f.SubsamplingY, f.Gray, f.RGB),
			Planes: f.Planes, Stride: f.Strides, Color: f.Color, Chroma: video.ChromaCenter,
			Interlaced: f.Interlaced, TopFirst: f.TopFirst,
			OnRelease: func(*video.Frame) { f.Release() },
		}, f.Tag}
	}
	return out
}
