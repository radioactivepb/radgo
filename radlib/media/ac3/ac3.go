// Package ac3 decodes AC-3 (Dolby Digital) and Enhanced AC-3 (Dolby Digital
// Plus), the sound of DVDs, Blu-ray discs, digital television and many
// videos: from .ac3, .eac3, .mp4 and .mov files and from tracks of MP4,
// QuickTime, Matroska, AVI and MPEG transport stream files.
//
// It decodes everything from mono to 5.1 channels at 32, 44.1 and 48 kHz, with
// Enhanced AC-3 also 7.1 and other layouts, and AC-3 also at half and a quarter
// of these rates. There is no encoder. Objects of Dolby Atmos are extra data
// in the stream; the Reader gives the channels that such a stream has for everyone.
//
// Reader is an audio.Decoder (package media/audio), so everything that takes
// an audio.Source can play or convert it: sys/sound plays it, and Remix of
// media/audio/dsp makes stereo of it.
//
// # Quick start
//
//	f, err := os.Open("film.ac3")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	r, err := ac3.NewReader(f, nil)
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
// For a video, open the file with the package of its container and pass that
// reader to NewTrackReader.
//
// # Volume
//
// A stream says how much louder or quieter each moment should be for a room
// where a film can't be loud. That is applied, as the format wants it;
// Options.FullRange leaves it out. A stream also says how loud speech is in
// it, so that a player can bring all programs to one level. That is not
// applied: the samples are as loud as the encoder got them.
//
// The samples are not limited: a loud moment goes a little over 1, which a
// program that makes integers has to cut off.
//
// # Channels
//
// The channels are in the order of audio.Layout. The two surround channels of
// a 5.1 stream are BackLeft and BackRight there, as in the decoders for other
// formats; in a 7.1 stream they are SideLeft and SideRight. A stream with two
// separate mono programs gives them as left and right. Places that
// audio.Layout has no name for are left out. When the channels change in the
// middle of a track, which happens in television between a film and
// advertisements, the Reader keeps to the first format and mixes into it.
//
// A television stream can hold further programs, such as one that describes
// the picture. Only the first is decoded.
//
// # Exactness
//
// Where a stream has too few bits for a value it can ask for noise instead,
// and what noise that is differs between decoders. Here it depends on the
// packet, so that the same file always gives the same samples. A seek goes to
// the exact frame and gives the samples of reading up to there. The encoder's
// delay of 256 frames is left out when the container states it.
//
// # Damaged files
//
// Each packet has a checksum. When it is wrong a read returns an error that
// matches audio.ErrDamaged, once, silence takes the place of the packet, and
// the next read goes on. In a file where no checksum has been right so far
// they are ignored, since a few encoders write wrong ones.
//
// # Untrusted input
//
// Memory does not depend on what the file claims: a Reader has about 200 KB,
// and 50 KB more for each stream that adds channels, and media/mp4 and the
// other containers have limits of their own. A packet with a late time stands
// for up to 2^20 frames of silence, so a program that stores what it decodes
// needs its own limit.
//
// # What is not decoded
//
// Enhanced AC-3 can state that an attack should be repaired by repeating the
// sound from before it ("transient pre-noise processing"). That is read and
// left out: at worst, a soft hiss is heard for some milliseconds before a
// drum. Programs other than the first, and Atmos objects, are left out too.
// Enhanced AC-3 at half the usual rates gives an error that matches
// ErrUnsupported; the specification only hints at it, and no such file is
// known. AC-4 is another format.
//
// # Patents
//
// AC-3 is of 1992 and Enhanced AC-3 of 2004. The last patents on them that are
// listed publicly have ended, AC-3's in March 2017 and Enhanced AC-3's in
// January 2026. "Dolby" and "Dolby Digital" are trademarks, which a program
// may not use as its own without a licence. This is no legal advice.
//
// # Status
//
// Experimental: new in 1.3. It is written from the specification, ETSI TS 102
// 366, and compared with FFmpeg's decoder for files of FFmpeg's encoder and
// for random streams that use nearly every setting of both formats. Files
// from Dolby's own encoders have not been tried.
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
	// ErrUnsupported means a later version of the format, or Enhanced AC-3
	// at a sample rate of 24 kHz or less. It matches media.ErrUnsupported
	// and errors.ErrUnsupported.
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
