// Package speex decodes Speex speech: .spx files (Speex in Ogg) and Speex
// tracks of containers such as FLV, narrowband (8 kHz), wideband (16 kHz)
// and ultra-wideband (32 kHz), with constant or variable bit rate, mono or
// intensity stereo.
//
// Reader implements audio.Decoder of package media/audio, so everything that
// takes an audio.Source can play or convert it. The samples are those that
// libspeex 1.2.1 gives in its usual build for x86-64.
//
// # Quick start
//
//	f, err := os.Open("talk.spx")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	r, err := speex.NewReader(f, nil)
//	if err != nil {
//		return err
//	}
//	buf := make([]float32, 1024*r.Format().Channels)
//	for {
//		n, err := r.ReadFloat32(buf)
//		if err == io.EOF {
//			break
//		}
//		if err != nil && !errors.Is(err, audio.ErrDamaged) {
//			return err
//		}
//		use(buf[:n]) // interleaved samples, -1 to 1 and a little over
//	}
//
// # Seeking
//
// SeekFrame goes to the exact frame. A Speex decoder remembers the sound
// before, so the sound after a seek may differ a little, for a moment, from
// what reading from the start gives there.
//
// # Damage
//
// A packet that cannot be decoded, or that is missing, gives an error that
// matches audio.ErrDamaged and then silence in its place. Speex has no
// checksums of its own: damage that still reads as Speex is heard.
//
// # Patents
//
// Speex was made by Xiph.Org to be free of patents: it says that it knows of
// none that apply and holds none, without giving a warranty
// (https://svn.xiph.org/trunk/speex/html/patents.html, looked up in January
// 2027). This is no legal advice.
//
// # Not supported
//
// An encoder, and the concealment of lost packets, in whose place is silence.
//
// # Status
//
// Experimental: new in 1.5.
package speex

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/internal/oggin"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdec"
)

// Errors returned, possibly wrapped.
var (
	// ErrFormat means that the input is not a Speex file or track.
	ErrFormat = errors.New("speex: not a valid Speex stream")
	// ErrUnsupported means Speex of a kind that is not decoded. It matches
	// media.ErrUnsupported and errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("speex: unsupported stream", media.ErrUnsupported)
	// ErrTooLarge means a file beyond the limits. It matches
	// media.ErrTooLarge.
	ErrTooLarge = errs.Kind("speex: too large", media.ErrTooLarge)

	errDamaged     = errs.Kind("speex: damaged data", audio.ErrDamaged)
	errNotSeekable = errs.Kind("speex: input is not seekable", audio.ErrNotSeekable)
)

// codec is what media/ogg and media/flv call a Speex track.
const codec = media.CodecSpeex

const (
	maxFrames = 64 // of Speex in one packet
	maxRate   = 192000
)

// Options are the options of NewReader and NewTrackReader. A nil *Options
// means the zero value.
type Options struct {
	// NoEnhancement turns off the perceptual enhancement, which makes speech
	// sound cleaner and changes its samples more than coding did.
	NoEnhancement bool
}

// Reader decodes a Speex stream. Use it from one goroutine at a time.
type Reader struct {
	f   audio.Format
	p   *pktdec.Reader
	dec decoder

	off, n int // frames of the decoded packet that are left
	silent bool
}

var _ audio.Decoder = (*Reader)(nil)

// NewReader reads the headers of an Ogg Speex file (.spx) that begins at r's
// current position. SeekFrame works if r is an io.ReadSeeker that can seek. A
// nil opt means the defaults. The Reader does not close r.
//
// It returns an error that matches ErrFormat, ErrUnsupported or ErrTooLarge,
// or the error of r.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	o, err := oggin.NewReader(r)
	switch {
	case err != nil && oggin.IsFormat(err):
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	case err != nil && oggin.IsTooLarge(err):
		return nil, fmt.Errorf("%w: %w", ErrTooLarge, err)
	case err != nil:
		return nil, fmt.Errorf("speex: %w", err)
	}
	return NewTrackReader(o, 0, opt)
}

// NewTrackReader decodes a Speex track of a container: the one with the ID,
// or the first one for 0. d is a reader of media/ogg or media/flv, or your
// own that gives "speex" tracks: CodecPrivate is the 80 bytes of the header
// of Ogg Speex, or nil for wideband mono as Flash Video has it. The Reader
// takes packets from d until it ends and passes over those of other tracks,
// so nothing else may read from d. It can seek if d is a media.Seeker.
func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	t := pktdec.Track(d, id, codec)
	if t == nil {
		return nil, fmt.Errorf("%w: no Speex track", ErrFormat)
	}
	var o Options
	if opt != nil {
		o = *opt
	}
	// Flash Video: wideband, as many frames in a packet as fit.
	h := header{mode: modeWide, rate: 16000, channels: 1}
	if len(t.CodecPrivate) > 0 {
		var err error
		if h, err = parseHeader(t.CodecPrivate); err != nil {
			return nil, err
		}
	}
	p, err := pktdec.Open(d, *t)
	switch {
	case err == io.EOF:
		return nil, fmt.Errorf("%w: no sound in the stream", ErrFormat)
	case err != nil && oggin.IsTooLarge(err):
		return nil, fmt.Errorf("%w: %w", ErrTooLarge, err)
	case err != nil:
		return nil, fmt.Errorf("speex: %w", err)
	}

	r := &Reader{p: p, dec: decoder{header: h, enhancing: !o.NoEnhancement}}
	r.dec.reset()
	frames := h.frames
	if frames == 0 {
		// Count those of the first packet, and start again.
		n, _ := r.dec.Decode(p.First())
		frames = max(n/h.mode.frame(), 1)
		r.dec.reset()
	}
	r.f = audio.Format{SampleRate: h.rate, Channels: h.channels, Layout: audio.DefaultLayout(h.channels), BitsPerSample: 32, Float: true}
	// A decoder finds its way within a few frames after a jump, except in
	// one long even tone, which it may follow wrongly to its end. A second
	// of sound before covers that for speech, and takes little time.
	const settle = 50
	p.Start(&r.dec, pktdec.Config{Name: "speex", Rate: h.rate, Channels: h.channels, Size: frames * h.mode.frame(),
		// An encoder does not always send as far as its times go.
		Preroll: (settle + frames - 1) / frames, Fill: t.ExactEnd, Damaged: errDamaged, NotSeekable: errNotSeekable})
	return r, nil
}

// Format describes the samples.
func (r *Reader) Format() audio.Format { return r.f }

// Length returns the length in frames that the container states, or -1.
func (r *Reader) Length() int64 { return r.p.Length() }

// SeekFrame moves to a frame, counted from 0. See audio.Decoder.
func (r *Reader) SeekFrame(frame int64) error {
	err := r.p.SeekFrame(frame)
	if frame >= 0 && err != errNotSeekable {
		r.off, r.n = 0, 0
	}
	return err
}

// ReadFloat32 implements audio.Source. A read gives the samples of one packet
// at most.
func (r *Reader) ReadFloat32(dst []float32) (int, error) {
	ch := r.f.Channels
	if len(dst) < ch {
		return 0, io.ErrShortBuffer
	}
	if r.off == r.n {
		lo, hi, silent, err := r.p.Next()
		if err != nil {
			return 0, err
		}
		r.off, r.n, r.silent = lo, hi, silent
	}
	n := min(r.n-r.off, len(dst)/ch)
	from := r.off * ch
	r.off += n
	if r.silent {
		clear(dst[:n*ch])
		return n * ch, nil
	}
	return copy(dst, r.dec.pcm[from:from+n*ch]), nil
}

// mode is the band of a stream.
type mode int

const (
	modeNarrow mode = iota
	modeWide
	modeUltraWide
)

// frame is the number of samples of a frame.
func (m mode) frame() int { return nbFrame << m }

// header is what the header packet of Ogg Speex says.
type header struct {
	mode     mode
	rate     int
	channels int
	frames   int // of Speex in a packet; 0: as many as fit
}

// headerSize is the size of the header packet.
const headerSize = 80

func parseHeader(b []byte) (header, error) {
	if len(b) < headerSize || string(b[:8]) != "Speex   " {
		return header{}, fmt.Errorf("%w: no Speex header", ErrFormat)
	}
	field := func(at int) int { return int(int32(binary.LittleEndian.Uint32(b[at:]))) }
	version, rate, m, bitstream, channels, frames := field(28), field(36), field(40), field(44), field(48), field(64)
	if version > 1 || m < 0 || m > int(modeUltraWide) || bitstream != 4 {
		return header{}, fmt.Errorf("%w: version %d, mode %d, bit stream %d", ErrUnsupported, version, m, bitstream)
	}
	if rate < 1 || rate > maxRate {
		return header{}, fmt.Errorf("%w: a sample rate of %d", ErrFormat, rate)
	}
	if frames > maxFrames {
		return header{}, fmt.Errorf("%w: %d frames in a packet", ErrTooLarge, frames)
	}
	return header{mode: mode(m), rate: rate, channels: min(max(channels, 1), 2), frames: max(frames, 1)}, nil
}

// decoder decodes packets. It is a pktdec.Codec.
type decoder struct {
	header    header
	enhancing bool

	layer  lower
	stereo *stereo // nil for mono
	bits   bitReader
	pcm    []float32 // of the last packet
}

// reset makes the decoder as new.
func (d *decoder) reset() {
	d.stereo = nil
	if d.header.channels == 2 {
		d.stereo = newStereo()
	}
	switch d.header.mode {
	case modeNarrow:
		low := newNarrow(d.enhancing, false)
		low.stereo = d.stereo
		d.layer = low
	case modeWide:
		d.layer = newWide(d.enhancing, d.stereo)
	default:
		d.layer = newUltraWide(d.enhancing, d.stereo)
	}
}

// Reset is pktdec.Codec's.
func (d *decoder) Reset(bool) { d.reset() }

var (
	errCorrupt = errors.New("a packet is not Speex")
	errLoud    = errors.New("a packet decodes to noise")
	errEmpty   = errors.New("a packet without a frame")
)

// Decode is pktdec.Codec's.
func (d *decoder) Decode(p []byte) (int, error) {
	size, ch := d.header.mode.frame(), d.header.channels
	most := d.header.frames
	if most == 0 {
		most = maxFrames
	}
	d.bits.reset(p)
	d.pcm = d.pcm[:0]
	frames := 0
	for frames < most {
		at := len(d.pcm)
		d.pcm = append(d.pcm, make([]float32, size*ch)...)
		out := d.pcm[at:]
		r := d.layer.decode(&d.bits, out[:size])
		if r == frameEnd {
			d.pcm = d.pcm[:at]
			break
		}
		if r == frameCorrupt || d.bits.remaining() < 0 {
			// The state may be spoilt.
			d.reset()
			return 0, errCorrupt
		}
		if ch == 2 {
			d.stereo.spread(out)
		}
		frames++
	}
	if frames == 0 {
		return 0, errEmpty
	}
	if d.header.frames > 0 {
		// The last packet of a stream may be filled up with no frames.
		d.pcm = append(d.pcm, make([]float32, (most-frames)*size*ch)...)
		frames = most
	}
	// libspeex calculates in the units of 16-bit samples.
	for i, v := range d.pcm {
		d.pcm[i] = v * (1.0 / 32768)
	}
	if pktdec.TooLoud(d.pcm) {
		d.reset()
		return 0, errLoud
	}
	return frames * size, nil
}
