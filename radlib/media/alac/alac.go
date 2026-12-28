// Package alac decodes Apple Lossless (ALAC): .m4a and .caf files, and
// tracks of MP4, QuickTime, Matroska and Core Audio Format files.
//
// It decodes the whole format: samples of 16, 20, 24 and 32 bits, 1 to 8
// channels, every sample rate and packets of any size up to 65,536 frames.
// The samples are exactly those that were encoded, and so is a seek. There is
// no encoder.
//
// Reader is an audio.Decoder and audio.IntSource (package media/audio), so
// everything that takes an audio.Source can play or convert it: sys/sound
// plays it, and the filters of media/audio/dsp change its volume, speed or
// sample rate. Titles, cover art and other tags are read by media/tags.
//
// # Quick start
//
//	f, err := os.Open("song.m4a")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	r, err := alac.NewReader(f, nil)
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
//		play(buf[:n]) // interleaved samples, -1 to 1
//	}
//
// An .m4a file holds Apple Lossless or AAC. For one with AAC, NewReader
// returns an error that matches ErrFormat; package media/aac reads it.
//
// # Damaged files
//
// Packets have no checksum, so damage shows only when a packet does not fit
// its own rules. Then a read returns an error that matches
// audio.ErrDamaged, once, silence takes the place of the packet, and the next
// read goes on. Damage that still fits the rules is noise until the end of
// the packet, about a tenth of a second.
//
// # Untrusted input
//
// Memory does not depend on what the file claims: a Reader has at most about
// 5 MB, and media/mp4 and the other containers have limits of their own. A
// packet of some 20 bytes can stand for 65,536 frames of silence, and one with
// a later time for 2^20, so a program that stores what it decodes needs its
// own limit.
//
// # Status
//
// Experimental: new in 1.3. It is compared with FFmpeg, and with the sound
// that went in, for files that FFmpeg's encoder writes, and in every other
// part of the format with streams of an encoder in the tests. Files of 20
// and 32 bits and of more than two channels from Apple's own programs have
// not been tried.
package alac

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
	// ErrFormat means that the input is not a file with Apple Lossless
	// sound, or that its setup data is wrong.
	ErrFormat = errors.New("alac: not an Apple Lossless file")
	// ErrUnsupported means a version, a sample size or a number of channels
	// that the format does not define. It matches media.ErrUnsupported and
	// errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("alac: unsupported feature", media.ErrUnsupported)
	// ErrTooLarge means packets of more than 65,536 frames, or a file over a
	// limit of its container. It matches media.ErrTooLarge.
	ErrTooLarge = errs.Kind("alac: too large", media.ErrTooLarge)

	errNotSeekable = errs.Kind("alac: input is not seekable", audio.ErrNotSeekable)
	errDamaged     = errs.Kind("alac: damaged data", audio.ErrDamaged)
)

// Options are the options of NewReader and NewTrackReader. There are none
// yet; pass nil.
type Options struct{}

// Reader decodes an Apple Lossless track. It implements audio.Decoder and
// audio.IntSource. Make one with NewReader or NewTrackReader; the zero value
// is not usable. Use it from one goroutine at a time.
type Reader struct {
	p   *pktdec.Reader
	dec *decoder
	f   audio.Format

	off, n int  // frames of dec.pcm: given out, and in it
	silent bool // instead of dec.pcm
}

var (
	_ audio.Decoder   = (*Reader)(nil)
	_ audio.IntSource = (*Reader)(nil)
)

// NewReader opens an .m4a, .mp4, .mov or .caf file and returns a Reader for
// its first Apple Lossless track. The file begins at r's current position. If
// r is an io.ReadSeeker that can seek, SeekFrame works; otherwise the file has
// to have its tables in front, as those for the web do.
//
// The Reader does not close r. NewReader returns an error that matches
// ErrFormat, ErrUnsupported or ErrTooLarge, or the error of r. For other
// containers and tracks there is NewTrackReader.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	f := pktdec.Input(r, 8)
	if f.Err != nil {
		return nil, fmt.Errorf("alac: %w", f.Err)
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
		return nil, fmt.Errorf("alac: %w", err)
	}
	return NewTrackReader(d, 0, opt)
}

// NewTrackReader returns a Reader for an Apple Lossless track of a container
// opened with media/mp4, media/caf or media/matroska. id is the Track.ID, or 0
// for the first such track. SeekFrame works when d is a media.Seeker that can
// seek.
//
// Frames that the container hides at the start (Track.CodecDelay) and, if it
// says so (Track.ExactEnd), at the end are left out. A jump in the times of
// the packets stands for lost ones and is reported as damage. Length is
// Track.Duration, or -1.
//
// The Reader calls d.ReadPacket and drops the packets of other tracks;
// NewTrackReader reads up to the first packet of the track. To decode several
// tracks of one file, give each decoder a Demuxer of your own that hands out
// the packets of its track.
//
// It returns an error that matches ErrFormat when there is no such track or no
// packet in it, one that matches ErrUnsupported or ErrTooLarge as for
// NewReader, or the error of d.
func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	t := pktdec.Track(d, id, media.CodecALAC)
	if t == nil {
		return nil, fmt.Errorf("%w: no Apple Lossless track", ErrFormat)
	}
	c, err := parseConfig(t.CodecPrivate)
	if err != nil {
		return nil, err
	}
	p, err := pktdec.Open(d, *t)
	if err == io.EOF {
		return nil, fmt.Errorf("%w: no sound in the track", ErrFormat)
	} else if err != nil {
		return nil, fmt.Errorf("alac: %w", err)
	}
	r := &Reader{p: p, dec: newDecoder(c)}
	r.f = audio.Format{SampleRate: c.rate, Channels: c.channels, Layout: layouts[c.channels], BitsPerSample: c.depth}
	p.Start(r.dec, pktdec.Config{Name: "alac", Rate: c.rate, Channels: c.channels, Size: c.frames, Damaged: errDamaged, NotSeekable: errNotSeekable})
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

// next makes sure that there are frames to give out, for a read of size
// samples, and returns how many.
func (r *Reader) next(size int) (int, error) {
	if size < r.f.Channels {
		return 0, io.ErrShortBuffer
	}
	if r.off == r.n {
		lo, hi, silent, err := r.p.Next()
		if err != nil {
			return 0, err
		}
		r.off, r.n, r.silent = lo, hi, silent
	}
	return min(r.n-r.off, size/r.f.Channels), nil
}

// take returns the samples of the next n frames.
func (r *Reader) take(n int) []int32 {
	s := r.dec.pcm[r.off*r.f.Channels : (r.off+n)*r.f.Channels]
	r.off += n
	return s
}

// ReadFloat32 implements audio.Source. A read gives the samples of one packet
// at most, usually 4,096 frames.
func (r *Reader) ReadFloat32(dst []float32) (int, error) {
	n, err := r.next(len(dst))
	if err != nil {
		return 0, err
	}
	src := r.take(n)
	dst = dst[:len(src)]
	if r.silent {
		clear(dst)
		return len(dst), nil
	}
	scale := 1 / float32(int64(1)<<(r.f.BitsPerSample-1))
	for i, v := range src {
		dst[i] = float32(v) * scale
	}
	return len(dst), nil
}

// ReadInt32 implements audio.IntSource.
func (r *Reader) ReadInt32(dst []int32) (int, error) {
	n, err := r.next(len(dst))
	if err != nil {
		return 0, err
	}
	src := r.take(n)
	if r.silent {
		clear(dst[:len(src)])
		return len(src), nil
	}
	return copy(dst, src), nil
}
