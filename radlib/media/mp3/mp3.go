// Package mp3 decodes MPEG audio: Layers I, II and III (.mp1, .mp2 and
// .mp3 files) of MPEG-1 (ISO 11172-3) and MPEG-2 (ISO 13818-3), and Layer
// III of the unofficial MPEG-2.5, from such files and from tracks of
// Matroska and MP4 files.
//
// It decodes every sample rate from 8 to 48 kHz, constant and variable bit
// rates, the free format, mono, and stereo in all its codings. Its output
// is as exact as the standard asks of a "full accuracy" decoder, in
// float32 and without dither. Layers I and II of MPEG-2.5, which no
// standard describes, are refused with ErrUnsupported, as are the channels
// of MPEG-2 beyond the first two, which are not looked for: such a file
// plays in stereo. There is no encoder.
//
// Reader is an audio.Decoder (package media/audio), so everything that
// takes an audio.Source can play or convert it: sys/sound plays it, and the
// filters of media/audio/dsp change its volume, speed or sample rate.
// Titles, cover art and other tags are read by media/tags.
//
// # Quick start
//
//	f, err := os.Open("song.mp3")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	r, err := mp3.NewReader(f, nil)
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
//			continue // a few hundredths of a second are lost
//		}
//		if err != nil {
//			return err
//		}
//		play(buf[:n]) // interleaved samples, about -1 to 1
//	}
//
// # Loud files
//
// MP3 does not store samples but a spectrum with rounding errors, so music
// mastered up to full scale comes out a little above 1 or below -1. The
// samples are passed on as they are. dsp.Gain of media/audio/dsp has a
// limiter, and a conversion to integers must clip.
//
// # Start and end
//
// An encoder adds silence at the start and the end. LAME, FFmpeg and
// others write how much into the first frame, the "LAME header" of an Info
// or Xing frame. The Reader cuts exactly that, so the samples line up with
// those that were encoded and albums play without gaps. In a file without
// such a header nothing is cut: the first about 1,105 samples (from the
// encoder and the decoder together) and up to 2,000 at the end are extra,
// as in other decoders. The Info frame itself is never played, also not
// that of a VBRI header, whose delay is not used, nor is iTunes' own
// comment "iTunSMPB". Files of Layers I and II have no such header, so
// nothing is cut: the first 481 samples of what an encoder was given come
// out as its delay.
//
// Files put one behind another play as one, each cut by its own header.
//
// # Mono and stereo
//
// The first frame says how many channels the stream has. The standard lets
// frames change between mono and stereo; mono frames in a stereo stream are
// given to both channels, and stereo frames in a mono stream are mixed to
// one. A change of the sample rate, of the MPEG version or of the layer
// ends the stream with ErrUnsupported.
//
// # Damaged files
//
// When a frame is damaged, or something that is no audio lies between two,
// a read returns an error that matches audio.ErrDamaged and the next read
// goes on. What is lost fades to silence of the same length, as far as
// that can be known: frames have no numbers, so for lost bytes the length
// is estimated from the mean size of the last frames. A checksum is only
// relied on when that of the first frame is right, since some encoders
// write wrong ones. Damaged data without a checksum can look right and be
// far too loud: half a frame or so that goes over 64 times full scale is
// silent and reported as well. Tags between frames are no damage. A stream that begins in the
// middle, such as a radio station, is silent for the first frames, which
// need data of earlier ones.
//
// # Untrusted input
//
// Memory does not depend on what the file claims: a Reader keeps some
// frames (of at most 6 KiB) and, when the input can seek, an index of at
// most about 2 MB. A file that has no frames is refused after
// Options.MaxJunk bytes, and a stream ends when none comes for 256 MiB. One
// byte of a file gives at most about 40 samples per channel. In a track it
// is the times of the packets that count: a jump of up to 2^20 samples,
// about 24 seconds, is filled with silence, for each packet however small.
// So a program that stores what it decodes needs its own limit.
//
// Files of another kind are refused: a WAVE file unless it says that it
// holds MPEG audio, and data in which something looks like a few frames by
// chance. The frames have to begin at the start, behind tags and zeros at
// most, or six have to follow each other. The free format and Layer I are
// found only at the start.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). It meets the accuracy limits of the ISO
// conformance streams for Layer III and agrees with FFmpeg on files from
// LAME and on random streams that use every feature. Two things that no
// known encoder writes could not be checked, since other decoders do not
// support them or disagree: mixed blocks at 8 kHz, and mixed blocks with
// intensity stereo in MPEG-2. Layers I and II agree with FFmpeg on files
// from its Layer II encoder and on random streams of both layers that use
// every bit allocation; there is no other encoder for Layer I, and the ISO
// conformance streams for these layers have not been run.
package mp3

import (
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// Errors returned, possibly wrapped. Damage inside the stream gives an
// error that matches audio.ErrDamaged instead.
var (
	// ErrFormat means that the input is not MPEG audio, or that no frame was
	// found within Options.MaxJunk bytes.
	ErrFormat = errors.New("mp3: not an MP3 stream")
	// ErrUnsupported means that the input is MPEG audio of Layer I or II
	// at the rates of MPEG-2.5, or that the sample rate, the MPEG version or
	// the layer changes in mid stream. It matches
	// media.ErrUnsupported and errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("mp3: unsupported feature", media.ErrUnsupported)

	errLayer25     = fmt.Errorf("%w: MPEG-2.5 audio Layer I or II", ErrUnsupported)
	errChange      = fmt.Errorf("%w: the sample rate, the MPEG version or the layer changes", ErrUnsupported)
	errNotSeekable = errs.Kind("mp3: input is not seekable", audio.ErrNotSeekable)
	errDamaged     = errs.Kind("mp3: damaged data", audio.ErrDamaged)
	errGap         = fmt.Errorf("%w: no frame where one should begin", errDamaged)
	errFrame       = fmt.Errorf("%w: a frame cannot be decoded", errDamaged)
)

// DefaultMaxJunk is the default of Options.MaxJunk for input that does not
// begin with an ID3 tag: 256 KiB.
const DefaultMaxJunk = 256 << 10

// Options are the options of NewReader and NewTrackReader. A nil
// *Options means the zero value.
type Options struct {
	// MaxJunk is how many bytes NewReader looks through for the first
	// frame before it gives up with ErrFormat. Tags at the start do not
	// count, nor do up to 16 MiB of zero bytes. Zero or less means
	// DefaultMaxJunk, but 16 MiB for input that begins with an ID3v2 tag:
	// that is MP3 in all likelihood, and some tags are longer than they
	// say. NewTrackReader does not use it.
	MaxJunk int
}

// Reader decodes a stream of MPEG audio, of any layer. It implements
// audio.Decoder. Make one with
// NewReader or NewTrackReader; the zero value is not usable. Use it from
// one goroutine at a time.
type Reader struct {
	w     walker
	track *track // set when the frames come from a container
	dec   decoder
	f     audio.Format
	crc   bool // checksums are right in this stream

	held    bool // first is the next step
	first   step
	off, n  int   // samples per channel: given out of dec.pcm, and in it
	lost    bool  // the last frame was damaged, and that was reported
	pending error // returned by the next read, once
	err     error // returned by reads once the current frame is used up

	index  index
	end    int64 // the position of the end, if ended is set
	ended  bool
	length int64 // -1 if unknown
}

var _ audio.Decoder = (*Reader)(nil)

// NewReader finds the first frame of an MPEG audio stream and returns a Reader at
// its first sample. The stream begins at r's current position. If r is an
// io.ReadSeeker that can seek, SeekFrame works and Length is known.
//
// The Reader does not close r. NewReader returns an error that matches
// ErrFormat or ErrUnsupported, or the error of r. To tell MPEG audio from
// noise it reads up to six frames, about a sixth of a second, before it
// returns.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	d := &Reader{length: -1}
	d.w.in.src = r
	if rs, ok := r.(io.ReadSeeker); ok {
		if base, err := rs.Seek(0, io.SeekCurrent); err == nil {
			if d.w.end, err = rs.Seek(0, io.SeekEnd); err == nil {
				if _, err = rs.Seek(base, io.SeekStart); err != nil {
					return nil, fmt.Errorf("mp3: %w", err)
				}
				d.w.rs = rs
				d.w.in.base = base
			}
		}
	}
	maxJunk := 0
	if opt != nil {
		maxJunk = opt.MaxJunk
	}
	if err := d.w.start(maxJunk); err != nil {
		return nil, err
	}
	begin := d.w.place
	if d.w.rs != nil {
		d.index.add(begin)
	}
	s, err := d.w.next()
	if err != nil {
		return nil, err
	}
	d.init(s)
	d.measure(begin.off)
	return d, nil
}

// init sets what follows from the first frame.
func (d *Reader) init(s step) {
	d.dec.t = getTables()
	d.first, d.held = s, true
	h := &s.h
	if s.last { // nothing but an Info frame
		h = &d.w.h
	}
	d.f = audio.Format{SampleRate: h.rate, Channels: 2, Layout: audio.Stereo}
	if h.mono {
		d.f.Channels, d.f.Layout = 1, audio.Mono
	}
	d.crc = s.data != nil && h.crc && h.crcOK(s.data)
}

// measure sets length from the Info frame, when that is right about the
// size of the file. first is where the stream begins.
func (d *Reader) measure(first int64) {
	i := &d.w.info
	if i.frames == 0 || i.bytes > 0 && i.frames > i.bytes/minFrame {
		return
	}
	if off := d.w.end - first - i.bytes; d.w.rs != nil && (off < -4096 || off > 4096) {
		return // cut off, or another file follows, or the size is not known
	}
	d.length = i.frames * int64(d.w.h.samples)
	if i.gapless {
		d.length -= int64(i.delay + i.pad)
	}
}

// Format describes the samples. BitsPerSample is 0, as for every lossy
// format.
func (d *Reader) Format() audio.Format { return d.f }

// Length returns the number of samples per channel. It takes the number
// from the Xing, Info or VBRI header if there is one and the size it
// states is that of the file. Otherwise, if the input can seek, the first
// call reads through the file and counts the frames, which takes some tens
// of milliseconds per hour of music plus the time to read it. It is -1 for
// other streams, and when the file cannot be read; the next call tries
// again.
//
// That count moves the input and puts it back, so like a read it must not
// run while another goroutine uses the Reader. Call Length before the
// Reader goes to a sound.Player, or in the Player's Do.
//
// For a track Length is the length that the container states. Depending on
// the file that includes the time at which the track begins, and samples
// that are hidden only by a LAME header.
func (d *Reader) Length() int64 {
	if d.length < 0 && d.w.rs != nil {
		d.length = d.count()
	}
	return d.length
}

// ReadFloat32 implements audio.Source. A read gives samples of one frame
// at most: 1,152 per channel, 576 for Layer III below 32 kHz, and 384 for
// Layer I.
func (d *Reader) ReadFloat32(dst []float32) (int, error) {
	size := len(dst) / d.f.Channels
	if size < 1 {
		return 0, io.ErrShortBuffer
	}
	if err := d.pending; err != nil {
		d.pending = nil
		return 0, err
	}
	for d.off == d.n { // a frame can be hidden as a whole
		if d.err != nil {
			return 0, d.err
		}
		if err := d.next(); err != nil {
			return 0, err
		}
	}
	n := min(d.n-d.off, size)
	src := d.dec.pcm[2*d.off : 2*(d.off+n)]
	d.off += n
	if d.f.Channels == 2 {
		return copy(dst, src), nil
	}
	dst = dst[:n]
	for i := range dst {
		dst[i] = src[2*i]
	}
	return n, nil
}

// next decodes the next frame.
func (d *Reader) next() error {
	s, err := d.step()
	if err != nil {
		d.err = err
		return err
	}
	return d.take(s)
}

// step finds the next frame.
func (d *Reader) step() (step, error) {
	if d.held {
		d.held = false
		return d.first, nil
	}
	if d.track != nil {
		return d.track.next(&d.w)
	}
	if d.w.rs != nil {
		d.index.add(d.w.place)
	}
	s, err := d.w.next()
	if s.last && d.w.rs != nil {
		d.end, d.ended = d.w.pos, true
	}
	return s, err
}

// take decodes the frame of s and reports damage, but not again for every
// frame that suffers from the same.
func (d *Reader) take(s step) error {
	if s.last {
		d.err = io.EOF
		if s.lost && !d.lost {
			return errGap
		}
		return io.EOF
	}
	good := d.decode(&s)
	d.off, d.n = s.lo, s.hi
	before := d.lost
	d.lost = !good
	switch {
	case s.lost && !before:
		return errGap
	case !good && !before && !s.lost:
		return errFrame
	}
	return nil
}

// decode puts the samples of s in dec.pcm. It returns false when a part of
// them is missing.
func (d *Reader) decode(s *step) bool {
	if s.lost {
		d.dec.tear()
	}
	good := s.flush
	if s.data == nil {
		good = d.dec.silence(&s.h) && good
	} else {
		good = d.dec.frame(&s.h, s.data, d.crc)
	}
	if d.f.Channels == 1 && s.data != nil && !s.h.mono {
		pcm := d.dec.pcm[:2*s.h.samples]
		for i := 0; i < len(pcm); i += 2 {
			pcm[i] = pcm[i]*0.5 + pcm[i+1]*0.5
		}
	}
	return good
}
