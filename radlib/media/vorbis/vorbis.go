// Package vorbis decodes Vorbis audio (the Vorbis I specification of
// Xiph.Org): .ogg and .oga files, and Vorbis tracks of Matroska and WebM
// files.
//
// It decodes the whole format: 1 to 255 channels, every sample rate, both
// kinds of floor and all kinds of residue, codebook and channel coupling.
// Its output is float32, without dither. Seeking is exact to the sample in
// Ogg files. There is no encoder.
//
// Reader is an audio.Decoder (package media/audio), so everything that
// takes an audio.Source can play or convert it: sys/sound plays it, and the
// filters of media/audio/dsp change its volume, speed or sample rate.
// Titles, cover art and other tags are read by media/tags.
//
// # Quick start
//
//	f, err := os.Open("song.ogg")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	r, err := vorbis.NewReader(f, nil)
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
//			continue // a part is lost, and silence takes its place
//		}
//		if err != nil {
//			return err
//		}
//		play(buf[:n]) // interleaved samples, about -1 to 1
//	}
//
// An .ogg file can also hold other codecs. For one without Vorbis, such as
// Opus or FLAC, NewReader returns an error that matches ErrFormat.
//
// # Samples
//
// Vorbis does not store samples but a spectrum with rounding errors, so
// music mastered up to full scale comes out a little above 1 or below -1.
// The samples are passed on as they are. dsp.Gain of media/audio/dsp has a
// limiter, and a conversion to integers must clip.
//
// Channels are in the order of Format.Layout, which is not the one Vorbis
// uses: the centre, for example, comes after front right. Streams of more
// than 8 channels have no layout and keep their order.
//
// An Ogg file says exactly where its sound begins and ends, so the samples
// line up with those that were encoded and albums play without gaps.
//
// # Radio stations and other chained files
//
// In a chained Ogg file one stream follows another. Radio stations begin a
// new one with each song. A Reader ends with io.EOF where the second begins,
// unless Options.Chained is set.
//
// # Damaged files
//
// media/ogg skips pages whose checksum is wrong. When a part of the file is
// lost in this way, or a packet cannot be decoded, a read returns an error
// that matches audio.ErrDamaged, once, and the next read goes on. The
// samples that are missing, up to about a million per channel at a time, are
// replaced by silence, so that later ones keep their time. A packet that was
// cut off gives what is left of it, as the format wants it, and is not
// reported. With Options.Chained, a stream whose headers are damaged is left
// out, and that is reported in the same way.
//
// # Untrusted input
//
// Memory does not depend on what the file claims: an open Reader has less than
// 60 MB for the largest setup that it accepts, and about 1 MB for a usual
// one. A setup header over 1 MiB, or one with more than 2^20 codebook
// entries, is refused with ErrTooLarge; those of known encoders are about a
// hundred times smaller. Of an Ogg file, media/ogg keeps the header packets
// too; NewReader refuses a file with more than 32 MiB of them.
//
// One byte can stand for 4,096 samples per channel, and one packet with a
// later time for 2^20 of silence, so a program that stores what it decodes
// needs its own limit. The silence of a Reader in all, counted over all
// channels, is limited to 2^28 samples (50 minutes of stereo at 44.1 kHz) and
// 8,192 more for each byte of the input read so far, far more than the lost
// parts of a real recording take. A gap past that is left out: a read gives
// an error that matches audio.ErrDamaged and ErrTooLarge, and the reads after
// it go on with the sound behind the gap. SeekFrame starts the count again.
// These limits cannot be changed.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Its samples agree with libvorbis and FFmpeg's own
// decoder, on files from the encoders of both and on Xiph.Org's test files.
package vorbis

import (
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/internal/gaplimit"
	"git.radon.win/radon/radgo/radlib/media/internal/oggin"
)

// Errors returned, possibly wrapped. Damage inside the stream gives an
// error that matches audio.ErrDamaged instead.
var (
	// ErrFormat means that the input is not an Ogg file, has no Vorbis
	// track, or that the headers of the track are broken.
	ErrFormat = errors.New("vorbis: not a valid Vorbis stream")
	// ErrUnsupported means that the stream is of a later version of the
	// format, or, with Options.Chained, that the sample rate or the number
	// of channels changes. It matches media.ErrUnsupported and
	// errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("vorbis: unsupported feature", media.ErrUnsupported)
	// ErrTooLarge means that the headers are larger than the limits in the
	// package documentation. A read also gives it, together with
	// audio.ErrDamaged, for a gap that is not filled in since the file is
	// too small for so much silence. It matches media.ErrTooLarge.
	ErrTooLarge = errs.Kind("vorbis: too large", media.ErrTooLarge)

	errSetupEnd    = badSetup("a header ends too early")
	errBooks       = fmt.Errorf("%w: more than %d codebook entries", ErrTooLarge, maxEntries)
	errWork        = fmt.Errorf("%w: too many streams with new headers and too little sound", ErrTooLarge)
	errChange      = fmt.Errorf("%w: the sample rate or the channels change", ErrUnsupported)
	errNotSeekable = errs.Kind("vorbis: input is not seekable", audio.ErrNotSeekable)
	errDamaged     = errs.Kind("vorbis: damaged data", audio.ErrDamaged)
	errGap         = fmt.Errorf("%w: a part of the stream is missing", errDamaged)
	errHeadless    = fmt.Errorf("%w: a stream of the file has lost its beginning", errDamaged)
	errPacket      = fmt.Errorf("%w: a packet cannot be decoded", errDamaged)
	errLongGap     = errs.Kind("vorbis: damaged data: a gap is left out, the file is too small for so much", errors.Join(errDamaged, ErrTooLarge))
)

func badSetup(text string) error { return fmt.Errorf("%w: %s", ErrFormat, text) }

// Options are the options of NewReader and NewTrackReader. A nil
// *Options means the zero value.
type Options struct {
	// Chained makes the Reader go on with the next Vorbis stream of a
	// chained Ogg file, such as the next song of a radio station, instead
	// of returning io.EOF. A stream with another sample rate or number of
	// channels ends it with an error that matches ErrUnsupported. Such a
	// Reader has no Length and cannot seek. A file with many streams that
	// have different setup headers but next to no sound ends with an error
	// that matches ErrTooLarge.
	Chained bool
}

// maxWork is how much work the setup headers of a chained file may make
// before there is sound: about 50 ms. A codebook entry counts as 1, and each
// sample earns as much again. Those of known encoders come to about 40,000.
const maxWork = 1 << 20

// maxGap is the most silence, in samples per channel, that replaces
// missing data.
const maxGap = 1 << 20

// Reader decodes a Vorbis stream. It implements audio.Decoder. Make one
// with NewReader or NewTrackReader; the zero value is not usable. Use it
// from one goroutine at a time.
type Reader struct {
	dm    media.Demuxer
	id    int   // of the track
	scale int64 // its Timescale
	exact bool  // the times are in samples
	blind bool  // the times are of no use, see sameModes
	// group has the tracks that belong to the parts of a chained file that were
	// opened, the first grouped ones of the container, the last one lastID, and
	// those met since that are not Vorbis.
	group   map[int]bool
	grouped int
	lastID  int
	chained bool
	// headless is what Headless of media/ogg said last: the streams of a
	// chained file that it left out.
	headless int

	f     audio.Format
	order []uint8
	dec   *decoder
	setup []byte // the header that dec was made from
	work  int    // what the headers of the next streams of a chained file may cost

	// ahead is the packet after those that were decoded, unless aheadErr is
	// set. The last packet has to be known as such, since its end is cut.
	ahead    media.Packet
	aheadErr error

	// Positions count samples per channel from the first one of the stream,
	// also when the first hide of them are not given out.
	zero0  int64 // the container's time of position 0
	zero   int64 // the same, adjusted when the times jump
	hide   int64
	next   int64 // position of the next packet's first sample
	known  int64 // up to here, or next if that is later, a gap was noticed
	want   int64 // samples before this position are dropped
	length int64 // -1 if unknown

	gaps     gaplimit.Limit
	times    timing       // of a container that rounds its times
	measured bool         // times is from measure
	primed   media.Packet // the one that prime decoded, without its Data

	silence int64 // samples of silence to give out
	off, n  int   // then these of dec.out
	lost    bool  // the last packet was damaged, and that was reported
	resumed bool  // the last packet came after a gap and gave no samples
	pending error // returned by the next read, once
	err     error // returned by all reads after that
}

var _ audio.Decoder = (*Reader)(nil)

// NewReader opens the Ogg file that begins at r's current position, and
// returns a Reader for its first Vorbis track. If r is an io.ReadSeeker that
// can seek, SeekFrame works and Length is known.
//
// The Reader does not close r. NewReader returns an error that matches
// ErrFormat, ErrUnsupported or ErrTooLarge, or the error of r. It reads up to
// the first samples, usually a few KB.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	o, err := oggin.NewReader(r)
	switch {
	case err != nil && oggin.IsFormat(err):
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	case err != nil && oggin.IsTooLarge(err):
		return nil, fmt.Errorf("%w: %w", ErrTooLarge, err)
	case err != nil:
		return nil, fmt.Errorf("vorbis: %w", err)
	}
	return NewTrackReader(o, 0, opt)
}

// NewTrackReader returns a Reader for a Vorbis track of a container opened
// with media/ogg or media/matroska. id is the Track.ID, or 0 for the first
// Vorbis track. SeekFrame works when d is a media.Seeker that can seek.
//
// Samples that the container hides at the start (Track.CodecDelay, or times
// below 0) are left out: position 0 is the first one after them.
//
// The Reader calls d.ReadPacket and drops the packets of other tracks. To
// decode several tracks of one file, give each decoder a Demuxer of your
// own that hands out the packets of its track.
//
// It returns an error that matches ErrFormat when there is no such track or
// its headers are broken, one that matches ErrUnsupported or ErrTooLarge, or
// the error of d.
func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	r := &Reader{dm: d}
	if opt != nil {
		r.chained = opt.Chained
	}
	t := r.find(id)
	if t == nil {
		other := ""
		for _, x := range d.Tracks() {
			if x.Kind == media.KindAudio && (id == 0 || x.ID == id) {
				other = ", but one with the codec " + x.Codec
				break
			}
		}
		return nil, badSetup("no Vorbis track" + other)
	}
	if err := r.open(t, nil); err != nil {
		return nil, err
	}
	if err := r.aheadErr; err != nil && err != io.EOF && err != errNext && !errors.Is(err, errDamaged) {
		return nil, err
	}
	r.left()
	r.f = format(r.dec.id)
	r.order = channelOrder(r.f.Channels)
	return r, nil
}

// Format describes the samples. BitsPerSample is 0, as for every lossy
// format.
func (d *Reader) Format() audio.Format { return d.f }

// Length returns the number of samples per channel, or -1 when the
// container does not say it, as an Ogg file whose input cannot seek, or
// Options.Chained is set. In an Ogg file it is exact, unless the file is
// damaged; in others it is rounded as their times are.
func (d *Reader) Length() int64 {
	if d.chained {
		return -1
	}
	return d.length
}

// ReadFloat32 implements audio.Source. A read gives samples of one packet
// at most: up to 4,096 per channel, usually 128 to 1,024.
func (d *Reader) ReadFloat32(dst []float32) (int, error) {
	size := len(dst) / d.f.Channels
	if size < 1 {
		return 0, io.ErrShortBuffer
	}
	if err := d.pending; err != nil {
		d.pending = nil
		return 0, err
	}
	for d.silence == 0 && d.off == d.n {
		if d.err != nil {
			return 0, d.err
		}
		if err := d.packet(); err != nil {
			return 0, err
		}
	}
	if d.silence > 0 {
		n := int(min(d.silence, int64(size)))
		d.silence -= int64(n)
		clear(dst[:n*d.f.Channels])
		return n * d.f.Channels, nil
	}
	n := min(d.n-d.off, size)
	channels := d.f.Channels
	dst = dst[:n*channels]
	for c, from := range d.order {
		src := d.dec.out[from][d.off : d.off+n]
		to := dst[c:]
		for i, v := range src {
			to[i*channels] = v
		}
	}
	d.off += n
	return len(dst), nil
}

// packet decodes the packet in ahead and reads the next one. When it
// returns an error that matches errDamaged, what was decoded still counts.
func (d *Reader) packet() error {
	if err := d.aheadErr; err != nil {
		switch {
		case errors.Is(err, errDamaged):
			d.dec.reset()
			d.fetch()
			return d.damage(err)
		case (err == errNext || err == io.EOF) && d.chained && d.left():
			d.lost = false
			return d.damage(errHeadless)
		case err == errNext && d.chained:
			d.lost = false
			p := d.ahead
			if err = d.open(d.find(p.Track), &p); err == nil {
				return nil
			}
			if errors.Is(err, ErrFormat) {
				d.skip()
				return d.damage(fmt.Errorf("%w: a stream of the file is left out: %v", errDamaged, err))
			}
		case err == errNext:
			err = io.EOF
		}
		d.err = err
		return err
	}

	p := d.ahead
	before := d.dec.last
	down := d.dec.blockSize(p.Data) < before
	inner := d.times.inner(p.Pos)
	if before > 0 && !inner && d.dec.blockSize(p.Data) > 0 {
		if g := d.gap(&p, down); g > 0 && d.samples(p.PTS)-d.slack() >= d.known {
			d.dec.reset() // the block before this one is missing
			before = 0
		} else if g < 0 {
			d.zero = p.PTS - d.ticks(d.next)
		}
	}
	v := d.dec.decode(p.Data)
	n := d.dec.n
	d.fetch()
	switch v {
	case ignored:
		return nil
	case broken:
		d.dec.reset()
		return d.damage(errPacket)
	}
	if before == 0 {
		// Where it ends depends on the size of the block before it, at most
		// here. The next packet tells.
		d.known = d.samples(p.PTS) + int64(d.dec.id.blocks[1]+d.dec.last)/4
		d.resumed = true
		d.times.pos = p.Pos
		return d.damage(errGap)
	}

	g := d.gap(&p, down)
	switch {
	case inner:
		g = 0
	case d.exact || d.blind:
	case d.resumed:
		// Something is missing for sure, so a small gap is no wrong time.
		g = d.place(p.PTS, before, down) - d.next
	case g == 0 && d.zero == d.zero0:
		d.times.add(p.Pos, d.samples(p.PTS)-d.next, down)
	}
	d.times.pos = p.Pos
	d.resumed = d.resumed && inner
	var long error
	if g > 0 {
		d.silence = min(g, maxGap)
		// What a seek drops of it costs nothing.
		if n := d.silence - max(d.want-d.next, 0); n > 0 && !d.gaps.Fill(n, d.f.Channels) {
			d.silence, long = 0, errLongGap
		}
		if g > d.silence {
			d.zero = p.PTS - d.ticks(d.next+d.silence)
		}
	}
	if !d.blind && d.aheadErr != nil && !errors.Is(d.aheadErr, errDamaged) {
		n = d.trim(n, p.Duration)
	}
	start := d.next + d.silence
	d.silence -= min(max(d.want-d.next, 0), d.silence)
	d.off, d.n = int(min(max(d.want-start, 0), int64(n))), n
	d.next = start + int64(d.dec.n)
	d.work = min(d.work+d.dec.n, maxWork)
	if long != nil {
		// Reported even if this damage was, since it says more.
		return long
	}
	if v == loud {
		return d.damage(errPacket)
	}
	d.lost = false
	return nil
}

// damage returns err, but nil when the same damage was reported already.
func (d *Reader) damage(err error) error {
	d.times.done = true // the positions depend on the times from here on
	if d.lost {
		return nil
	}
	d.lost = true
	return err
}
