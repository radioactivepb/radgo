// Package aiff reads AIFF and AIFF-C audio files (.aif, .aiff, .aifc), the
// format of Apple's computers that is like WAVE with the bytes the other
// way round.
//
// Reader decodes PCM of 8, 16, 24 and 32 bits, big-endian as in AIFF or
// little-endian ("sowt"), floating point of 32 and 64 bits ("fl32",
// "fl64"), A-law, mu-law, Apple's IMA ADPCM ("ima4") and, with one channel,
// G.722 ("G722", of 1988: patents on it have run out), whose seeks are exact
// because the decoder's state is kept at places passed. It is an audio.Decoder and an audio.IntSource
// of package media/audio, so everything that takes an audio.Source can play
// or convert it. Of the other chunks it uses the channel layout; names,
// markers, loops and ID3 tags are skipped. There is no writer.
//
// # Quick start
//
//	f, err := os.Open("bell.aiff")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	r, err := aiff.NewReader(f, nil)
//	if err != nil {
//		return err
//	}
//	buf := make([]float32, 1024*r.Format().Channels)
//	for {
//		n, err := r.ReadFloat32(buf)
//		if err == io.EOF {
//			break
//		}
//		if err != nil {
//			return err
//		}
//		use(buf[:n]) // interleaved samples, -1 to 1
//	}
//
// # Input without Seek
//
// The description of the samples (the COMM chunk) usually comes before
// them, and then a file can be read from a pipe. When it comes behind them,
// which the format allows, the input has to be an io.ReadSeeker.
//
// # Channels
//
// A file with 1 to 4 channels has the usual layout for that number, one
// with more has Layout 0, unless a CHAN chunk before the samples says which
// speakers they are for, in an order that audio.Layout can express.
//
// # Sizes that are wrong
//
// A program that writes into a pipe cannot go back to fill in the sizes and
// leaves them 0. Reader then reads to the end of the input, and with 8-bit
// samples of an odd count it may give the byte that pads them as one more
// sample. A size larger
// than the input ends at the end of the input, as in a file that was cut
// off. Options.IgnoreSize reads to the end whatever the sizes say.
//
// # Untrusted input
//
// Memory does not depend on what the file claims: a Reader keeps one buffer
// of 32 KiB, or of one frame if that is larger (at most 8 KiB).
//
// # Status
//
// Experimental: new in 1.3. It has been checked against FFmpeg with the
// files that FFmpeg writes, not yet with files from other programs.
package aiff

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/internal/adpcm"
	"git.radon.win/radon/radgo/radlib/media/internal/corechan"
	"git.radon.win/radon/radgo/radlib/media/internal/g72x"
)

// Errors returned, possibly wrapped.
var (
	// ErrFormat means that the input is not an AIFF file or its header is
	// broken.
	ErrFormat = errors.New("aiff: not a valid AIFF file")
	// ErrUnsupported means a valid file with a compression or sample size
	// this package does not have, or one with its samples before their
	// description read from an input without Seek. It matches
	// media.ErrUnsupported and errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("aiff: unsupported format", media.ErrUnsupported)
	// ErrTooLarge means that a file has more than MaxChannels channels or
	// an unreasonable number of chunks. It matches media.ErrTooLarge.
	ErrTooLarge = errs.Kind("aiff: too large", media.ErrTooLarge)

	errNotSeekable = errs.Kind("aiff: input is not seekable", audio.ErrNotSeekable)
	errFloatInt    = errs.Kind("aiff: integer samples of a floating-point file", ErrUnsupported)
)

// MaxChannels is the largest number of channels that Reader accepts.
const MaxChannels = 1024

const (
	maxChunks = 1 << 16
	bufSize   = 32 << 10
)

// encoding is how one sample is stored.
type encoding uint8

const (
	encS8 encoding = iota
	encS16
	encS24
	encS32
	encS16LE
	encS24LE
	encS32LE
	encU8
	encF32
	encF64
	encALaw
	encMuLaw
)

// width returns the bytes of one sample.
func (e encoding) width() int { return [...]int{1, 2, 3, 4, 2, 3, 4, 1, 4, 8, 1, 1}[e] }

// Options are the options of NewReader. A nil *Options means the zero
// value.
type Options struct {
	// IgnoreSize makes the Reader take everything behind the start of the
	// samples as samples, whatever sizes the header gives. It is for a
	// recording that is still growing or was not finished.
	IgnoreSize bool
}

// Reader decodes an AIFF or AIFF-C file. It implements audio.Decoder and
// audio.IntSource. Make one with NewReader. Use it from one goroutine at a
// time.
type Reader struct {
	r      io.Reader
	rs     io.ReadSeeker // nil when r cannot seek
	f      audio.Format
	enc    encoding
	align  int   // bytes per frame
	start  int64 // offset of the first sample in rs
	frames int64 // length, or -1
	left   int64 // bytes not read into buf yet, or -1 when unknown

	buf      []byte
	off, end int   // the part of buf that is not decoded yet
	err      error // returned once buf holds no whole frame

	// "ima4": r is blocks, which reads the file's input. A block holds 64
	// frames.
	blocks *adpcm.Stream
	data   int64 // bytes of blocks or of codes, or -1
	// "G722": r is phone, which reads the file's input. A byte holds two
	// frames.
	phone *g72x.Stream
}

// A block of "ima4".
const (
	imaFrames = 64
	imaBytes  = 34 // of each channel
)

var (
	_ audio.Decoder   = (*Reader)(nil)
	_ audio.IntSource = (*Reader)(nil)
)

// NewReader reads the header of an AIFF file and returns a Reader at its
// first frame. The file begins at r's current position. If r is an
// io.ReadSeeker that can seek, SeekFrame works, and the length is checked
// against the size of the input. A nil opt means the defaults.
//
// NewReader reads no more than the header, and the Reader does not close r.
// It returns an error that matches ErrFormat, ErrUnsupported or
// ErrTooLarge, or the error of r.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	d := &Reader{r: r, frames: -1, left: -1}
	var base, size int64
	if rs, ok := r.(io.ReadSeeker); ok {
		var err error
		if base, err = rs.Seek(0, io.SeekCurrent); err == nil {
			if size, err = rs.Seek(0, io.SeekEnd); err == nil {
				if _, err = rs.Seek(base, io.SeekStart); err != nil {
					return nil, fmt.Errorf("aiff: %w", err)
				}
				d.rs = rs
			}
		}
	}
	h := header{r: r, rs: d.rs}
	if err := h.read(d); err != nil {
		return nil, err
	}
	data := h.data // bytes of samples, or -1
	// What the COMM chunk counts, and its bytes: frames, or blocks of "ima4".
	unit := int64(d.align)
	switch {
	case h.ima:
		unit = imaBytes * int64(d.f.Channels)
	case h.g722:
		// Whether COMM counts the samples or the bytes is not clear, so
		// the bytes of the chunk say, and COMM only cuts what is more.
		unit = 1
	}
	if opt != nil && opt.IgnoreSize {
		data = -1
	} else if data >= 0 {
		data = min(data, h.frames*unit)
	}
	if d.rs != nil {
		d.start = base + h.at
		if rest := max(size-d.start, 0); data < 0 || data > rest {
			data = rest
		}
		if _, err := d.rs.Seek(d.start, io.SeekStart); err != nil {
			return nil, fmt.Errorf("aiff: %w", err)
		}
	}
	switch {
	case h.g722:
		d.data = data
		d.phone, _ = g72x.New(d.r, 0, g72x.LowFirst, data)
		d.r = d.phone
		if data >= 0 {
			d.frames = g72x.Frames(0, data)
		}
	case h.ima:
		dec, err := adpcm.New(adpcm.QT, d.f.Channels, 0, nil)
		if err != nil {
			return nil, fmt.Errorf("%w: ADPCM with %d channels", ErrUnsupported, d.f.Channels)
		}
		d.data = -1
		if data >= 0 {
			d.data = data / unit * unit
			d.frames = data / unit * imaFrames
		}
		d.blocks = adpcm.NewStream(d.r, dec, d.data)
		d.r = d.blocks
	case data >= 0:
		d.frames = data / int64(d.align)
		d.left = d.frames * int64(d.align)
	}
	d.buf = make([]byte, max(bufSize/d.align, 1)*d.align)
	return d, nil
}

// header reads the chunks.
type header struct {
	r   io.Reader
	rs  io.ReadSeeker
	pos int64 // bytes of the file behind

	at     int64 // where the samples begin
	data   int64 // their bytes, or -1 when not known
	frames int64 // as the COMM chunk says
	ima    bool  // the compression is "ima4"
	g722   bool  // the compression is "G722"
}

func (h *header) full(b []byte) error {
	n, err := io.ReadFull(h.r, b)
	h.pos += int64(n)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return fmt.Errorf("%w: it ends before the samples", ErrFormat)
	}
	if err != nil {
		return fmt.Errorf("aiff: %w", err)
	}
	return nil
}

func (h *header) skip(n int64) error {
	if n == 0 {
		return nil
	}
	var err error
	if h.rs != nil {
		_, err = h.rs.Seek(n, io.SeekCurrent)
	} else {
		var m int64
		if m, err = io.CopyN(io.Discard, h.r, n); err == io.EOF {
			h.pos += m
			return fmt.Errorf("%w: it ends before the samples", ErrFormat)
		}
	}
	if err != nil {
		return fmt.Errorf("aiff: %w", err)
	}
	h.pos += n
	return nil
}

// read reads the chunks up to the point where the description and the place
// of the samples are both known.
func (h *header) read(d *Reader) error {
	var b [corechan.MaxSize]byte
	if err := h.full(b[:12]); err != nil {
		return err
	}
	form := binary.BigEndian.Uint32(b[4:])
	compressed := string(b[8:12]) == "AIFC"
	if string(b[:4]) != "FORM" || !compressed && string(b[8:12]) != "AIFF" {
		return ErrFormat
	}
	var comm, ssnd bool
	var layout []byte // the CHAN chunk
	for range maxChunks {
		if err := h.full(b[:8]); err != nil {
			return err
		}
		id, size := string(b[:4]), int64(binary.BigEndian.Uint32(b[4:]))
		used := int64(0)
		switch id {
		case "COMM":
			need := int64(18)
			if compressed {
				need = 22
			}
			if size < need {
				return fmt.Errorf("%w: short COMM chunk", ErrFormat)
			}
			used = need
			if err := h.full(b[:used]); err != nil {
				return err
			}
			if !comm { // a second one has no meaning
				kind := "NONE"
				if compressed {
					kind = string(b[18:22])
				}
				if err := h.setFormat(d, b[:18], kind); err != nil {
					return err
				}
				comm = true
			}
		case "CHAN":
			if layout == nil && size >= 12 {
				used = min(size, corechan.MaxSize)
				if err := h.full(b[:used]); err != nil {
					return err
				}
				layout = append([]byte(nil), b[:used]...)
			}
		case "SSND":
			if ssnd {
				break
			}
			if size != 0 && size < 8 {
				return fmt.Errorf("%w: short SSND chunk", ErrFormat)
			}
			if err := h.full(b[:8]); err != nil {
				return err
			}
			used = 8
			offset := int64(binary.BigEndian.Uint32(b[:]))
			// 0 and all ones are sizes that were never filled in.
			unfinished := (size == 0 || size == math.MaxUint32) &&
				(form == 0 || form == math.MaxUint32 || int64(form)+8 <= h.pos)
			switch {
			case unfinished:
				h.data = -1
			case size < 8+offset:
				return fmt.Errorf("%w: the samples begin behind their chunk", ErrFormat)
			default:
				h.data = size - 8 - offset
			}
			h.at = h.pos + offset
			ssnd = true
			if comm {
				if err := h.skip(offset); err != nil {
					return err
				}
				h.setLayout(d, layout)
				return nil
			}
			if h.rs == nil {
				return fmt.Errorf("%w: the samples come before their description, which takes an input that can seek", ErrUnsupported)
			}
			if unfinished {
				return fmt.Errorf("%w: no COMM chunk", ErrFormat)
			}
		}
		if comm && ssnd {
			h.setLayout(d, layout)
			return nil
		}
		if err := h.skip(size - used + size&1); err != nil {
			return err
		}
	}
	return fmt.Errorf("%w: more than %d chunks", ErrTooLarge, maxChunks)
}

func (h *header) setLayout(d *Reader, chunk []byte) {
	if l, ok := corechan.Layout(chunk, d.f.Channels); ok {
		d.f.Layout = l
	}
}

// setFormat reads the first 18 bytes of the COMM chunk. kind is the
// compression type.
func (h *header) setFormat(d *Reader, b []byte, kind string) error {
	be := binary.BigEndian
	channels := int(be.Uint16(b))
	h.frames = int64(be.Uint32(b[2:]))
	bits := int(be.Uint16(b[6:]))
	rate := extended(b[8:18])
	switch {
	case channels == 0:
		return fmt.Errorf("%w: no channels", ErrFormat)
	case channels > MaxChannels:
		return fmt.Errorf("%w: %d channels", ErrTooLarge, channels)
	case !(rate >= 0.5 && rate <= math.MaxInt32):
		return fmt.Errorf("%w: sample rate %v", ErrFormat, rate)
	}
	layout := audio.Layout(0)
	if channels <= 4 {
		layout = audio.DefaultLayout(channels)
	}
	width := (bits + 7) / 8 // the sample is at the top of these bytes
	d.f = audio.Format{SampleRate: int(math.Round(rate)), Channels: channels, Layout: layout}
	switch kind {
	case "NONE", "twos", "sowt", "in24", "in32":
		switch kind {
		case "in24":
			width = 3
		case "in32":
			width = 4
		}
		if width < 1 || width > 4 || bits > 32 {
			return fmt.Errorf("%w: %d bits", ErrUnsupported, bits)
		}
		d.enc = encS8 + encoding(width-1)
		if kind == "sowt" && width > 1 {
			d.enc = encS16LE + encoding(width-2)
		}
		d.f.BitsPerSample = width * 8
	case "raw ":
		if width != 1 {
			return fmt.Errorf("%w: unsigned samples of %d bits", ErrUnsupported, bits)
		}
		d.enc, d.f.BitsPerSample = encU8, 8
	case "fl32", "FL32":
		d.enc, d.f.BitsPerSample, d.f.Float = encF32, 32, true
	case "fl64", "FL64":
		d.enc, d.f.BitsPerSample, d.f.Float = encF64, 64, true
	case "alaw", "ALAW":
		d.enc, d.f.BitsPerSample = encALaw, 16
	case "ulaw", "ULAW":
		d.enc, d.f.BitsPerSample = encMuLaw, 16
	case "ima4":
		h.ima = true
		d.enc, d.f.BitsPerSample = encS16LE, 16
	case "G722":
		if channels != 1 {
			return fmt.Errorf("%w: G.722 with %d channels", ErrUnsupported, channels)
		}
		h.g722 = true
		d.enc, d.f.BitsPerSample = encS16LE, 16
		// Telephone protocols count G.722 as 8000 Hz; it is 16000.
		if d.f.SampleRate == 8000 {
			d.f.SampleRate = 16000
		}
	default:
		return fmt.Errorf("%w: compression %q", ErrUnsupported, kind)
	}
	d.align = channels * d.enc.width()
	return nil
}

// extended returns the value of an 80-bit floating-point number.
func extended(b []byte) float64 {
	e := binary.BigEndian.Uint16(b)
	v := math.Ldexp(float64(binary.BigEndian.Uint64(b[2:])), int(e&0x7fff)-16383-63)
	if e&0x8000 != 0 {
		v = -v
	}
	return v
}

// Format describes the samples. BitsPerSample is the size a sample is
// stored in: 24 for a file that says it has 20 bits, in 3 bytes. A-law and
// mu-law count as 16 bits, which holds them exactly. A sample rate that is
// not a whole number is rounded.
func (d *Reader) Format() audio.Format { return d.f }

// Length returns the number of frames, or -1 when the header does not say
// and the input cannot seek.
func (d *Reader) Length() int64 { return d.frames }

// SeekFrame moves to a frame, counted from 0. A frame past the end is the
// end. It returns an error that matches audio.ErrNotSeekable, and changes
// nothing, when the input cannot seek. A negative frame is an error and
// changes nothing either.
func (d *Reader) SeekFrame(frame int64) error {
	if d.rs == nil {
		return errNotSeekable
	}
	if frame < 0 {
		return errors.New("aiff: negative frame")
	}
	frame = min(frame, d.frames)
	d.off, d.end = 0, 0
	if d.phone != nil {
		// The decoder says from which byte on it has to go again.
		at := d.phone.Rewind(frame, d.data)
		if _, err := d.rs.Seek(d.start+at, io.SeekStart); err != nil {
			d.err = fmt.Errorf("aiff: %w", err)
			return d.err
		}
		d.err = nil
		return nil
	}
	at := frame * int64(d.align)
	if d.blocks != nil {
		at = frame / imaFrames * imaBytes * int64(d.f.Channels)
	}
	if _, err := d.rs.Seek(d.start+at, io.SeekStart); err != nil {
		d.err = fmt.Errorf("aiff: %w", err)
		return d.err
	}
	if d.blocks != nil {
		d.blocks.Reset(d.data-at, int(frame%imaFrames))
	} else {
		d.left = (d.frames - frame) * int64(d.align)
	}
	d.err = nil
	return nil
}

// next returns the bytes of 1 to max whole frames.
func (d *Reader) next(max int) ([]byte, error) {
	if max < 1 {
		return nil, io.ErrShortBuffer
	}
	if d.end-d.off < d.align {
		if err := d.fill(); err != nil {
			return nil, err
		}
	}
	n := min((d.end-d.off)/d.align, max) * d.align
	b := d.buf[d.off : d.off+n]
	d.off += n
	return b, nil
}

// fill reads until buf holds a whole frame. It does not wait for more, so
// a slow input is not delayed by the size of the buffer.
func (d *Reader) fill() error {
	d.end = copy(d.buf, d.buf[d.off:d.end])
	d.off = 0
	for idle := 0; d.end < d.align; {
		if d.err != nil {
			return d.err // the bytes of a cut-off frame are dropped
		}
		room := d.buf[d.end:]
		if d.left >= 0 && int64(len(room)) > d.left {
			room = room[:d.left]
		}
		if len(room) == 0 {
			d.err = io.EOF
			continue
		}
		n, err := d.r.Read(room)
		d.end += n
		if d.left >= 0 {
			d.left -= int64(n)
		}
		switch {
		case err == io.EOF:
			d.err = io.EOF
		case err != nil:
			d.err = fmt.Errorf("aiff: %w", err)
		case n > 0:
			idle = 0
		default:
			if idle++; idle == 100 {
				d.err = fmt.Errorf("aiff: %w", io.ErrNoProgress)
			}
		}
	}
	return nil
}

// ReadFloat32 implements audio.Source. 64-bit floating-point samples are
// rounded to 32 bits. A file that ends early gives io.EOF after its last
// whole frame.
func (d *Reader) ReadFloat32(dst []float32) (int, error) {
	b, err := d.next(len(dst) / d.f.Channels)
	if err != nil {
		return 0, err
	}
	n := len(b) / d.enc.width()
	dst = dst[:n]
	be, le := binary.BigEndian, binary.LittleEndian
	switch d.enc {
	case encS8:
		for i := range dst {
			dst[i] = float32(int8(b[i])) * (1.0 / 128)
		}
	case encU8:
		for i := range dst {
			dst[i] = float32(int(b[i])-128) * (1.0 / 128)
		}
	case encS16:
		for i := range dst {
			dst[i] = float32(int16(be.Uint16(b[2*i:]))) * (1.0 / (1 << 15))
		}
	case encS16LE:
		for i := range dst {
			dst[i] = float32(int16(le.Uint16(b[2*i:]))) * (1.0 / (1 << 15))
		}
	case encS24:
		for i := range dst {
			v := b[3*i : 3*i+3 : 3*i+3]
			dst[i] = float32(int32(uint32(v[0])<<24|uint32(v[1])<<16|uint32(v[2])<<8)>>8) * (1.0 / (1 << 23))
		}
	case encS24LE:
		for i := range dst {
			v := b[3*i : 3*i+3 : 3*i+3]
			dst[i] = float32(int32(uint32(v[0])<<8|uint32(v[1])<<16|uint32(v[2])<<24)>>8) * (1.0 / (1 << 23))
		}
	case encS32:
		for i := range dst {
			dst[i] = float32(int32(be.Uint32(b[4*i:]))) * (1.0 / (1 << 31))
		}
	case encS32LE:
		for i := range dst {
			dst[i] = float32(int32(le.Uint32(b[4*i:]))) * (1.0 / (1 << 31))
		}
	case encF32:
		for i := range dst {
			dst[i] = math.Float32frombits(be.Uint32(b[4*i:]))
		}
	case encF64:
		for i := range dst {
			dst[i] = float32(math.Float64frombits(be.Uint64(b[8*i:])))
		}
	case encALaw:
		for i := range dst {
			dst[i] = float32(aLaw[b[i]]) * (1.0 / (1 << 15))
		}
	case encMuLaw:
		for i := range dst {
			dst[i] = float32(muLaw[b[i]]) * (1.0 / (1 << 15))
		}
	}
	return n, nil
}

// ReadInt32 implements audio.IntSource. For a floating-point file it
// returns an error that matches ErrUnsupported.
func (d *Reader) ReadInt32(dst []int32) (int, error) {
	if d.f.Float {
		return 0, errFloatInt
	}
	b, err := d.next(len(dst) / d.f.Channels)
	if err != nil {
		return 0, err
	}
	n := len(b) / d.enc.width()
	dst = dst[:n]
	be, le := binary.BigEndian, binary.LittleEndian
	switch d.enc {
	case encS8:
		for i := range dst {
			dst[i] = int32(int8(b[i]))
		}
	case encU8:
		for i := range dst {
			dst[i] = int32(b[i]) - 128
		}
	case encS16:
		for i := range dst {
			dst[i] = int32(int16(be.Uint16(b[2*i:])))
		}
	case encS16LE:
		for i := range dst {
			dst[i] = int32(int16(le.Uint16(b[2*i:])))
		}
	case encS24:
		for i := range dst {
			v := b[3*i : 3*i+3 : 3*i+3]
			dst[i] = int32(uint32(v[0])<<24|uint32(v[1])<<16|uint32(v[2])<<8) >> 8
		}
	case encS24LE:
		for i := range dst {
			v := b[3*i : 3*i+3 : 3*i+3]
			dst[i] = int32(uint32(v[0])<<8|uint32(v[1])<<16|uint32(v[2])<<24) >> 8
		}
	case encS32:
		for i := range dst {
			dst[i] = int32(be.Uint32(b[4*i:]))
		}
	case encS32LE:
		for i := range dst {
			dst[i] = int32(le.Uint32(b[4*i:]))
		}
	case encALaw:
		for i := range dst {
			dst[i] = int32(aLaw[b[i]])
		}
	case encMuLaw:
		for i := range dst {
			dst[i] = int32(muLaw[b[i]])
		}
	}
	return n, nil
}

// aLaw and muLaw hold the 16-bit value of every G.711 code.
var aLaw, muLaw = func() (a, u [256]int16) {
	for i := range 256 {
		c := i ^ 0x55
		v := c&15<<4 + 8
		if seg := c >> 4 & 7; seg > 0 {
			v = (v + 0x100) << (seg - 1)
		}
		if c&0x80 == 0 {
			v = -v
		}
		a[i] = int16(v)

		c = ^i & 0xff
		v = (c&15<<3+0x84)<<(c>>4&7) - 0x84
		if c&0x80 != 0 {
			v = -v
		}
		u[i] = int16(v)
	}
	return a, u
}()
