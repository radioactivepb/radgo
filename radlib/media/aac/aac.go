package aac

import (
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdec"
)

// Errors returned, possibly wrapped. Damage inside the stream gives an error
// that matches audio.ErrDamaged instead.
var (
	// ErrFormat means that the input is not a file with AAC sound, or that
	// its setup data is wrong.
	ErrFormat = errors.New("aac: not an AAC file")
	// ErrUnsupported means a kind of AAC that is not decoded, such as AAC
	// Main, AAC-LD or xHE-AAC. It matches media.ErrUnsupported and
	// errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("aac: unsupported feature", media.ErrUnsupported)
	// ErrTooLarge means a file over a limit of its container. It matches
	// media.ErrTooLarge.
	ErrTooLarge = errs.Kind("aac: too large", media.ErrTooLarge)

	errNotSeekable = errs.Kind("aac: input is not seekable", audio.ErrNotSeekable)
	errDamaged     = errs.Kind("aac: damaged data", audio.ErrDamaged)
)

// Options are the options of NewReader and NewTrackReader. There are none
// yet; pass nil.
type Options struct{}

// Reader decodes an AAC track. It implements audio.Decoder. Make one with
// NewReader or NewTrackReader; the zero value is not usable. Use it from one
// goroutine at a time.
type Reader struct {
	p   *pktdec.Reader
	dec *decoder
	f   audio.Format

	off, n int  // frames of dec.pcm: given out, and in it
	silent bool // instead of dec.pcm
}

var _ audio.Decoder = (*Reader)(nil)

func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	f := pktdec.Input(r, 8)
	if f.Err != nil {
		return nil, fmt.Errorf("aac: %w", f.Err)
	}
	kind := pktdec.Sniff(f.Head)
	if kind == pktdec.Unknown {
		return nil, ErrFormat
	}
	d, err := f.Container(kind)
	switch {
	case err == nil:
	case errors.Is(err, media.ErrTooLarge):
		return nil, fmt.Errorf("%w: %w", ErrTooLarge, err)
	case pktdec.Broken(err):
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	default:
		return nil, fmt.Errorf("aac: %w", err)
	}
	return NewTrackReader(d, 0, opt)
}

func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	t := pktdec.Track(d, id, media.CodecAAC)
	if t == nil {
		return nil, fmt.Errorf("%w: no AAC track", ErrFormat)
	}
	c, err := parseConfig(t.CodecPrivate)
	if err != nil {
		return nil, err
	}
	p, err := pktdec.Open(d, *t)
	if err == io.EOF {
		return nil, fmt.Errorf("%w: no sound in the track", ErrFormat)
	} else if err != nil {
		return nil, fmt.Errorf("aac: %w", err)
	}
	r := &Reader{p: p, dec: newDecoder(c)}
	r.dec.probe(p.First())
	rate, size, preroll := c.rate, frameSize, 1
	if r.dec.sbr != nil {
		rate, size, preroll = 2*rate, 2*size, 8
	}
	r.f = audio.Format{SampleRate: rate, Channels: c.layout.channels, Layout: c.layout.speakers}
	if r.dec.stereo != nil {
		r.f.Channels, r.f.Layout = 2, audio.Stereo
	}
	p.Start(r.dec, pktdec.Config{Name: "aac", Rate: rate, Channels: r.f.Channels, Size: size, Preroll: preroll,
		Damaged: errDamaged, NotSeekable: errNotSeekable})
	return r, nil
}

// Format describes the samples.
func (r *Reader) Format() audio.Format { return r.f }

// Length returns the length in frames that the file states, or -1.
func (r *Reader) Length() int64 { return r.p.Length() }

// SeekFrame moves to a frame, counted from 0. It is exact. See
// audio.Decoder.
func (r *Reader) SeekFrame(frame int64) error {
	err := r.p.SeekFrame(frame)
	if frame >= 0 && err != errNotSeekable {
		r.off, r.n = 0, 0
	}
	return err
}

// ReadFloat32 implements audio.Source. A read gives the samples of one packet
// at most, usually 1,024 frames.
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
	src := r.dec.pcm[r.off*ch : (r.off+n)*ch]
	r.off += n
	if r.silent {
		clear(dst[:n*ch])
		return n * ch, nil
	}
	return copy(dst, src), nil
}
