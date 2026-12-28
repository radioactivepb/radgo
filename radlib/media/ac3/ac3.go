package ac3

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
	// ErrFormat means that the input is not a file with AC-3 or E-AC-3
	// sound.
	ErrFormat = errors.New("ac3: not an AC-3 file")
	// ErrUnsupported means a later version of the format. It matches
	// media.ErrUnsupported and errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("ac3: unsupported feature", media.ErrUnsupported)
	// ErrTooLarge means a file over a limit of its container. It matches
	// media.ErrTooLarge.
	ErrTooLarge = errs.Kind("ac3: too large", media.ErrTooLarge)

	errNotSeekable = errs.Kind("ac3: input is not seekable", audio.ErrNotSeekable)
	errDamaged     = errs.Kind("ac3: damaged data", audio.ErrDamaged)
)

// Options are the options of NewReader and NewTrackReader. nil stands for
// the zero value.
type Options struct {
	// FullRange leaves out the changes of volume that the encoder asks for:
	// loud parts are turned down and quiet ones up, so that a film can be
	// followed at a low volume. Decoders do that unless they are told not
	// to. Few files ask for it apart from films and television.
	FullRange bool
}

// Reader decodes an AC-3 or E-AC-3 track. It implements audio.Decoder. Make
// one with NewReader or NewTrackReader; the zero value is not usable. Use it
// from one goroutine at a time.
type Reader struct {
	p   *pktdec.Reader
	dec *decoder
	raw *file // the input, when it is no container

	off, n int  // frames of dec.pcm: given out, and in it
	silent bool // instead of dec.pcm
}

var _ audio.Decoder = (*Reader)(nil)

// NewReader opens an .ac3, .eac3, .ec3, .mp4, .m4a or .mov file. A file with
// several tracks gives the first one with AC-3 or E-AC-3.
//
// If r is an io.ReadSeeker the Reader can seek, and the file begins at the
// position of r. Otherwise r is only read; an MP4 file then needs its tables
// in front. Do not use r while the Reader is in use.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	f := pktdec.Input(r, 8)
	if f.Err != nil {
		return nil, fmt.Errorf("ac3: %w", f.Err)
	}
	kind := pktdec.Sniff(f.Head)
	if kind == pktdec.Unknown {
		a, err := openFile(f)
		if err != nil {
			return nil, err
		}
		r, err := newReader(a, &a.tracks[0], opt)
		if err != nil {
			return nil, err
		}
		r.raw = a
		return r, nil
	}
	d, err := f.Container(kind)
	switch {
	case err == nil:
	case errors.Is(err, media.ErrTooLarge):
		return nil, fmt.Errorf("%w: %w", ErrTooLarge, err)
	case pktdec.Broken(err):
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	default:
		return nil, fmt.Errorf("ac3: %w", err)
	}
	return NewTrackReader(d, 0, opt)
}

// NewTrackReader decodes a track of a container: the one with the ID, or the
// first one with AC-3 or E-AC-3 for 0. d is a reader of media/mp4,
// media/matroska, media/mpegts or your own. The Reader takes packets from d
// until it ends and passes over those of other tracks, so nothing else may
// read from d. It can seek if d is a media.Seeker.
func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	for _, t := range d.Tracks() {
		if (t.Codec == media.CodecAC3 || t.Codec == media.CodecEAC3) && (id == 0 || t.ID == id) {
			return newReader(d, &t, opt)
		}
	}
	return nil, fmt.Errorf("%w: no AC-3 track", ErrFormat)
}

func newReader(d media.Demuxer, t *media.Track, opt *Options) (*Reader, error) {
	if opt == nil {
		opt = &Options{}
	}
	p, err := pktdec.Open(d, *t)
	if err == io.EOF {
		return nil, fmt.Errorf("%w: no sound in the track", ErrFormat)
	} else if err != nil {
		return nil, fmt.Errorf("ac3: %w", err)
	}
	r := &Reader{p: p, dec: newDecoder(opt.FullRange)}
	size, err := r.dec.probe(p.First())
	if errors.Is(err, ErrUnsupported) {
		return nil, err
	}
	if err != nil {
		// A damaged start. The container knows enough to go on.
		s := audio.DefaultLayout(t.Channels)
		if s == 0 || t.SampleRate <= 0 {
			return nil, fmt.Errorf("%w: %w", ErrFormat, err)
		}
		size = maxBlocks * blockSize
		r.dec.expect(t.SampleRate, s)
	}
	f := r.dec.format
	p.Start(r.dec, pktdec.Config{Name: "ac3", Rate: f.SampleRate, Channels: f.Channels, Size: size, Preroll: 1,
		Damaged: errDamaged, NotSeekable: errNotSeekable})
	return r, nil
}

// Format describes the samples.
func (r *Reader) Format() audio.Format { return r.dec.format }

// Length returns the length in frames that the container states, or -1. For
// a file without a container it is counted: the first call reads through the
// file, if the input can seek.
//
// That count moves the input and puts it back, so like a read it must not
// run while another goroutine uses the Reader.
func (r *Reader) Length() int64 {
	if r.raw == nil {
		return r.p.Length()
	}
	return r.raw.length()
}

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
// at most, usually 1,536 frames.
func (r *Reader) ReadFloat32(dst []float32) (int, error) {
	ch := r.dec.format.Channels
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
