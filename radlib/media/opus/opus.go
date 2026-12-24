package opus

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

var (
	// ErrFormat means that the input is not an Ogg file with an Opus
	// stream, or that the header of the stream is not valid.
	ErrFormat = errors.New("opus: not an Opus stream")
	// ErrUnsupported means that the header asks for something that this
	// package cannot do: a later version of the format, or ambisonics with
	// a matrix. It is also the error when the channels change in mid
	// stream. It matches media.ErrUnsupported and errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("opus: unsupported feature", media.ErrUnsupported)

	errChange      = fmt.Errorf("%w: the channels change", ErrUnsupported)
	errNotSeekable = errs.Kind("opus: input is not seekable", audio.ErrNotSeekable)
	errDamaged     = errs.Kind("opus: damaged data", audio.ErrDamaged)
	errPacket      = fmt.Errorf("%w: a packet cannot be decoded", errDamaged)
	errGap         = fmt.Errorf("%w: packets are missing", errDamaged)
)

// Options are the options of NewReader and NewTrackReader. A nil *Options
// means the zero value.
type Options struct {
	// IgnoreGain leaves out the output gain, a change of the volume in the
	// header of the stream that every player should apply. Most files have
	// none.
	IgnoreGain bool
}

// maxPacketBytes is the most bytes that a packet of an Ogg file can have. A
// packet of 120 ms has 8 KiB for each stream at most, without padding.
const maxPacketBytes = 4 << 20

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

// NewReader reads the headers of an Ogg Opus file (.opus) and returns a
// Reader for its first Opus stream. If r is an io.ReadSeeker, which must be
// at the start of the file, SeekFrame and Length work.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	var magic [4]byte
	n, err := io.ReadFull(r, magic[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, fmt.Errorf("opus: %w", err)
	}
	if string(magic[:n]) != "OggS" {
		return nil, fmt.Errorf("%w: not an Ogg file", ErrFormat)
	}
	src := r
	if rs, ok := r.(io.ReadSeeker); !ok {
		src = io.MultiReader(bytes.NewReader(magic[:]), r)
	} else if _, err := rs.Seek(int64(-n), io.SeekCurrent); err != nil {
		src = io.MultiReader(bytes.NewReader(magic[:]), r)
	}
	d, err := ogg.NewReaderOptions(src, &ogg.ReaderOptions{MaxPacket: maxPacketBytes})
	switch {
	case errors.Is(err, ogg.ErrFormat), errors.Is(err, ogg.ErrVersion), errors.Is(err, ogg.ErrTooLarge), errors.Is(err, io.ErrUnexpectedEOF):
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	case err != nil:
		return nil, fmt.Errorf("opus: %w", err)
	}
	for _, t := range d.Tracks() {
		if t.Codec == media.CodecOpus {
			d, err := NewTrackReader(d, t.ID, opt)
			if err == nil {
				d.t.chained = true
				d.t.known = len(d.t.dm.Tracks())
			}
			return d, err
		}
	}
	return nil, fmt.Errorf("%w: an Ogg file without an Opus stream", ErrFormat)
}

// NewTrackReader returns a Reader for the track with the number id of a
// container: matroska.Reader (.mka, .webm), mp4.Reader or ogg.Reader. The
// track must have media.CodecOpus. d must be at its start, and other packets
// that the Reader comes across are lost, so d should have no other reader.
// SeekFrame works if d is a media.Seeker whose input can seek.
func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	for _, t := range d.Tracks() {
		if t.ID != id {
			continue
		}
		if t.Codec != media.CodecOpus {
			return nil, fmt.Errorf("%w: the track has the codec %q", ErrFormat, t.Codec)
		}
		r := &Reader{t: track{dm: d}}
		if opt != nil {
			r.opt = *opt
		}
		h, err := parseHead(t.CodecPrivate)
		if err != nil {
			return nil, err
		}
		r.t.add(&t, h)
		r.use(h)
		r.format = audio.Format{SampleRate: SampleRate, Channels: h.channels, Layout: h.layout}
		return r, nil
	}
	return nil, fmt.Errorf("%w: no track %d", ErrFormat, id)
}

// use makes a decoder for the stream with the header h.
func (r *Reader) use(h *head) {
	r.m = newMulti(h)
	if r.opt.IgnoreGain {
		r.m.gain = 1
	}
}

// Format describes the samples: 48 kHz, whatever the rate of the source was.
// BitsPerSample is 0, since Opus has no such size.
func (r *Reader) Format() audio.Format { return r.format }

// Length returns the length of the stream in frames, or -1 if it is not
// known: the input cannot seek, or the container does not say. In a file of
// several streams one behind another it is the length of the first one.
func (r *Reader) Length() int64 { return r.t.length }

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
// the same as without the seek.
func (r *Reader) SeekFrame(frame int64) error {
	frame = max(frame, 0)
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
	r.use(r.t.link().head)
	return nil
}
