// Package flac decodes FLAC audio (RFC 9639): .flac files, and FLAC
// inside Ogg, Matroska and MP4.
//
// It decodes the whole format, not only the streamable subset: 4 to 32
// bits, 1 to 8 channels, blocks of up to 65,535 samples, linear
// predictors up to order 32, wasted bits and every residual coding. The
// checksum of every frame is checked, and the MD5 of the whole stream on
// request. Seeking is exact to the sample, with or without a SEEKTABLE.
//
// Reader is an audio.Decoder (package media/audio), so everything that
// takes an audio.Source can play or convert it. Titles, cover art and
// other tags are read by media/tags. There is no encoder, and a stream
// without its header (a multicast that begins at a frame) is refused.
//
// # Quick start
//
//	f, err := os.Open("song.flac")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	r, err := flac.NewReader(f, nil)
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
//			continue // a few milliseconds are lost
//		}
//		if err != nil {
//			return err
//		}
//		play(buf[:n]) // interleaved samples, -1 to 1
//	}
//
// ReadInt32 gives the samples as integers, bit for bit as they were
// encoded.
//
// # Damaged files
//
// When a frame is damaged, a read returns an error that matches
// audio.ErrDamaged and the next read goes on at the next good frame. The
// samples between, up to about a million per channel, are replaced by
// silence, so that later ones keep their time. A loop that treats this
// error like any other stops at the damage instead.
//
// # Untrusted input
//
// Memory does not depend on what the file claims: a Reader keeps the
// input of one frame (at most 16 MiB, and only as much as there is) and
// its samples (at most 65,535 for 8 channels). A few bytes can stand for
// 65,535 samples of silence, so a program that stores what it decodes
// needs its own limit. Of an Ogg file, media/ogg keeps the header packets
// too; NewReader refuses a file with more than 32 MiB of them.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Checked against the flac 1.4.3 tool, ffmpeg
// and the decoder testbench of the IETF.
package flac

import (
	"crypto/md5"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// Errors returned, possibly wrapped. Damage inside the stream gives an
// error that matches audio.ErrDamaged instead.
var (
	// ErrFormat means that the input is not FLAC or its header is broken.
	ErrFormat = errors.New("flac: not a valid FLAC stream")
	// ErrUnsupported means that the sample rate, the channels or the
	// sample size change in mid stream. It matches media.ErrUnsupported
	// and errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("flac: unsupported feature", media.ErrUnsupported)
	// ErrTooLarge means that there are more than 65,536 metadata blocks,
	// or that the header of an Ogg file is over 32 MiB, or one packet of
	// it over 16 MiB. It matches media.ErrTooLarge.
	ErrTooLarge = errs.Kind("flac: too large", media.ErrTooLarge)

	errDamaged     = errs.Kind("flac: damaged data", audio.ErrDamaged)
	errNotSeekable = errs.Kind("flac: input is not seekable", audio.ErrNotSeekable)
)

// Options are the options of NewReader and NewTrackReader. A nil
// *Options means the zero value.
type Options struct {
	// VerifyMD5 checks the samples against the MD5 in the header. When a
	// stream that was read from its first to its last frame differs, the
	// read at the end returns an error that matches audio.ErrDamaged,
	// and io.EOF after that. Every frame has a checksum of its own that
	// is always checked, so playback does not need this; it takes about
	// a third more time. Streams without an MD5, and ones read with
	// SeekFrame to other places than 0, are not checked.
	VerifyMD5 bool
}

// maxGap is the most silence, in frames of samples, that replaces
// missing data.
const maxGap = 1 << 20

// Reader decodes a FLAC stream. It implements audio.Decoder and
// audio.IntSource. Use it from one goroutine at a time.
type Reader struct {
	in    input
	info  streamInfo
	f     audio.Format
	track *track // set when the frames come from a container
	rs    io.ReadSeeker
	first int64 // offset of the first frame in rs
	end   int64 // size of rs, or where another FLAC file begins in it
	table []seekPoint

	stop    int64 // where to stop reading: end, when a file begins there
	checked bool  // end is right

	length int64 // from the container, for a header without one
	trim   int64 // samples per channel that the container hides at the start

	// The current frame and what is left of it.
	frame   frame
	off, n  int   // samples per channel: given out, and in frame
	silence int64 // samples of silence before them

	at     int   // where the next frame begins in in.buf
	lost   bool  // the data before at was damaged, and that was reported
	pos    int64 // position after the current frame, in samples per channel, trim counted
	base   int64 // the sample number in the frame headers for position 0
	sought bool  // pos is where SeekFrame wants to be, inside the next frame
	spare  int64 // how many bytes may be scanned again after damage
	err    error // returned by reads once the current frame is used up

	// Learned from the first good frame.
	begun   bool
	origin  int64  // the first base
	block   int    // its size
	number0 uint64 // the number in its header
	varied  bool   // the headers have sample numbers
	fixed   int64  // how many samples a frame number stands for, 0 if unknown

	sum     hash.Hash // of the samples up to pos; nil when not checked
	whole   bool      // sum has seen all samples
	scratch []byte    // for sum
}

var (
	_ audio.Decoder   = (*Reader)(nil)
	_ audio.IntSource = (*Reader)(nil)
)

// NewReader reads the header of a FLAC file and returns a Reader at its
// first sample. The stream begins at r's current position. An Ogg file
// is recognized, and its first FLAC track is read, up to the next stream
// if the file is chained; for other containers see NewTrackReader. ID3
// tags in front are skipped. If r is an io.ReadSeeker that can seek,
// SeekFrame works.
//
// The Reader does not close r. It returns an error that matches
// ErrFormat, ErrUnsupported or ErrTooLarge, or the error of r.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	d := &Reader{}
	var base int64
	if rs, ok := r.(io.ReadSeeker); ok {
		var err error
		if base, err = rs.Seek(0, io.SeekCurrent); err == nil {
			if d.end, err = rs.Seek(0, io.SeekEnd); err == nil {
				if _, err = rs.Seek(base, io.SeekStart); err != nil {
					return nil, fmt.Errorf("flac: %w", err)
				}
				d.rs = rs
			}
		}
	}
	m := meta{r: r, rs: d.rs, pos: base, end: d.end}
	magic, err := m.start()
	if err != nil {
		return nil, err
	}
	if magic == "OggS" {
		return newOgg(r, d.rs, m.pos-4, opt)
	}
	if err := m.blocks(d, false); err != nil {
		return nil, err
	}
	d.first = m.pos
	d.in.src = r
	d.in.reset(d.first)
	d.init(opt)
	return d, nil
}

// init sets what follows from the metadata.
func (d *Reader) init(opt *Options) {
	d.f = audio.Format{
		SampleRate:    d.info.rate,
		Channels:      d.info.channels,
		Layout:        audio.DefaultLayout(d.info.channels),
		BitsPerSample: d.info.bits,
	}
	if d.info.hasMask {
		d.f.Layout = audio.LayoutFromMask(d.info.mask, d.f.Channels)
	}
	if opt != nil && opt.VerifyMD5 && d.info.md5 != [16]byte{} {
		d.sum, d.whole = md5.New(), true
	}
	d.spare = maxFrame
	d.stop = math.MaxInt64
}

// Format describes the samples. The layout is the default for the number
// of channels unless the file has a WAVEFORMATEXTENSIBLE_CHANNEL_MASK
// comment.
func (d *Reader) Format() audio.Format { return d.f }

// Length returns the number of samples per channel that the header
// states, or -1 when it states none and the container does not know
// either. Samples the container hides (see NewTrackReader) do not count.
func (d *Reader) Length() int64 {
	switch {
	case d.info.total > 0:
		return max(d.info.total-d.trim, 0)
	case d.length > 0:
		return d.length
	}
	return -1
}

// next puts the next frame in d.frame.
func (d *Reader) next() error {
	if d.err != nil {
		return d.err
	}
	d.off, d.n, d.silence = 0, 0, 0
	var h header
	if d.track != nil {
		var ok int
		switch err := d.track.next(&d.in); {
		case err == io.EOF:
			return d.finish()
		case errors.Is(err, errDamaged):
			d.lost = true
			return err
		case err != nil:
			d.err = err
			return err
		}
		if h, ok = parseHeader(d.in.buf); ok != 1 {
			d.lost = true
			return fmt.Errorf("%w: a packet without a frame", errDamaged)
		}
		d.at = 0
	} else {
		skipped := false
		var ok bool
		if h, ok = d.sync(&skipped, d.stop); !ok {
			switch {
			case d.in.err != nil && d.in.err != io.EOF:
				d.err = d.in.err
				return d.err
			case skipped && !d.lost:
				d.lost = true
				return fmt.Errorf("%w: no frame at the end", errDamaged)
			}
			return d.finish()
		}
		if skipped && !d.lost {
			d.lost = true
			return fmt.Errorf("%w: no frame where one should begin", errDamaged)
		}
	}

	end, same := d.decode(&h)
	if d.in.bad == nil && !same {
		if !d.lost {
			d.err = fmt.Errorf("%w: the sample rate, channels or bits change", ErrUnsupported)
			return d.err
		}
		d.in.fail("a frame of another format") // most likely not a frame
	}
	if d.in.bad != nil {
		if d.in.err != nil && d.in.err != io.EOF {
			d.err = d.in.err
			return d.err
		}
		d.lost = true
		d.retry(end)
		return d.in.bad
	}
	d.spare = min(d.spare+int64(end-d.at), maxFrame)
	d.at = end
	return d.place(&h)
}

// decode decodes the frame with header h at d.at. It returns where the
// frame ends and whether it has the format of the stream; in.bad tells
// if it is good.
func (d *Reader) decode(h *header) (end int, same bool) {
	bps := h.bits
	if bps == 0 {
		bps = d.info.bits
	}
	end = d.frame.decode(&d.in, d.at, h, bps)
	return end, bps == d.info.bits && h.channels == d.info.channels && (h.rate == 0 || h.rate == d.info.rate)
}

// sync finds the next frame header from in.buf[at] on and sets at to it.
// It sets skipped when that is not where at was. It returns false when no
// header begins before the offset stop; if that is because the input
// ended, in.err is set.
func (d *Reader) sync(skipped *bool, stop int64) (header, bool) {
	in := &d.in
	d.at = in.drop(d.at)
	for {
		if in.base+int64(d.at) >= stop {
			return header{}, false
		}
		h, ok := parseHeader(in.buf[d.at:])
		if ok == 0 {
			if in.fill() {
				continue
			}
			if d.at == len(in.buf) {
				return h, false
			}
			if in.err != io.EOF {
				return h, false
			}
			ok = -1 // cut off
		}
		if ok == 1 {
			return h, true
		}
		if !*skipped && !d.lost && d.trailer() {
			in.err = io.EOF
			d.at = len(in.buf)
			return h, false
		}
		*skipped = true
		d.at++
		for d.at < len(in.buf) && in.buf[d.at] != 0xff {
			d.at++
		}
		d.at = in.drop(d.at)
	}
}

// trailer reports whether what follows the last frame is not damage but
// something that others put there: the header says that the stream is
// complete, or a tag or another FLAC file begins.
func (d *Reader) trailer() bool {
	if d.info.total > 0 && d.begun && d.pos >= d.info.total {
		return true
	}
	for len(d.in.buf)-d.at < 8 && d.in.fill() {
	}
	s := string(d.in.buf[d.at:min(d.at+8, len(d.in.buf))])
	return s == "APETAGEX" || len(s) > 3 && (s[:3] == "TAG" || s[:3] == "ID3" || s[:4] == "fLaC")
}

// retry sets where to look for a frame after a bad one at d.at whose
// decoding stopped at end. That is right behind its first byte, since a
// frame may have lost its end, but bad frames could then make the same
// input be decoded again and again. So the bytes gone back over are
// limited to the bytes of good frames, and a fixed number.
func (d *Reader) retry(end int) {
	if back := int64(end - d.at); back <= d.spare {
		d.spare -= back
		d.at++
	} else {
		d.at = max(end, d.at+1)
	}
}

// number returns the sample number in a frame header, or -1 when it
// cannot be known.
func (d *Reader) number(h *header) int64 {
	switch {
	case h.variable:
		return int64(h.number)
	case h.number == 0:
		return 0
	case d.fixed == 0:
		return -1
	}
	return int64(h.number) * d.fixed
}

// begin learns from the first good frame how frames are numbered.
func (d *Reader) begin(h *header) {
	// Frame numbers count blocks of one size. When STREAMINFO has two, or
	// a wrong one, the next frame tells; see settle.
	d.info.maxBlock = max(d.info.maxBlock, h.block)
	if d.info.minBlock == d.info.maxBlock && (h.block == d.info.maxBlock || h.number > 0) {
		d.fixed = int64(d.info.maxBlock)
	}
	d.begun, d.block, d.number0, d.varied = true, h.block, h.number, h.variable
	if num := d.number(h); num > 0 && (!d.lost || num > maxGap) {
		d.base = num // a recording that was joined late, not lost frames
	}
	d.origin = d.base
	if d.track != nil {
		d.track.start = d.track.now() - media.ToDuration(max(d.number(h)-d.base, 0), int64(d.f.SampleRate))
		d.track.zero = d.track.start - media.ToDuration(d.trim, int64(d.f.SampleRate))
	}
}

// settle finds out what frame numbers count from h, the header of the
// frame after one with this number and size. Streams from before 2007
// with blocks of different sizes have sample numbers without the bit that
// says so. Other encoders write the size of the short last block as the
// smallest one.
func (d *Reader) settle(number uint64, block int, h *header) {
	if d.varied || h.variable || d.fixed > 0 {
		return
	}
	switch h.number - number {
	case uint64(block):
		d.fixed = 1
	case 1:
		if block != d.info.maxBlock && block != h.block {
			return
		}
		d.fixed = int64(block)
	default:
		return
	}
	d.origin = int64(d.number0) * d.fixed
	d.base = d.origin
}

// settleOne is settle for a stream with only one frame.
func (d *Reader) settleOne() {
	d.fixed = int64(d.block)
	d.origin = int64(d.number0) * d.fixed
	d.base = d.origin
}

// place finds the position of the frame just decoded and accounts for
// what is missing before it.
func (d *Reader) place(h *header) error {
	if !d.begun {
		d.begin(h)
	} else if d.pos == int64(d.block) && !d.lost {
		d.settle(d.number0, d.block, h)
	}
	d.n = h.block
	gap := int64(0)
	num := d.number(h)
	if d.sought && d.track != nil {
		d.base = d.track.base(d, num, h)
	}
	if num >= 0 {
		gap = num - d.base - d.pos
	}
	total := d.info.total
	if hole := d.hole(num, gap, h); hole > 0 {
		gap += hole
	}
	if d.base < d.origin {
		total = 0 // which doesn't count the holes
	}
	reported, sought := d.lost, d.sought
	d.lost, d.sought = false, false
	if sought && gap < 0 && gap > -int64(d.n) {
		d.off = int(-gap)
		d.pos += gap
		gap = 0
	} else if gap > 0 && gap <= maxGap && (total == 0 || d.pos+gap <= total) {
		d.silence = gap
	} else if gap != 0 {
		d.base += gap // go on without a gap
	}
	d.pos += d.silence + int64(d.n)
	if d.sum != nil && d.whole {
		if d.whole = gap == 0 && !reported; d.whole {
			d.hash()
		}
	}
	if cut := d.trim - (d.pos - d.silence - int64(d.n)); cut > 0 {
		s := min(cut, d.silence)
		d.silence -= s
		d.off = max(d.off, int(min(cut-s, int64(d.n))))
	}
	if gap > 0 && !reported {
		return fmt.Errorf("%w: missing frames", errDamaged)
	}
	return nil
}

// hole returns how much sound is missing before the frame just decoded by the
// time of its packet, more than gap, which its number says.
func (d *Reader) hole(num, gap int64, h *header) int64 {
	t := d.track
	if t == nil || !t.timed || d.sought {
		return 0
	}
	at, slack := t.place(d.f.SampleRate, h.block)
	n := at - d.pos - max(gap, 0)
	if n <= slack {
		return 0
	}
	if max(gap, 0)+n > maxGap || !t.gaps.Fill(n, d.f.Channels) {
		// The times count from here.
		t.start += media.ToDuration(n, int64(d.f.SampleRate))
		return 0
	}
	d.base -= n
	if num >= 0 && (len(t.holes) == 0 || num > t.holes[len(t.holes)-1].number) {
		t.holes = append(t.holes, hole{num, d.base})
	}
	return n
}

// finish ends the stream.
func (d *Reader) finish() error {
	d.err = io.EOF
	if d.sum != nil && d.whole && d.begun {
		d.whole = false
		if [16]byte(d.sum.Sum(nil)) != d.info.md5 {
			return fmt.Errorf("%w: the MD5 of the samples is wrong", errDamaged)
		}
	}
	return io.EOF
}

// hash adds the current frame to the MD5: interleaved samples, little
// endian, in whole bytes.
func (d *Reader) hash() {
	if d.scratch == nil {
		d.scratch = make([]byte, 4<<10)
	}
	b := d.scratch
	size := (d.info.bits + 7) / 8
	fill := 0
	for i := range d.n {
		for _, ch := range d.frame.ch[:d.f.Channels] {
			v := ch[i]
			for range size {
				b[fill] = byte(v)
				v >>= 8
				fill++
			}
		}
		if fill > len(b)-8*4 {
			d.sum.Write(b[:fill])
			fill = 0
		}
	}
	d.sum.Write(b[:fill])
}

// ready makes sure that there are samples to give out and returns how
// many per channel fit in a buffer of size samples.
func (d *Reader) ready(size int) (int, error) {
	size /= d.f.Channels
	if size < 1 {
		return 0, io.ErrShortBuffer
	}
	for d.silence == 0 && d.off == d.n { // a frame can be hidden as a whole
		if err := d.next(); err != nil {
			return 0, err
		}
	}
	if d.silence > 0 {
		return int(min(d.silence, int64(size))), nil
	}
	return min(d.n-d.off, size), nil
}

// ReadFloat32 implements audio.Source. A read gives samples of one FLAC
// frame at most, often 4,096 per channel.
func (d *Reader) ReadFloat32(dst []float32) (int, error) {
	n, err := d.ready(len(dst))
	if err != nil {
		return 0, err
	}
	ch := d.f.Channels
	dst = dst[:n*ch]
	if d.silence > 0 {
		clear(dst)
		d.silence -= int64(n)
		return len(dst), nil
	}
	scale := 1 / float32(int64(1)<<(d.f.BitsPerSample-1))
	if ch == 2 {
		l, r := d.frame.ch[0][d.off:d.off+n], d.frame.ch[1][d.off:d.off+n]
		for i, v := range l {
			o := dst[2*i : 2*i+2 : 2*i+2]
			o[0], o[1] = float32(v)*scale, float32(r[i])*scale
		}
	} else {
		for c := range ch {
			for i, v := range d.frame.ch[c][d.off : d.off+n] {
				dst[i*ch+c] = float32(v) * scale
			}
		}
	}
	d.off += n
	return len(dst), nil
}

// ReadInt32 implements audio.IntSource. Like ReadFloat32 it gives
// samples of one FLAC frame at most.
func (d *Reader) ReadInt32(dst []int32) (int, error) {
	n, err := d.ready(len(dst))
	if err != nil {
		return 0, err
	}
	ch := d.f.Channels
	dst = dst[:n*ch]
	if d.silence > 0 {
		clear(dst)
		d.silence -= int64(n)
		return len(dst), nil
	}
	for c := range ch {
		for i, v := range d.frame.ch[c][d.off : d.off+n] {
			dst[i*ch+c] = v
		}
	}
	d.off += n
	return len(dst), nil
}
