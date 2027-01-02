package wav

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/internal/adpcm"
	"git.radon.win/radon/radgo/radlib/media/internal/gaplimit"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

// NewTrackReader returns a Reader for a track of uncompressed sound, G.711
// or ADPCM of a container opened with media/matroska, media/mp4 (MP4 and
// MOV), media/caf or media/avi: a track of codec media.CodecPCM; of "alaw"
// or "ulaw", as MOV, CAF and AVI name A-law and mu-law; of "ima4",
// "ms\x00\x02" or "ms\x00\x11", as MOV and CAF name QuickTime's IMA,
// Microsoft's and IMA ADPCM; of "wave:0x0002" or "wave:0x0011", as AVI
// names the last two; or of "A_MS/ACM" with one of these formats, as
// Matroska does. id is the Track.ID, or 0 for the first such track. SeekFrame works when d is a media.Seeker that can seek. The
// layout of the channels is d's Layout(), if it has such a method, as a
// caf.Reader has, and otherwise the usual one for their number.
//
// Samples that the container hides at the start (Track.CodecDelay) are
// left out: position 0 is the first one after them. A jump in the times of
// the packets stands for lost ones: it is reported as damage, and silence
// takes its place. Where a container rounds times, as Matroska does, a
// position after a seek is exact if the packets are all of one size, and
// otherwise right to the rounding. Length is Track.Duration, or -1.
//
// The Reader calls d.ReadPacket and drops the packets of other tracks;
// NewTrackReader reads up to the first packet of the track. To decode
// several tracks of one file, give each decoder a Demuxer of your own that
// hands out the packets of its track.
//
// It returns an error that matches ErrFormat when there is no such track or
// no packet in it, one that matches ErrUnsupported for a sample size that
// this package does not have, ErrTooLarge for more than MaxChannels
// channels, or the error of d.
//
// Experimental: new in 1.3, ADPCM new in 1.5.
func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	var x *media.Track
	tracks := d.Tracks()
	for i := range tracks {
		if t := &tracks[i]; id == 0 && plain(t) || id != 0 && t.ID == id {
			x = t
			break
		}
	}
	switch {
	case x == nil && id == 0:
		return nil, fmt.Errorf("%w: no track of uncompressed sound", ErrFormat)
	case x == nil:
		return nil, fmt.Errorf("%w: no track %d", ErrFormat, id)
	case !plain(x):
		return nil, fmt.Errorf("%w: the track has the codec %q", ErrFormat, x.Codec)
	case x.Channels < 1 || x.SampleRate < 1 || x.SampleRate > math.MaxInt32 || x.Timescale < 1:
		return nil, fmt.Errorf("%w: %d channels at %d Hz", ErrFormat, x.Channels, x.SampleRate)
	case x.Channels > MaxChannels:
		return nil, fmt.Errorf("%w: %d channels", ErrTooLarge, x.Channels)
	}
	t := &track{dm: d, id: x.ID, scale: x.Timescale, rate: int64(x.SampleRate), next: -1}
	f := audio.Format{SampleRate: x.SampleRate, Channels: x.Channels, Layout: audio.DefaultLayout(x.Channels)}
	if l, ok := d.(interface{ Layout() audio.Layout }); ok {
		if layout := l.Layout(); layout.Channels() == x.Channels {
			f.Layout = layout
		}
	}
	r := &Reader{r: t, f: f, track: t, frames: -1, left: -1}
	codec := x.Codec
	if codec == codecACM {
		codec, _ = fromACM(x.CodecPrivate)
	}
	switch p := x.PCM; {
	case isADPCM(codec):
		dec, err := trackADPCM(codec, x)
		if err != nil {
			return nil, fmt.Errorf("%w: ADPCM with %d channels", ErrUnsupported, x.Channels)
		}
		r.enc, r.f.BitsPerSample, t.adpcm = encS16, 16, dec
	case codec == "alaw":
		r.enc, r.f.BitsPerSample, t.silent = encALaw, 16, 0xd5
	case codec == "ulaw":
		r.enc, r.f.BitsPerSample, t.silent = encMuLaw, 16, 0xff
	case p.Float && (p.BitsPerSample == 32 || p.BitsPerSample == 64):
		r.enc, r.f.BitsPerSample, r.f.Float = encF32, p.BitsPerSample, true
		if p.BitsPerSample == 64 {
			r.enc = encF64
		}
		t.swap = p.BigEndian
	case !p.Float && p.BitsPerSample >= 8 && p.BitsPerSample <= 32 && p.BitsPerSample%8 == 0:
		r.enc, r.f.BitsPerSample = encU8+encoding(p.BitsPerSample/8-1), p.BitsPerSample
		if p.BitsPerSample == 8 {
			t.silent, t.flip = 0x80, p.Signed
		} else {
			t.swap = p.BigEndian
		}
	default:
		return nil, fmt.Errorf("%w: samples of %d bits", ErrUnsupported, p.BitsPerSample)
	}
	t.width = r.enc.width()
	r.align = t.width * x.Channels
	r.buf = make([]byte, max(bufSize/r.align, 1)*r.align)
	t.align = r.align
	if t.scale < t.rate {
		t.tick = (t.rate + t.scale - 1) / t.scale
	}
	t.delay = min(max(x.CodecDelay, 0), maxFrames)
	if x.Duration > 0 && x.Duration/t.scale < maxFrames/t.rate {
		// Convert once: even one exact frame can be lost through nanoseconds.
		// The bound above keeps the quotient below maxFrames.
		hi, lo := bits.Mul64(uint64(x.Duration), uint64(t.rate))
		frames, _ := bits.Div64(hi, lo, uint64(t.scale))
		r.frames = int64(frames)
	}
	if err := t.packet(); err == io.EOF {
		return nil, fmt.Errorf("%w: no sound in the track", ErrFormat)
	} else if err != nil {
		return nil, fmt.Errorf("wav: %w", err)
	}
	t.zero = t.time
	t.unit = int64(len(t.rest) / t.align)
	t.next, t.skip = t.unit, t.delay
	return r, nil
}

// codecACM is Matroska's name for a format that a WAVE fmt chunk describes.
const codecACM = "A_MS/ACM"

// plain reports whether NewTrackReader plays the track.
func plain(t *media.Track) bool {
	codec := t.Codec
	if codec == codecACM {
		codec, _ = fromACM(t.CodecPrivate)
	}
	return codec == media.CodecPCM || codec == "alaw" || codec == "ulaw" || isADPCM(codec)
}

// fromACM returns the name of the format of a fmt chunk's body, if it is
// one that this package decodes and Matroska has no name of its own for.
func fromACM(b []byte) (string, bool) {
	if len(b) < 16 {
		return "", false
	}
	switch binary.LittleEndian.Uint16(b) {
	case tagALaw:
		return "alaw", true
	case tagMuLaw:
		return "ulaw", true
	case tagMSADPCM:
		return "ms\x00\x02", true
	case tagIMAADPCM:
		return "ms\x00\x11", true
	}
	return "", false
}

func isADPCM(codec string) bool {
	switch codec {
	case "ima4", "ms\x00\x02", "ms\x00\x11", "wave:0x0002", "wave:0x0011":
		return true
	}
	return false
}

// trackADPCM returns the decoder of an ADPCM track. CodecPrivate is the body
// of a fmt chunk, or from AVI only what follows its 18 bytes; a MOV or CAF
// file may have neither.
func trackADPCM(codec string, x *media.Track) (*adpcm.Decoder, error) {
	kind, extra, size := adpcm.QT, x.CodecPrivate, 0
	switch codec {
	case "ms\x00\x02", "wave:0x0002":
		kind = adpcm.MS
	case "ms\x00\x11", "wave:0x0011":
		kind = adpcm.IMA
	}
	if kind != adpcm.QT && (x.Codec == codecACM || strings.HasPrefix(x.Codec, "ms")) {
		if len(extra) >= 18 {
			// A packet can hold more than one block.
			size, extra = int(binary.LittleEndian.Uint16(extra[12:])), extra[18:]
		} else {
			extra = nil
		}
	}
	return adpcm.New(kind, x.Channels, size, extra)
}

const (
	// maxGap is the most silence that stands for lost packets, in frames.
	// A longer jump in the times is passed over.
	maxGap = 1 << 20
	// maxFrames is the longest delay that is heeded, more than a year.
	maxFrames = 1 << 45
)

var errDamaged = errs.Kind("wav: damaged data", audio.ErrDamaged)

// track gives the samples of the packets of a container as the bytes of a
// WAVE file: little-endian, 8 bits unsigned, whole frames.
type track struct {
	dm          media.Demuxer
	id          int
	scale, rate int64 // Track.Timescale and the sample rate
	tick        int64 // frames of one tick if times are rounded, else 0
	align       int   // bytes of a frame
	width       int   // bytes of a sample
	swap, flip  bool  // what to do with the bytes
	adpcm       *adpcm.Decoder
	silent      byte  // every byte of silence
	delay       int64 // frames hidden at the start
	zero        int64 // the time of the first packet
	unit        int64 // its frames

	rest    []byte // what is left of the current packet
	time    int64  // its time
	next    int64  // the frame behind it, or -1
	gap     int64  // frames of silence before rest
	skip    int64  // frames to drop
	damaged bool   // the gap has not been reported
	gaps    gaplimit.Limit
	buf     []byte // for packets whose bytes change
}

// Read implements io.Reader for Reader.fill, whose b has room for a frame.
func (t *track) Read(b []byte) (int, error) {
	b = b[:len(b)-len(b)%t.align]
	for {
		if t.damaged {
			t.damaged = false
			if t.gap > t.skip {
				return 0, errDamaged
			}
		}
		if t.gap > 0 {
			if n := min(t.skip, t.gap); n > 0 {
				t.skip, t.gap = t.skip-n, t.gap-n
				continue
			}
			n := int(min(t.gap, int64(len(b)/t.align)))
			for i := range b[:n*t.align] {
				b[i] = t.silent
			}
			t.gap -= int64(n)
			return n * t.align, nil
		}
		if len(t.rest) > 0 {
			if n := min(t.skip, int64(len(t.rest)/t.align)); n > 0 {
				t.skip, t.rest = t.skip-n, t.rest[int(n)*t.align:]
				continue
			}
			n := copy(b, t.rest)
			t.rest = t.rest[n:]
			return n, nil
		}
		before := t.next
		if err := t.packet(); err != nil {
			return 0, err
		}
		at := t.frame(t.time)
		if lost := at - before; before >= 0 && lost > 2*t.tick+t.rate/200 && lost <= maxGap && t.gaps.Fill(lost, t.align/t.width) {
			t.gap, t.damaged = lost, true
		}
		t.next = at + int64(len(t.rest)/t.align)
	}
}

// packet reads the next packet of the track that holds a frame into rest
// and time. An error that matches audio.ErrDamaged stands for one packet.
func (t *track) packet() error {
	for {
		p, err := t.dm.ReadPacket()
		if te := (*matroska.TrackError)(nil); errors.As(err, &te) {
			if te.Track == t.id {
				return fmt.Errorf("%w: %w", errDamaged, err)
			}
			continue
		}
		if err != nil {
			return err
		}
		t.gaps.Read(p.Pos, len(p.Data))
		if p.Track != t.id {
			continue
		}
		var data []byte
		if t.adpcm != nil {
			t.buf = t.adpcm.Append(t.buf[:0], p.Data)
			data = t.buf
		} else {
			data = p.Data[:len(p.Data)-len(p.Data)%t.align]
		}
		if len(data) == 0 {
			continue
		}
		if t.swap || t.flip {
			t.buf = append(t.buf[:0], data...)
			data = t.buf
			if t.flip {
				for i := range data {
					data[i] ^= 0x80
				}
			}
			if t.swap {
				for s := data; len(s) > 0; s = s[t.width:] {
					for i, j := 0, t.width-1; i < j; i, j = i+1, j-1 {
						s[i], s[j] = s[j], s[i]
					}
				}
			}
		}
		t.rest, t.time = data, p.PTS
		return nil
	}
}

// frame returns the number of the frame at a time, counted from the first
// packet.
func (t *track) frame(time int64) int64 {
	n := time - t.zero
	if t.scale != t.rate {
		n = int64(max(min(math.Round(float64(n)*float64(t.rate)/float64(t.scale)), 1<<62), -1<<62))
	}
	// A rounded time is that of a whole number of packets, if they are all
	// of one size.
	if t.tick > 0 && n > 0 {
		if whole := (n + t.unit/2) / t.unit * t.unit; max(whole-n, n-whole) <= t.tick {
			return whole
		}
	}
	return n
}

// seekTrack is SeekFrame for a track.
func (d *Reader) seekTrack(frame int64) error {
	t := d.track
	sk, ok := t.dm.(media.Seeker)
	if !ok {
		return errNotSeekable
	}
	if frame < 0 {
		return errors.New("wav: negative frame")
	}
	// Frames from the first packet; at most 68 years, so that times fit.
	goal := min(min(frame, math.MaxInt64/2)+t.delay, t.rate<<31)
	zero := media.ToDuration(t.zero, t.scale)
	floor := min(zero, 0)
	at, end := int64(0), false
	for early := 2 * t.tick; ; early = early*4 + t.rate {
		// Containers round times, and one may count the hidden samples or
		// not, so go back until the place is right.
		when := max(zero+media.ToDuration(goal-early, t.rate), floor)
		if early > 8*t.rate && early > goal/8 {
			when = floor
		}
		err := sk.Seek(t.id, when)
		if err != nil && when < 0 && !cannotSeek(err) {
			err = sk.Seek(t.id, 0) // it may refuse a time below 0
		}
		if err != nil {
			if cannotSeek(err) {
				return errNotSeekable
			}
			d.off, d.end, d.err = 0, 0, fmt.Errorf("wav: %w", err)
			return d.err
		}
		err = t.packet()
		for errors.Is(err, audio.ErrDamaged) || err == nil && t.frame(t.time) < 0 {
			err = t.packet() // d was not at its start for NewTrackReader
		}
		if err != nil && err != io.EOF {
			d.off, d.end, d.err = 0, 0, fmt.Errorf("wav: %w", err)
			return d.err
		}
		at, end = goal+1, err == io.EOF
		if !end {
			at = t.frame(t.time)
		}
		if at <= goal || when == floor {
			break
		}
	}
	t.gap, t.skip, t.damaged = 0, 0, false
	t.gaps.Reset()
	d.off, d.end, d.err = 0, 0, nil
	switch {
	case end:
		t.rest, t.next, d.err = nil, -1, io.EOF
	case at > goal:
		t.gap = min(at-goal, maxGap)
		t.next = at + int64(len(t.rest)/t.align)
	default:
		t.skip = goal - at
		t.next = at + int64(len(t.rest)/t.align)
	}
	return nil
}

// cannotSeek reports whether err, from the Seek of a demuxer, says that its
// input is not an io.ReadSeeker. The containers have no sentinel error for
// that, but the same words, and find it out before they do anything.
func cannotSeek(err error) bool {
	return strings.HasSuffix(err.Error(), "Seek needs an io.ReadSeeker")
}
