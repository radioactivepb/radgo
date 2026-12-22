package wav

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// WriterOptions are the options of NewWriter. A nil *WriterOptions means
// the zero value.
type WriterOptions struct {
	// Frames is the length of the file in frames, when it is known
	// before. It matters only for an output that cannot seek: the header
	// is written first, so without Frames it says that the size is
	// unknown, which some programs do not read. Zero means not known.
	Frames int64

	// Large lets the file grow over 4 GiB. It reserves 36 bytes in the
	// header, and a file that does pass 4 GiB becomes an RF64 file. When
	// false, writes past the limit fail with ErrTooLarge. It is not
	// needed when Frames already says that the file is that large, nor
	// for an output that cannot seek when Frames is zero.
	Large bool
}

// Writer writes a WAVE file. Use it from one goroutine at a time.
type Writer struct {
	w      io.Writer
	ws     io.WriteSeeker // nil when w cannot seek
	start  int64          // offset of the file in ws
	f      audio.Format
	enc    encoding
	bits   int // valid bits of a sample
	large  bool
	want   int64 // WriterOptions.Frames
	data   int64 // bytes of samples written
	max    int64 // limit of data
	buf    []byte
	err    error
	closed bool
}

// NewWriter writes the header of a WAVE file to w and returns a Writer
// for its samples. If w is an io.WriteSeeker that can seek, Close goes
// back and fills in the sizes; otherwise see WriterOptions.Frames. A
// file opened with os.O_APPEND does not work, since its writes always go
// to the end.
//
// The file gets the sample rate, channels and layout of f, and samples
// of f.BitsPerSample bits, integer or f.Float. Zero bits means 16, or 32
// for Float, so the format of any decoder is accepted. Integers can have
// 1 to 32 bits; they are stored in 8, 16, 24 or 32, at the top of them.
// Zero Layout means the default for the number of channels.
//
// NewWriter returns an error for a format that a WAVE file cannot hold.
func NewWriter(w io.Writer, f audio.Format, opt *WriterOptions) (*Writer, error) {
	if opt == nil {
		opt = &WriterOptions{}
	}
	e := &Writer{w: w, f: f, bits: f.BitsPerSample, want: opt.Frames}
	if e.bits == 0 {
		e.bits = 16
		if f.Float {
			e.bits = 32
		}
	}
	switch {
	case f.Float && e.bits == 32:
		e.enc = encF32
	case f.Float && e.bits == 64:
		e.enc = encF64
	case !f.Float && e.bits >= 1 && e.bits <= 32:
		e.enc = encU8 + encoding((e.bits-1)/8)
	default:
		return nil, fmt.Errorf("%w: %d bits per sample", ErrUnsupported, e.bits)
	}
	switch {
	case f.Channels < 1 || f.Channels > MaxChannels:
		return nil, fmt.Errorf("%w: %d channels", ErrUnsupported, f.Channels)
	case f.SampleRate < 1 || f.SampleRate > math.MaxInt32:
		return nil, fmt.Errorf("%w: sample rate %d", ErrUnsupported, f.SampleRate)
	case f.Layout != 0 && f.Layout.Channels() != f.Channels:
		return nil, fmt.Errorf("wav: a layout of %d speakers for %d channels", f.Layout.Channels(), f.Channels)
	case opt.Frames < 0 || opt.Frames > math.MaxInt64/2/int64(e.align()):
		return nil, fmt.Errorf("wav: length of %d frames", opt.Frames)
	}
	if ws, ok := w.(io.WriteSeeker); ok {
		if pos, err := ws.Seek(0, io.SeekCurrent); err == nil {
			e.ws, e.start = ws, pos
		}
	}
	size := int64(-1)
	if opt.Frames > 0 {
		size = opt.Frames * int64(e.align())
	}
	small := int64(unknown32) - 2 - int64(len(e.header(-1))) // the RIFF size stays below unknown32
	e.large = opt.Large || size > small
	e.max = math.MaxInt64 / 2
	if !e.large && (e.ws != nil || size >= 0) {
		e.max = small
	}
	if err := e.write(e.header(size)); err != nil {
		return nil, err
	}
	e.buf = make([]byte, max(bufSize/e.align(), 1)*e.align())
	return e, nil
}

func (e *Writer) align() int { return e.enc.width() * e.f.Channels }

// header returns everything before the samples, for a size of the samples
// in bytes or -1. Its length does not depend on size.
func (e *Writer) header(size int64) []byte {
	le := binary.LittleEndian
	tag := uint16(tagPCM)
	if e.f.Float {
		tag = tagFloat
	}
	width := e.enc.width()
	mask := e.f.Layout
	def := audio.DefaultLayout(e.f.Channels)
	if mask == 0 {
		mask = def
	}
	// Microsoft asks for the extensible header when the plain one leaves
	// something open.
	ext := e.f.Channels > 2 || mask != def || !e.f.Float && (e.bits > 16 || e.bits != width*8)

	b := make([]byte, 12, 128)
	copy(b, "RIFF")
	copy(b[8:], "WAVE")
	if e.large {
		b = append(b, "JUNK\x1c\x00\x00\x00"...)
		b = append(b, make([]byte, 28)...)
	}
	n := uint32(16)
	if ext {
		n = 40
	} else if e.f.Float {
		n = 18
	}
	b = append(b, "fmt "...)
	b = le.AppendUint32(b, n)
	if ext {
		b = le.AppendUint16(b, tagExtensible)
	} else {
		b = le.AppendUint16(b, tag)
	}
	b = le.AppendUint16(b, uint16(e.f.Channels))
	b = le.AppendUint32(b, uint32(e.f.SampleRate))
	b = le.AppendUint32(b, uint32(min(int64(e.f.SampleRate)*int64(e.align()), math.MaxUint32)))
	b = le.AppendUint16(b, uint16(e.align()))
	b = le.AppendUint16(b, uint16(width*8))
	if ext {
		b = le.AppendUint16(b, 22)
		b = le.AppendUint16(b, uint16(e.bits))
		b = le.AppendUint32(b, uint32(mask))
		b = le.AppendUint16(b, tag)
		b = append(b, guidTail...)
	} else if e.f.Float {
		b = le.AppendUint16(b, 0)
	}
	frames := size / int64(e.align())
	if e.f.Float { // formats other than PCM have a fact chunk
		b = append(b, "fact\x04\x00\x00\x00"...)
		if size < 0 || frames > unknown32 {
			b = le.AppendUint32(b, unknown32)
		} else {
			b = le.AppendUint32(b, uint32(frames))
		}
	}
	b = append(b, "data"...)
	riff := int64(len(b)) + 4 - 8 + size + size&1
	switch {
	case size < 0:
		le.PutUint32(b[4:], unknown32)
		b = le.AppendUint32(b, unknown32)
	case riff < unknown32:
		le.PutUint32(b[4:], uint32(riff))
		b = le.AppendUint32(b, uint32(size))
	default:
		copy(b, "RF64")
		le.PutUint32(b[4:], unknown32)
		copy(b[12:], "ds64")
		le.PutUint64(b[20:], uint64(riff))
		le.PutUint64(b[28:], uint64(size))
		le.PutUint64(b[36:], uint64(frames))
		b = le.AppendUint32(b, unknown32)
	}
	return b
}

func (e *Writer) write(b []byte) error {
	if e.err != nil {
		return e.err
	}
	n, err := e.w.Write(b)
	if err == nil && n < len(b) {
		err = io.ErrShortWrite
	}
	if err != nil {
		e.err = fmt.Errorf("wav: %w", err)
	}
	return e.err
}

// check tells if n samples can be written now.
func (e *Writer) check(n int) error {
	switch {
	case e.err != nil:
		return e.err
	case e.closed:
		return errors.New("wav: write after Close")
	case n%e.f.Channels != 0:
		return fmt.Errorf("wav: %d samples are not whole frames of %d channels", n, e.f.Channels)
	case int64(n)*int64(e.enc.width()) > e.max-e.data:
		return fmt.Errorf("%w: a file over 4 GiB needs WriterOptions.Large", ErrTooLarge)
	}
	return nil
}

// put writes the first n samples of buf.
func (e *Writer) put(n int) error {
	b := e.buf[:n*e.enc.width()]
	if err := e.write(b); err != nil {
		return err
	}
	e.data += int64(len(b))
	return nil
}

// WriteFloat32 writes interleaved samples with full scale -1 to 1, as
// audio.Source gives them. len(src) must be a multiple of the channel
// count. For an integer file samples are rounded to the nearest value,
// without dither, ones outside the range are clipped, and NaN is
// written as 0. src is not kept.
//
// Nothing is written when the error is about the arguments or matches
// ErrTooLarge. An error of the output is returned by all later calls.
func (e *Writer) WriteFloat32(src []float32) error {
	if err := e.check(len(src)); err != nil {
		return err
	}
	for len(src) > 0 {
		n := min(len(src), len(e.buf)/e.enc.width())
		switch e.enc {
		case encF32:
			for i, v := range src[:n] {
				binary.LittleEndian.PutUint32(e.buf[4*i:], math.Float32bits(v))
			}
		case encF64:
			for i, v := range src[:n] {
				binary.LittleEndian.PutUint64(e.buf[8*i:], math.Float64bits(float64(v)))
			}
		default:
			scale := float64(int64(1) << (e.bits - 1))
			for i, v := range src[:n] {
				x := math.RoundToEven(float64(v) * scale)
				if x != x {
					x = 0
				}
				e.putInt(i, int32(max(min(x, scale-1), -scale)))
			}
		}
		if err := e.put(n); err != nil {
			return err
		}
		src = src[n:]
	}
	return nil
}

// WriteInt32 writes interleaved samples as integers in the range of
// Format.BitsPerSample, as audio.IntSource gives them; ones outside it
// are clipped. For a floating-point file it returns an error that
// matches ErrUnsupported. Otherwise it is like WriteFloat32.
func (e *Writer) WriteInt32(src []int32) error {
	if e.f.Float {
		return errFloatInt
	}
	if err := e.check(len(src)); err != nil {
		return err
	}
	top := int32(1<<(e.bits-1) - 1)
	for len(src) > 0 {
		n := min(len(src), len(e.buf)/e.enc.width())
		for i, v := range src[:n] {
			e.putInt(i, max(min(v, top), -top-1))
		}
		if err := e.put(n); err != nil {
			return err
		}
		src = src[n:]
	}
	return nil
}

// putInt stores sample i in buf.
func (e *Writer) putInt(i int, v int32) {
	switch e.enc {
	case encU8:
		e.buf[i] = byte(v<<(8-e.bits) + 128)
	case encS16:
		binary.LittleEndian.PutUint16(e.buf[2*i:], uint16(v<<(16-e.bits)))
	case encS24:
		v <<= 24 - e.bits
		b := e.buf[3*i : 3*i+3 : 3*i+3]
		b[0], b[1], b[2] = byte(v), byte(v>>8), byte(v>>16)
	case encS32:
		binary.LittleEndian.PutUint32(e.buf[4*i:], uint32(v)<<(32-e.bits))
	}
}

// Close finishes the file: it writes the padding byte, if any, and, when the
// output can seek, the sizes in the header, and leaves the output at the
// end of the file. It does not close the output. It returns an error
// when the output cannot seek and the number of frames written is not
// WriterOptions.Frames, since the header is then wrong. A second Close
// does nothing.
func (e *Writer) Close() error {
	if e.closed {
		return nil
	}
	e.closed = true
	// Without a size in the header a reader would take the padding for a
	// sample.
	if e.data&1 != 0 && (e.ws != nil || e.want > 0) {
		e.write([]byte{0})
	}
	if e.err != nil {
		return e.err
	}
	frames := e.data / int64(e.align())
	if e.ws == nil {
		if e.want > 0 && frames != e.want {
			return fmt.Errorf("wav: wrote %d frames, but the header says %d", frames, e.want)
		}
		return nil
	}
	if _, err := e.ws.Seek(e.start, io.SeekStart); err != nil {
		return fmt.Errorf("wav: %w", err)
	}
	h := e.header(e.data)
	if err := e.write(h); err != nil {
		return err
	}
	if _, err := e.ws.Seek(e.start+int64(len(h))+e.data+e.data&1, io.SeekStart); err != nil {
		return fmt.Errorf("wav: %w", err)
	}
	return nil
}
