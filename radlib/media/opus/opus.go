// Package opus decodes Opus audio (RFC 6716 with the changes of RFC 8251)
// from .opus files, from tracks of WebM, Matroska and MP4 files, and from
// single packets of a network.
//
// It decodes speech (SILK), music (CELT) and both together, every bandwidth
// and frame size, mono, stereo and surround sound of up to 8 channels
// (RFC 7845). Lost packets are filled in with a continuation of the sound.
// In-band FEC is not used and ambisonics with a matrix are refused. There is
// no encoder.
//
// Reader is an audio.Decoder (package media/audio), so everything that
// takes an audio.Source can play or convert it: sys/sound plays it, and the
// filters of media/audio/dsp change its volume, speed or sample rate. Titles,
// cover art and other tags are read by media/tags. Decoder is for programs
// that get packets from elsewhere, such as RTP.
//
// # Quick start
//
//	f, err := os.Open("song.opus")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	r, err := opus.NewReader(f, nil)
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
//			continue // the next read has sound made up for what is lost
//		}
//		if err != nil {
//			return err
//		}
//		play(buf[:n]) // interleaved samples, about -1 to 1
//	}
//
// # Sample rate and loudness
//
// The samples always have 48 kHz, whatever the encoder was fed with. The rate
// that a file names for its source is for information only and is not given.
//
// Opus does not store samples but a spectrum with rounding errors, so loud
// music comes out a little above 1 or below -1. The samples are passed on as
// they are. dsp.Gain of media/audio/dsp has a limiter, and a conversion to
// integers must clip.
//
// The header can have an output gain, which the format wants every player to
// apply; Options.IgnoreGain leaves it out. The gains in the tags
// (R128_TRACK_GAIN and R128_ALBUM_GAIN) come on top of it. They are not
// applied: media/tags reads them.
//
// # Start and end
//
// What the encoder adds at the start and the end is cut, so the samples line
// up with those that were encoded and albums play without gaps. This needs
// what the container says about it: Matroska and MP4 files round the end to
// their own unit of time, often a millisecond.
//
// # Radio stations and other chained files
//
// In a chained Ogg file one stream follows another. Radio stations begin a
// new one with each song. A Reader ends with io.EOF where the second begins,
// unless Options.Chained is set.
//
// # Channels
//
// The order of the channels is that of audio.Layout, not that of the packets.
// Streams that name no layout (mapping families 2 and 255) have the order of
// the file and no Layout, among them ambisonics. Ambisonics with a matrix
// (family 3) are refused with ErrUnsupported.
//
// # Lost and damaged packets
//
// When a page of an Ogg file or a packet is damaged or missing, a read
// returns an error that matches audio.ErrDamaged, and the reads after it go
// on. In the place of what is lost, a Reader puts a continuation of the last
// sound that fades out within half a second, as long as the gap is by the
// times of the container. The RFC leaves open how to do that, so here the
// output differs from other decoders. In Matroska and MP4 a gap is no damage:
// an encoder may leave out packets in a pause.
//
// A Decoder does not know what is missing; the program calls Conceal for it.
// The copies of lost packets that an encoder can put into the next one
// (in-band FEC) are not used.
//
// # Untrusted input
//
// The size of a packet limits what it can claim: it has 120 ms at most, and a
// Decoder keeps about 100 KB for each stream. A Reader keeps one packet and
// its sound, and what the reader of the container keeps. A file cannot have
// more than 255 channels. One byte can give 120 ms of silence, though, and a
// jump in the times of up to 2^20 samples, about 22 seconds, is filled in. So
// a program that stores what it decodes needs its own limit.
//
// What a Reader fills in for jumps in all, counted over all channels, is
// limited to 2^28 samples (47 minutes of stereo) and 8,192 more for each byte
// of the input read so far, more than the pauses and lost pages of a real
// recording take, even of a microphone that is muted for hours. A jump past that is left out: a read gives an error that
// matches audio.ErrDamaged and ErrTooLarge, and the reads after it go on with
// the packet behind the jump. SeekFrame starts the count again.
//
// An Ogg file with more than 32 MiB of headers is refused with ErrTooLarge.
// Random bytes decode to noise, in rare cases far over full scale, but never
// to NaN or infinity. These limits cannot be changed.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). It passes the test vectors of RFC 8251, and
// streams from libopus end every packet in the state that the decoder of
// RFC 6716 has there.
package opus

import (
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/internal/oggin"
)

// Errors returned, possibly wrapped. Damage inside the stream gives an
// error that matches audio.ErrDamaged instead.
var (
	// ErrFormat means that the input is not an Ogg file with an Opus
	// stream, or that the header of the stream is not valid.
	ErrFormat = errors.New("opus: not an Opus stream")
	// ErrUnsupported means that the header asks for something that this
	// package cannot do: a later version of the format, or ambisonics with
	// a matrix. It is also the error when the channels change in mid
	// stream. It matches media.ErrUnsupported and errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("opus: unsupported feature", media.ErrUnsupported)
	// ErrTooLarge means that an Ogg file has more than 32 MiB without
	// sound, such as headers without end. A read also gives it, together
	// with audio.ErrDamaged, for a gap that is not filled in since the file
	// is too small for so many (see "Untrusted input"). It matches
	// media.ErrTooLarge.
	ErrTooLarge = errs.Kind("opus: too large", media.ErrTooLarge)

	errChange      = fmt.Errorf("%w: the channels change", ErrUnsupported)
	errNotSeekable = errs.Kind("opus: input is not seekable", audio.ErrNotSeekable)
	errDamaged     = errs.Kind("opus: damaged data", audio.ErrDamaged)
	errPacket      = fmt.Errorf("%w: a packet cannot be decoded", errDamaged)
	errGap         = fmt.Errorf("%w: packets are missing", errDamaged)
	errLongGap     = errs.Kind("opus: damaged data: a gap is left out, the file is too small for so much", errors.Join(errDamaged, ErrTooLarge))
)

// Options are the options of NewReader and NewTrackReader. A nil *Options
// means the zero value.
type Options struct {
	// IgnoreGain leaves out the output gain, a change of the volume in the
	// header of the stream that every player should apply. Most files have
	// none.
	IgnoreGain bool

	// Chained makes the Reader go on with the next Opus stream of a chained
	// Ogg file, such as the next song of a radio station, instead of
	// returning io.EOF. A stream with other channels ends it with an error
	// that matches ErrUnsupported. Such a Reader has no Length. SeekFrame
	// works: it counts from the start of the first stream, and decodes what
	// lies before a stream that was not read yet.
	Chained bool
}

// Reader decodes an Opus stream. It implements audio.Decoder. Make one with
// NewReader or NewTrackReader; the zero value is not usable. Use it from one
// goroutine at a time.
type Reader struct {
	t      track
	opt    Options
	format audio.Format
	m      *multi
	pcm    []float32
	rest   []float32 // of pcm, still to give out
	lost   int64     // samples to fill in before the next packet
	held   bool      // the next packet is already in t.packet
	err    error
}

var _ audio.Decoder = (*Reader)(nil)

// NewReader reads the headers of the Ogg Opus file (.opus) that begins at r's
// current position, and returns a Reader for its first Opus stream. If r is
// an io.ReadSeeker that can seek, SeekFrame works and Length is known.
//
// The Reader does not close r. NewReader returns an error that matches
// ErrFormat, ErrUnsupported or ErrTooLarge, or the error of r.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	d, err := oggin.NewReader(r)
	switch {
	case err == nil:
	case oggin.IsTooLarge(err):
		return nil, fmt.Errorf("%w: %w", ErrTooLarge, err)
	case oggin.IsFormat(err):
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	default:
		return nil, fmt.Errorf("opus: %w", err)
	}
	return NewTrackReader(d, 0, opt)
}

// NewTrackReader returns a Reader for the track of a container with the
// Track.ID id, or for its first Opus track if id is 0. The container can be a
// matroska.Reader (.mka, .webm), mp4.Reader or ogg.Reader. d must be at its
// start, and other packets that the Reader comes across are lost, so d should
// have no other reader. If Ogg or Matroska gives a duration, the first packet
// is read here, since Length depends on it. SeekFrame works if d is a
// media.Seeker whose input can seek.
//
// It returns an error that matches ErrFormat when there is no such track or
// its header is broken, or one that matches ErrUnsupported.
func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	var t *media.Track
	tracks := d.Tracks()
	for i := range tracks {
		if x := &tracks[i]; id == 0 && x.Codec == media.CodecOpus || id != 0 && x.ID == id {
			t = x
			break
		}
	}
	switch {
	case t == nil && id == 0:
		return nil, fmt.Errorf("%w: no Opus track", ErrFormat)
	case t == nil:
		return nil, fmt.Errorf("%w: no track %d", ErrFormat, id)
	case t.Codec != media.CodecOpus:
		return nil, fmt.Errorf("%w: the track has the codec %q", ErrFormat, t.Codec)
	}
	h, err := parseHead(t.CodecPrivate)
	if err != nil {
		return nil, err
	}
	r := &Reader{t: track{dm: d, known: len(tracks)}}
	if opt != nil {
		r.opt = *opt
	}
	r.t.chained = r.opt.Chained
	r.format = audio.Format{SampleRate: SampleRate, Channels: h.channels, Layout: h.layout}
	r.t.add(t, h)
	r.use(h)
	if r.t.late && r.t.length > 0 {
		r.t.peek() // the length counts from the first packet; an error comes again
	}
	return r, nil
}

// use makes a decoder for the stream with the header h.
func (r *Reader) use(h *head) {
	r.m = newMulti(h, r.m)
	if r.opt.IgnoreGain {
		r.m.gain = 1
	}
}

// Format describes the samples: 48 kHz, whatever the rate of the source was.
// BitsPerSample is 0, since Opus has no such size.
func (r *Reader) Format() audio.Format { return r.format }

// Length returns the length of the stream in frames, or -1 if it is not
// known: the container does not say, as an Ogg file whose input cannot seek,
// or Options.Chained is set.
func (r *Reader) Length() int64 {
	if r.opt.Chained {
		return -1
	}
	return r.t.length
}

// ReadFloat32 implements audio.Source. Samples can be a little outside of -1
// to 1. A read that gives an error that matches audio.ErrDamaged can be
// followed by another one, which goes on with sound made up for what is lost.
func (r *Reader) ReadFloat32(dst []float32) (n int, err error) {
	channels := r.format.Channels
	if len(dst) < channels {
		return 0, io.ErrShortBuffer
	}
	for len(r.rest) == 0 {
		if r.err != nil {
			return 0, r.err
		}
		if err := r.next(); errors.Is(err, errDamaged) {
			return 0, err
		} else if err != nil {
			r.err = err
			r.rest = nil
		}
	}
	n = copy(dst[:len(dst)-len(dst)%channels], r.rest)
	r.rest = r.rest[n:]
	return n, nil
}

// next decodes the next packet, or a part of what is missing, to r.rest,
// which is empty if nothing of it is to be heard.
func (r *Reader) next() error {
	if r.lost > 0 {
		n := min(r.lost, 960)
		r.lost -= n
		pcm := r.room(int((n + 119) / 120 * 120))
		r.m.conceal(pcm)
		r.give(pcm[:int(n)*r.format.Channels], n)
		return nil
	}
	if !r.held {
		linked, err := r.t.next()
		if err != nil {
			if errors.Is(err, errDamaged) {
				r.lost = r.t.missing
			}
			if err == errNext {
				err = io.EOF
			}
			return err
		}
		if linked {
			h := r.t.link().head
			if h.channels != r.format.Channels || h.layout != r.format.Layout {
				return errChange
			}
			r.use(h)
		} else if r.lost = r.t.gap(); r.lost > 0 {
			r.held = true
			if !r.t.gaps.Fill(r.lost, r.format.Channels) {
				r.lost = 0
				r.t.close()
				return errLongGap
			}
			if r.t.exact {
				return errGap
			}
			return nil
		}
	}
	r.held = false
	size := r.m.parse(r.t.packet)
	if size == 0 {
		r.lost = r.t.missing
		return errPacket
	}
	pcm := r.room(size)
	good := r.m.decode(pcm)
	r.t.size = int64(size)
	r.give(pcm, r.t.used(int64(size)))
	if !good {
		return errPacket // the next read gives r.rest
	}
	return nil
}

// room returns space for n samples of each channel.
func (r *Reader) room(n int) []float32 {
	if n *= r.format.Channels; cap(r.pcm) < n {
		r.pcm = make([]float32, n)
	}
	return r.pcm[:n]
}

// give makes the first n frames of pcm the next to give out, less those from
// before the start or the goal of a seek.
func (r *Reader) give(pcm []float32, n int64) {
	from := min(max(r.t.from-r.t.at, 0), n)
	r.t.at += n
	c := int64(r.format.Channels)
	r.rest = pcm[from*c : n*c]
}

// SeekFrame implements audio.Decoder. The decoder begins 80 ms before the
// frame, as the format wants it, so that the samples from there on are nearly
// the same as without the seek. A position past the end is the end. It
// returns an error that matches audio.ErrNotSeekable, and changes nothing,
// when the input cannot seek. A negative frame is an error and changes nothing
// either.
func (r *Reader) SeekFrame(frame int64) error {
	if _, ok := r.t.dm.(media.Seeker); ok && frame < 0 {
		return errors.New("opus: negative frame")
	}
	frame = min(frame, maxSeek)
	err := r.t.seek(frame)
	if h := r.t.link().head; err == nil && (h.channels != r.format.Channels || h.layout != r.format.Layout) {
		err = errChange
	}
	if err != nil {
		if !errors.Is(err, errNotSeekable) {
			r.err, r.rest, r.lost, r.held = err, nil, 0, false
		}
		return err
	}
	r.err, r.rest, r.lost, r.held = nil, nil, 0, false
	r.t.gaps.Reset()
	r.use(r.t.link().head)
	return nil
}
