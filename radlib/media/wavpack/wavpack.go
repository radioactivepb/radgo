// Package wavpack decodes WavPack files (.wv), of versions 4 and 5: lossless
// ones, hybrid ones, which are lossy, and hybrid ones together with their
// correction file (.wvc), which are lossless again.
//
// Reader implements audio.Decoder and audio.IntSource of package media/audio,
// so everything that takes an audio.Source can play or convert it: integers
// of 8 to 32 bits and 32-bit floating point, mono to 256 channels. The
// output is bit for bit what the reference decoder gives.
//
// # Quick start
//
//	f, err := os.Open("song.wv")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	r, err := wavpack.NewReader(f, nil)
//	if err != nil {
//		return err
//	}
//	buf := make([]float32, 1024*r.Format().Channels)
//	for {
//		n, err := r.ReadFloat32(buf)
//		if err == io.EOF {
//			break
//		}
//		if err != nil && !errors.Is(err, audio.ErrDamaged) {
//			return err
//		}
//		use(buf[:n]) // interleaved samples, -1 to 1
//	}
//
// # Correction files
//
// A hybrid .wv file sounds like the original but is not. With the .wvc file
// that was made with it, in Options.Correction, the samples are the
// original ones. A Matroska track holds the correction beside its packets,
// and NewTrackReader uses it. Lossy says which of the two a Reader gives.
//
// # Damage
//
// Every block carries a checksum of its samples and, from version 5, one of
// its bytes. A block that fails either one, or that is missing, gives an
// error that matches audio.ErrDamaged and then silence in its place. With
// Options.CheckMD5 the Reader also compares the whole sound with the MD5
// sum that the encoder may have stored.
//
// # Untrusted input
//
// A Reader keeps one block and its samples: at most 16 MB for the block and
// 16 MB for the samples, and no memory on the word of a size that the file
// does not fill. Silence in place of missing blocks is bounded by what has
// been read. A block of silence is a few bytes that stand for up to 262,144
// frames, as the format wants it, so a small file can take long to decode;
// a caller that reads strangers' files should watch the position. Blocks
// that reach back over sound already given, and packets of a track that say
// they hold far less than they decode to, are damage: both would cost much
// for nothing.
//
// # Not supported
//
// DSD audio in WavPack, files of version 3 and older, and the tags (package
// media/tags reads them).
//
// # Patents
//
// None are known to apply to WavPack, which dates from 1998; see
// PROVENANCE.md.
//
// # Status
//
// Experimental: new in 1.5.
package wavpack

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
	"git.radon.win/radon/radgo/radlib/media/internal/gaplimit"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdec"
)

// Errors returned, possibly wrapped.
var (
	// ErrFormat means that the input is not a WavPack file or its first
	// block is broken.
	ErrFormat = errors.New("wavpack: not a valid WavPack file")
	// ErrUnsupported means a WavPack file with audio that this package does
	// not decode. It matches media.ErrUnsupported and
	// errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("wavpack: unsupported format", media.ErrUnsupported)
	// ErrTooLarge means more than MaxChannels channels or blocks beyond
	// the limits. It matches media.ErrTooLarge.
	ErrTooLarge = errs.Kind("wavpack: too large", media.ErrTooLarge)
	// ErrMD5 is returned at the end of a file, with Options.CheckMD5, when
	// the samples do not add up to the MD5 sum the file holds. It matches
	// audio.ErrDamaged.
	ErrMD5 = errs.Kind("wavpack: the samples do not match the file's MD5 sum", audio.ErrDamaged)

	errDamaged     = errs.Kind("wavpack: damaged data", audio.ErrDamaged)
	errNotSeekable = errs.Kind("wavpack: input is not seekable", audio.ErrNotSeekable)
	errFloatInt    = errs.Kind("wavpack: integer samples of a floating-point file", ErrUnsupported)
)

// MaxChannels is the most channels that are decoded.
const MaxChannels = 256

const (
	maxSetSamples = 1 << 22 // frames of a set times channels
	maxGap        = 1 << 24 // frames of silence for missing blocks
	silenceFrames = 4096    // of it at a time
	maxBefore     = 64      // blocks without samples in front of the first
)

// Options are the options of NewReader and NewTrackReader. A nil *Options
// means the zero value.
type Options struct {
	// Correction is the .wvc file that belongs to a hybrid file. It is read
	// along with it; SeekFrame needs it to be an io.ReadSeeker too.
	Correction io.Reader
	// CheckMD5 makes the Reader sum the samples as it decodes them and
	// compare at the end with the MD5 sum of the original that the file may
	// hold, and return ErrMD5 if they differ. It checks a file that is read
	// from its start to its end: a seek ends the check. Lossy files have
	// nothing to compare.
	CheckMD5 bool
}

// Reader decodes a WavPack file. Use it from one goroutine at a time.
type Reader struct {
	f     audio.Format
	main  *source
	set   set
	lossy bool
	// Of a track whose correction a packet lacked, and whether that was said.
	uncorrected, told bool

	first int64 // index of the file's first frame
	total int64 // frames, or -1

	buf      []int32
	start    int64 // frame of buf[0]
	n        int   // frames in buf
	pos      int64 // the next frame to give
	next     int64 // the frame that the next set should begin with
	silence  int64 // frames of silence still to give, from next
	reported bool  // the damage in front of the silence was reported
	pending  error // returned once, before the samples in buf
	err      error // returned by every call once buf is used up
	gaps     gaplimit.Limit
	// flowing says that frames have been delivered since the start or the
	// last seek, so that a block has to begin where they end. overlapped
	// says that one that did not was reported.
	flowing, overlapped bool

	info    info
	sum     hash.Hash // of the samples so far, or nil
	summed  int64     // frames in sum
	bytes   int       // of a stored sample
	scratch []byte

	// Of a track in a container, which has no main source.
	track  *pktdec.Reader
	blocks packetBlocks
	off    int   // frames of buf that have been given
	owed   int64 // see maxOwed
}

var (
	_ audio.Decoder   = (*Reader)(nil)
	_ audio.IntSource = (*Reader)(nil)
)

// NewReader reads the first block of a WavPack file and returns a Reader at
// its first frame. The file begins at r's current position. If r is an
// io.ReadSeeker that can seek, SeekFrame works. A nil opt means the
// defaults. The Reader does not close r.
//
// It returns an error that matches ErrFormat, ErrUnsupported or ErrTooLarge,
// or the error of r.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	main, err := newSource(r)
	if err != nil {
		return nil, err
	}
	d := &Reader{main: main, total: -1}
	d.set.main = main

	// A file begins with a header; other formats must not be searched
	// for one.
	if head, err := main.br.Peek(4); string(head) != "wvpk" {
		if err != nil && err != io.EOF {
			return nil, fmt.Errorf("wavpack: %w", err)
		}
		return nil, ErrFormat
	}
	var h header
	var block []byte
	var total int64 = -1
	var before header // a block without samples
	seen := false
	for i := 0; ; i++ {
		h, block, err = main.next()
		if err == io.EOF && seen {
			break // a file without sound
		}
		if err == io.EOF {
			return nil, fmt.Errorf("%w: no whole block", ErrFormat)
		}
		if err != nil {
			return nil, fmt.Errorf("wavpack: %w", err)
		}
		if !seen {
			total, seen = h.total, true
		}
		if err := parts(block, true, d.info.read); err != nil {
			return nil, fmt.Errorf("%w: the first block is broken", ErrFormat)
		}
		if h.frames > 0 && h.flags&initialBlock != 0 {
			break
		}
		if i == maxBefore {
			return nil, fmt.Errorf("%w: no samples", ErrFormat)
		}
		before = h
	}
	empty := err == io.EOF
	if empty {
		h = before
	}
	if err := d.setFormat(h); err != nil {
		return nil, err
	}
	d.total = total
	if empty {
		d.total, d.err = 0, io.EOF
		return d, nil
	}
	main.unread()
	d.first = h.index
	if o.Correction != nil && h.flags&hybrid != 0 {
		corr, err := newSource(o.Correction)
		if err != nil {
			return nil, err
		}
		d.set.corr = corr
	}
	d.lossy = h.flags&hybrid != 0 && d.set.corr == nil
	if o.CheckMD5 && !d.lossy {
		d.sum = md5.New()
	}
	return d, nil
}

func (d *Reader) setFormat(h header) error {
	if h.flags&dsdData != 0 || d.info.unsupportd {
		return fmt.Errorf("%w: DSD audio", ErrUnsupported)
	}
	channels := d.info.channels
	if channels == 0 {
		channels = 2
		if h.flags&monoFlag != 0 {
			channels = 1
		}
	}
	if channels > MaxChannels {
		return fmt.Errorf("%w: %d channels", ErrTooLarge, channels)
	}
	if channels*h.frames > maxSetSamples {
		return fmt.Errorf("%w: blocks of %d frames and %d channels", ErrTooLarge, h.frames, channels)
	}
	rate := d.info.rate
	if i := int(h.flags>>rateShift) & 15; i < len(sampleRates) {
		rate = sampleRates[i]
	}
	if rate <= 0 {
		return fmt.Errorf("%w: no sample rate", ErrFormat)
	}
	layout := audio.DefaultLayout(channels)
	if d.info.channels != 0 {
		layout = audio.LayoutFromMask(d.info.mask, channels)
	}
	d.bytes = int(h.flags&bytesStored) + 1
	d.f = audio.Format{SampleRate: rate, Channels: channels, Layout: layout, BitsPerSample: 8 * d.bytes}
	if h.flags&floatData != 0 {
		d.f.BitsPerSample, d.f.Float = 32, true
	}
	return nil
}

// Format describes the samples. BitsPerSample is the size a sample was
// stored in: 24 for sound of 20 bits in 3 bytes, whose samples use the top
// of them.
func (d *Reader) Format() audio.Format { return d.f }

// Lossy reports whether the samples differ from the original: a hybrid file
// read without its correction.
func (d *Reader) Lossy() bool { return d.lossy }

// Length returns the length of the stream in frames, or -1 when the header
// does not say and the input cannot seek.
func (d *Reader) Length() int64 {
	if d.track != nil {
		return d.track.Length()
	}
	if d.total < 0 && d.main.rs != nil {
		end, err := d.main.end()
		if err != nil {
			d.err = fmt.Errorf("wavpack: %w", err)
			return -1
		}
		d.total = max(end-d.first, 0)
	}
	return d.total
}

// SeekFrame moves to a frame, counted from 0. A frame past the end makes the
// next read return io.EOF. It returns an error that matches
// audio.ErrNotSeekable, and changes nothing, when the input or the
// correction cannot seek.
func (d *Reader) SeekFrame(frame int64) error {
	if d.track != nil {
		err := d.track.SeekFrame(frame)
		if frame >= 0 && err != errNotSeekable {
			d.off, d.n, d.owed = 0, 0, 0
		}
		return err
	}
	corr, _ := d.set.corr.(*source)
	if d.main.rs == nil || corr != nil && corr.rs == nil {
		return errNotSeekable
	}
	if frame < 0 {
		return errors.New("wavpack: negative frame")
	}
	frame = min(frame, math.MaxInt64/2)
	d.pending, d.err, d.silence, d.n = nil, nil, 0, 0
	d.pos, d.next, d.start = frame, frame, frame
	d.flowing, d.overlapped = false, false
	if frame != 0 {
		d.sum = nil
	} else if d.sum != nil {
		d.sum.Reset()
		d.summed = 0
	}
	at := d.first + frame
	err := d.main.seekIndex(at)
	if err == nil && corr != nil {
		err = corr.seekIndex(at)
	}
	if err != nil {
		d.err = fmt.Errorf("wavpack: %w", err)
		return d.err
	}
	return nil
}

// fill puts the frames at d.next into buf.
func (d *Reader) fill() {
	channels := d.f.Channels
	if d.silence > 0 {
		n := int(min(d.silence, silenceFrames))
		d.room(n)
		d.silence -= int64(n)
		d.deliver(n)
		return
	}
	h, block, err := d.main.next()
	if err != nil {
		d.end(err)
		return
	}
	if h.frames == 0 {
		// Blocks without samples carry what was known only at the end,
		// such as the MD5 sum.
		var in info
		if parts(block, true, in.read) == nil && in.hasMD5 {
			d.info.md5, d.info.hasMD5 = in.md5, true
		}
		if in.hasQMode {
			d.info.qmode = in.qmode
		}
		return
	}
	if h.flags&initialBlock == 0 {
		return // the rest of a set that was given up
	}
	d.gaps.Read(d.main.off-int64(len(block)), len(block))
	frame := h.index - d.first
	switch {
	case frame+int64(h.frames) <= d.next:
		return // sound that has been given already
	case frame > d.next:
		// Blocks are missing, or were too damaged to be found.
		n := frame - d.next
		if n <= maxGap && d.gaps.Fill(n, channels) {
			d.main.unread()
			d.silence = n
			d.pending = errDamaged
			return
		}
		d.next, d.pending = frame, errDamaged
	case frame < d.next && d.flowing:
		// No writer lets blocks overlap. Blocks that give a few new
		// frames each would cost far more to decode than they are worth.
		if !d.overlapped {
			d.pending, d.overlapped = errDamaged, true
		}
		return
	}
	if channels*h.frames > maxSetSamples {
		d.pending = errDamaged
		return
	}
	d.room(h.frames)
	// What the parts of the first block say about the sums.
	if d.sum != nil {
		var in info
		if parts(block, false, in.read) == nil {
			if in.hasMD5 {
				d.info.md5, d.info.hasMD5 = in.md5, true
			}
			if in.hasQMode {
				d.info.qmode, d.info.hasQMode = in.qmode, true
			}
		}
	}
	if (h.flags&floatData != 0) != d.f.Float || !d.f.Float && int(h.flags&bytesStored)+1 != d.bytes {
		d.pending = errDamaged
	} else {
		damage, err := d.set.decode(d.buf, channels, h, block)
		if err != nil {
			d.end(err)
			return
		}
		if damage != nil {
			d.pending = fmt.Errorf("%w: %w", errDamaged, damage)
		}
	}
	// The sound before a seek's target is not given out.
	skip := int(max(d.next-frame, 0))
	d.next = frame
	d.deliver(h.frames)
	d.flowing, d.overlapped = true, false
	if skip > 0 {
		copy(d.buf, d.buf[skip*channels:d.n*channels])
		d.start += int64(skip)
		d.n -= skip
	}
	if d.pending != nil && d.next <= d.pos {
		d.pending = nil // damage in front of where the caller is
	}
}

// room makes buf n frames of silence.
func (d *Reader) room(n int) {
	size := n * d.f.Channels
	if cap(d.buf) < size {
		d.buf = make([]int32, size)
	}
	d.buf = d.buf[:size]
	clear(d.buf)
}

// deliver counts the n frames of buf, which begin at next.
func (d *Reader) deliver(n int) {
	d.start, d.n = d.next, n
	d.next += int64(n)
	if d.sum != nil && d.start == d.summed {
		d.addSum()
		d.summed = d.next
	}
}

// addSum adds buf to the MD5 sum, in the bytes the original file had.
func (d *Reader) addSum() {
	q := d.info.qmode
	width := d.bytes
	if d.f.Float {
		width = 4
	}
	b := d.scratch[:0]
	for _, v := range d.buf {
		u := uint32(v)
		switch {
		case d.f.Float:
		case width == 1 && q&qSignedBytes == 0:
			u += 128
		case width > 1 && q&qUnsignedWords != 0:
			u += 1 << (8*width - 1)
		}
		if q&qBigEndian != 0 {
			for i := width - 1; i >= 0; i-- {
				b = append(b, byte(u>>(8*i)))
			}
		} else {
			for i := range width {
				b = append(b, byte(u>>(8*i)))
			}
		}
	}
	d.scratch = b
	d.sum.Write(b)
}

// end sets the error that follows the last sample.
func (d *Reader) end(err error) {
	if err != io.EOF {
		d.err = fmt.Errorf("wavpack: %w", err)
		return
	}
	d.err = io.EOF
	// The sum says something only about all of the sound as it was.
	if d.sum != nil && d.info.hasMD5 && !d.set.scaled && d.info.qmode&qReordered == 0 &&
		d.summed == d.next && d.total >= 0 && d.summed == d.total {
		if [16]byte(d.sum.Sum(nil)) != d.info.md5 {
			d.pending = ErrMD5
		}
		d.sum = nil
	}
}

// frames returns up to max frames of what is next, and moves past them.
func (d *Reader) frames(max int) ([]int32, error) {
	if max < 1 {
		return nil, io.ErrShortBuffer
	}
	if d.track != nil {
		return d.trackFrames(max)
	}
	for {
		if err := d.pending; err != nil {
			d.pending = nil
			return nil, err
		}
		if d.pos >= d.start && d.pos < d.start+int64(d.n) {
			at := int(d.pos - d.start)
			n := min(d.n-at, max)
			d.pos += int64(n)
			return d.buf[at*d.f.Channels : (at+n)*d.f.Channels], nil
		}
		// After a jump over a gap too long to fill.
		if d.n > 0 && d.pos < d.start {
			d.pos = d.start
			continue
		}
		if d.err != nil {
			return nil, d.err
		}
		d.fill()
	}
}

// ReadFloat32 implements audio.Source.
func (d *Reader) ReadFloat32(dst []float32) (int, error) {
	b, err := d.frames(len(dst) / d.f.Channels)
	if err != nil {
		return 0, err
	}
	dst = dst[:len(b)]
	if d.f.Float {
		for i, v := range b {
			dst[i] = math.Float32frombits(uint32(v))
		}
		return len(b), nil
	}
	scale := float32(1) / float32(uint32(1)<<(d.f.BitsPerSample-1))
	for i, v := range b {
		dst[i] = float32(v) * scale
	}
	return len(b), nil
}

// ReadInt32 implements audio.IntSource. 8-bit samples come as -128 to 127.
// For a floating-point file it returns an error that matches ErrUnsupported.
func (d *Reader) ReadInt32(dst []int32) (int, error) {
	if d.f.Float {
		return 0, errFloatInt
	}
	b, err := d.frames(len(dst) / d.f.Channels)
	if err != nil {
		return 0, err
	}
	return copy(dst, b), nil
}
