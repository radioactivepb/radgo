// Package aac decodes AAC, the sound of most .m4a files and of most videos:
// AAC-LC, HE-AAC and HE-AAC v2, from .m4a, .mp4, .caf and .aac files and from
// tracks of MP4, QuickTime, Matroska and Core Audio Format files.
//
// It decodes sample rates of 7,350 to 96,000 Hz and up to 16 channels, with a
// layout for the usual ones up to 7.1.4. HE-AAC has half the sample rate in
// its core and tells how to make the high notes; the Reader gives the full
// rate. In HE-AAC v2 it also tells how to make stereo of one channel. There is
// no encoder.
//
// Reader is an audio.Decoder (package media/audio), so everything that takes
// an audio.Source can play or convert it: sys/sound plays it, and the filters
// of media/audio/dsp change its volume, speed or sample rate. Titles, cover
// art and other tags are read by media/tags.
//
// # Quick start
//
//	f, err := os.Open("song.m4a")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	r, err := aac.NewReader(f, nil)
//	if err != nil {
//		return err
//	}
//	buf := make([]float32, 4096*r.Format().Channels)
//	for {
//		n, err := r.ReadFloat32(buf)
//		if err == io.EOF {
//			break
//		}
//		if errors.Is(err, audio.ErrDamaged) {
//			continue // a packet is lost, and silence takes its place
//		}
//		if err != nil {
//			return err
//		}
//		play(buf[:n]) // interleaved samples, usually -1 to 1
//	}
//
// An .m4a file holds AAC or Apple Lossless. For one with the latter,
// NewReader returns an error that matches ErrFormat; package media/alac reads
// it.
//
// # Exactness
//
// The samples are not limited: a loud song goes a little over 1, which a
// program that makes integers has to cut off. AAC has bands that are stated as
// noise only, and what noise that is differs between decoders. Here it
// depends on the packet, so that the same file always gives the same samples.
//
// A seek goes to the exact frame. The sound after it is that of reading up to
// there, in AAC-LC bit for bit and in HE-AAC with differences far below what
// can be heard. The encoder's delay at the start is left out when the
// container states it, and so is the padding at the end: in MP4 by an edit list
// or in the way of iTunes, in Matroska by the padding of the last packet. .aac
// files don't state it, and begin with some 20 to 50 ms of silence.
//
// # Damaged files
//
// Packets have no checksum that says which part is wrong, so damage shows only
// when a packet does not fit its own rules. Then a read returns an error that
// matches audio.ErrDamaged, once, silence takes the place of the packet, and
// the next read goes on. Damage to the high notes of HE-AAC alone leaves them
// out for a moment.
//
// # Untrusted input
//
// Memory does not depend on what the file claims: a Reader has about 100 KB
// for each channel, and media/mp4 and the other containers have limits of
// their own. A packet with a late time stands for up to 2^20 frames of
// silence, so a program that stores what it decodes needs its own limit.
//
// # What is not decoded
//
// AAC Main, SSR and LTP, the low-delay kinds, xHE-AAC (USAC), packets of 960
// frames as in digital radio, and the coupling channel, which is read and left
// out; files with any of these are very rare. They give an error that matches
// ErrUnsupported. LATM streams are not read. HE-AAC v2 has a coarse and a fine
// way to state stereo; the fine one is decoded as the standard's baseline
// decoder does, with the steps of the coarse one.
//
// # Patents
//
// AAC is an old format, AAC-LC of 1997 and HE-AAC v2 of 2004, but companies
// had patents on it, and Via LA still runs a licence programme for makers of
// products with AAC. Whether that concerns a program of yours is a question
// for a lawyer, not for this package.
//
// The two parts that HE-AAC adds are the younger ones, and sources differ on
// whether all patents on them have ended. A program built with
//
//	go build -tags radgo_no_heaac
//
// has none of their code. HE-AAC files still play then, by their AAC-LC core:
// at half the sample rate, without the high notes, and HE-AAC v2 in mono.
//
// # Status
//
// Experimental: new in 1.3. It is compared with FFmpeg's decoder for files
// of the encoders of FFmpeg and fdk-aac, and for HE-AAC with random streams
// that use its settings. Files from Apple's encoder have not been tried.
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
	p    *pktdec.Reader
	dec  *decoder
	raw  *adts // the input, when it is no container
	f    audio.Format
	size int // frames of a packet

	off, n int  // frames of dec.pcm: given out, and in it
	silent bool // instead of dec.pcm
}

var _ audio.Decoder = (*Reader)(nil)

// NewReader opens an .m4a, .mp4, .mov, .caf or .aac file. A file with
// several tracks gives the first one with AAC. It reads up to the first
// packet, so that Format is right for HE-AAC.
//
// If r is an io.ReadSeeker the Reader can seek, and the file begins at the
// position of r. Otherwise r is only read; an MP4 file then needs its tables
// in front. Do not use r while the Reader is in use.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	f := pktdec.Input(r, 8)
	if f.Err != nil {
		return nil, fmt.Errorf("aac: %w", f.Err)
	}
	kind := pktdec.Sniff(f.Head)
	if kind == pktdec.Unknown {
		a, err := openADTS(f)
		if err != nil {
			return nil, err
		}
		r, err := newReader(a, &a.tracks[0], a.c)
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
		return nil, fmt.Errorf("aac: %w", err)
	}
	return NewTrackReader(d, 0, opt)
}

// NewTrackReader decodes a track of a container: the one with the ID, or the
// first one with AAC for 0. d is a reader of media/mp4, media/matroska,
// media/caf or your own. The Reader takes packets from d until it ends and
// passes over those of other tracks, so nothing else may read from d. It can
// seek if d is a media.Seeker.
func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	t := pktdec.Track(d, id, media.CodecAAC)
	if t == nil {
		return nil, fmt.Errorf("%w: no AAC track", ErrFormat)
	}
	c, err := parseConfig(t.CodecPrivate)
	if err != nil {
		return nil, err
	}
	return newReader(d, t, c)
}

func newReader(d media.Demuxer, t *media.Track, c config) (*Reader, error) {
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
		rate, size, preroll = 2*rate, 2*size, 32
	}
	r.size = size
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
	n := r.raw.packets()
	if n < 0 {
		return -1
	}
	return n * int64(r.size)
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
