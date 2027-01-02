// Package wav reads and writes WAVE audio files (.wav).
//
// Reader decodes PCM of 8, 16, 24 and 32 bits, floating point of 32 and
// 64 bits, A-law and mu-law (G.711), and IMA and Microsoft ADPCM, with the
// plain and the extensible header, from RIFF files and from the 64-bit forms
// RF64 and BW64 (EBU Tech 3306, ITU-R BS.2088). Writer makes PCM and
// floating-point files.
//
// Both use the types of media/audio: a Reader is an audio.Decoder, so
// everything that takes an audio.Source can play or convert it. For tags
// and other metadata this package does nothing: it skips those chunks.
//
// NewTrackReader reads uncompressed sound, A-law, mu-law and ADPCM from a
// track of a Matroska, MP4, MOV, CAF or AVI file the same way.
//
// # Quick start
//
//	f, err := os.Open("bell.wav")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	r, err := wav.NewReader(f, nil)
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
// To save samples, create a Writer with the format, write, and Close it:
//
//	w, err := wav.NewWriter(f, audio.Format{SampleRate: 48000, Channels: 1}, nil)
//	...
//	w.WriteFloat32(samples)
//	err = w.Close()
//
// # Sizes that are wrong
//
// Programs that record into a pipe, or that stop before they finish the
// file, leave a size of 0 or 0xFFFFFFFF in the header. Reader then
// reads to the end of the input. A size larger than the input ends at
// the end of the input. In both cases bytes after the samples that are
// not audio cannot be told apart from it. Options.IgnoreSize does the
// same for a header whose size looks right but is not.
//
// # Telephone recordings
//
// G.722 (16 kHz in 64 kbit/s) and G.726 of 2 to 5 bits a sample (with
// G.721, its 32 kbit/s) are decoded into 16-bit samples, one channel only.
// Each sample depends on all before it: a Reader keeps the decoder's state
// at places it has passed, so that a seek is exact, and a first seek far
// ahead decodes its way there.
//
// WAVE files pack the codes of G.726 in two ways, and only the format tag
// tells them apart: 0x45 and 0x64 fill a byte from the top, as FFmpeg
// writes them, and 0x40 (G.721, as libsndfile writes it) from the bottom.
//
// G.726 follows the Recommendation, as Sun's reference code does. FFmpeg's
// decoder gives slightly different samples at 24 and 32 kbit/s, and very
// different ones at 40 kbit/s: a 40 kbit/s file that FFmpeg encoded sounds
// distorted here.
//
// # Not supported
//
// Other compressed codecs (MP3 in WAVE, and the other ADPCM of telephones,
// G.723.1, G.727 and Antex's G.723), big-endian RIFX files and Sony Wave64
// files give an error that matches ErrUnsupported or ErrFormat.
//
// # ADPCM
//
// ADPCM stores 4 bits a sample in blocks that each decode alone; samples
// come as 16 bits. The last block of a file is decoded whole, so that a few
// frames of padding can follow the sound, as other decoders give it too.
// FFmpeg and this package round IMA ADPCM of WAVE files alike; SoX and
// libsndfile differ from both by a few units. QuickTime's "ima4" is decoded
// as they do, from the start of each block, which FFmpeg does a little
// differently.
//
// # Patents
//
// G.711 (A-law and mu-law) dates from 1972, G.722 from 1988, G.726 from 1990,
// and IMA and Microsoft ADPCM from the early 1990s: patents on them have run
// out. This is no legal advice.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Checked against ffmpeg in both directions.
package wav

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
	"git.radon.win/radon/radgo/radlib/media/internal/g72x"
)

// Errors returned, possibly wrapped.
var (
	// ErrFormat means that the input is not a WAVE file or its header is
	// broken.
	ErrFormat = errors.New("wav: not a valid WAVE file")
	// ErrUnsupported means a valid file with a codec or sample size this
	// package does not have. It matches media.ErrUnsupported and
	// errors.ErrUnsupported.
	ErrUnsupported = errs.Kind("wav: unsupported format", media.ErrUnsupported)
	// ErrTooLarge means that a file has more than MaxChannels channels
	// or an unreasonable number of chunks before its samples, or that a
	// Writer would pass the 4 GiB limit of the format (see
	// WriterOptions.Large). It matches media.ErrTooLarge.
	ErrTooLarge = errs.Kind("wav: too large", media.ErrTooLarge)
)

// MaxChannels is the largest number of channels that Reader and Writer
// accept.
const MaxChannels = 1024

const (
	maxChunks = 1 << 16 // chunks before the samples
	bufSize   = 32 << 10
	unknown32 = 0xFFFFFFFF // a 32-bit size that is not known or is in ds64
)

// Format tags in the fmt chunk.
const (
	tagPCM        = 1
	tagMSADPCM    = 2
	tagFloat      = 3
	tagIMAADPCM   = 0x11
	tagALaw       = 6
	tagMuLaw      = 7
	tagG721       = 0x40
	tagG726       = 0x45
	tagG726APICOM = 0x64
	tagG722       = 0x28f
	tagExtensible = 0xFFFE
)

// guidTail is the end of the GUIDs that stand for a format tag in an
// extensible header; the tag is in the first two bytes.
const guidTail = "\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71"

// encoding is how one sample is stored.
type encoding uint8

const (
	encU8 encoding = iota
	encS16
	encS24
	encS32
	encF32
	encF64
	encALaw
	encMuLaw
)

// width returns the bytes of one sample.
func (e encoding) width() int { return [...]int{1, 2, 3, 4, 4, 8, 1, 1}[e] }

// Options are the options of NewReader. A nil *Options means the zero
// value.
type Options struct {
	// IgnoreSize makes the Reader take everything after the header as
	// samples, whatever size the header gives. It is for files with a
	// size that is wrong but looks right, such as one that wrapped
	// around at 4 GiB or a recording that is still growing.
	IgnoreSize bool
}

// Reader decodes a WAVE file. It implements audio.Decoder and
// audio.IntSource. Use it from one goroutine at a time.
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

	track *track // nil for a WAVE file

	// ADPCM in a WAVE file: r is blocks, which reads the file's input.
	blocks      *adpcm.Stream
	input       io.Reader
	blockAlign  int
	blockFrames int
	data        int64 // bytes of blocks, or -1
	adpcmKind   adpcm.Kind
	extra       []byte // behind the fmt chunk's 18 bytes

	// G.722 and G.726: r is phone, which reads the file's input, of which
	// data bytes are codes. codeBits is 0 for G.722.
	phone    *g72x.Stream
	codeBits int
	packing  g72x.Packing
	isPhone  bool
}

var (
	_ audio.Decoder   = (*Reader)(nil)
	_ audio.IntSource = (*Reader)(nil)
)

// NewReader reads the header of a WAVE file and returns a Reader at its
// first frame. The file begins at r's current position. If r is an
// io.ReadSeeker that can seek, SeekFrame works, and the length is
// checked against the size of the input. A nil opt means the defaults.
//
// NewReader reads no more than the header, and the Reader does not close
// r. It returns an error that matches ErrFormat, ErrUnsupported or
// ErrTooLarge, or the error of r.
func NewReader(r io.Reader, opt *Options) (*Reader, error) {
	d := &Reader{r: r, frames: -1, left: -1}
	var base, size int64
	if rs, ok := r.(io.ReadSeeker); ok {
		var err error
		if base, err = rs.Seek(0, io.SeekCurrent); err == nil {
			if size, err = rs.Seek(0, io.SeekEnd); err == nil {
				if _, err = rs.Seek(base, io.SeekStart); err != nil {
					return nil, fmt.Errorf("wav: %w", err)
				}
				d.rs = rs
			}
		}
	}
	h := header{r: r, rs: d.rs}
	data, err := h.read(d)
	if err != nil {
		return nil, err
	}
	if opt != nil && opt.IgnoreSize {
		data = -1
	}
	if d.rs != nil {
		// h.pos may lie past the end after skipping a chunk with a wrong
		// size, but then reading the next chunk has failed.
		d.start = base + h.pos
		if rest := max(size-d.start, 0); data < 0 || data > rest {
			data = rest
		}
	}
	switch {
	case d.isPhone:
		stream, ok := g72x.New(r, d.codeBits, d.packing, data)
		if !ok {
			return nil, fmt.Errorf("%w: codes of %d bits", ErrUnsupported, d.codeBits)
		}
		d.data, d.phone = data, stream
		d.input, d.r = r, stream
		if data >= 0 {
			d.frames = g72x.Frames(d.codeBits, data)
		}
	case d.blockAlign > 0:
		dec, err := adpcm.New(d.adpcmKind, d.f.Channels, d.blockAlign, d.extra)
		if err != nil {
			return nil, fmt.Errorf("%w: ADPCM blocks of %d bytes", ErrFormat, d.blockAlign)
		}
		d.data, d.blockFrames = data, dec.Frames(d.blockAlign)
		d.blocks = adpcm.NewStream(r, dec, data)
		d.input, d.r = r, d.blocks
		// A length that does not fit in an int64 is no length.
		if data >= 0 && data/int64(d.blockAlign) < math.MaxInt64/int64(d.blockFrames) {
			n := data / int64(d.blockAlign)
			d.frames = n*int64(d.blockFrames) + int64(dec.Frames(int(data%int64(d.blockAlign))))
		}
	case data >= 0:
		d.frames = data / int64(d.align)
		d.left = d.frames * int64(d.align)
	}
	d.buf = make([]byte, max(bufSize/d.align, 1)*d.align)
	return d, nil
}

// header reads the chunks before the samples.
type header struct {
	r   io.Reader
	rs  io.ReadSeeker
	pos int64
}

func (h *header) full(b []byte) error {
	n, err := io.ReadFull(h.r, b)
	h.pos += int64(n)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return fmt.Errorf("%w: it ends before the samples", ErrFormat)
	}
	if err != nil {
		return fmt.Errorf("wav: %w", err)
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
		return fmt.Errorf("wav: %w", err)
	}
	h.pos += n
	return nil
}

// read reads up to the first sample, sets the format of d and returns
// the size of the samples in bytes, or -1 when it is not known.
func (h *header) read(d *Reader) (int64, error) {
	var b [40]byte
	if err := h.full(b[:12]); err != nil {
		return 0, err
	}
	form, riff := string(b[:4]), binary.LittleEndian.Uint32(b[4:])
	switch form {
	case "RIFF", "RF64", "BW64":
	case "RIFX":
		return 0, fmt.Errorf("%w: big-endian RIFX file", ErrUnsupported)
	default:
		return 0, ErrFormat
	}
	if string(b[8:12]) != "WAVE" {
		return 0, ErrFormat
	}
	data64 := int64(-1) // from ds64
	haveFmt := false
	for range maxChunks {
		if err := h.full(b[:8]); err != nil {
			return 0, err
		}
		id, size := string(b[:4]), binary.LittleEndian.Uint32(b[4:])
		used := 0
		switch id {
		case "data":
			if !haveFmt {
				return 0, fmt.Errorf("%w: no fmt chunk before the samples", ErrFormat)
			}
			switch {
			case size == unknown32:
				return data64, nil // -1 without a ds64
			case size == 0 && (riff == 0 || riff == unknown32 || int64(riff)+8 <= h.pos):
				return -1, nil // never filled in
			}
			return int64(size), nil
		case "ds64":
			if size >= 28 && form != "RIFF" {
				if err := h.full(b[:16]); err != nil {
					return 0, err
				}
				used = 16
				// 0 is a size that was never filled in.
				if v := binary.LittleEndian.Uint64(b[8:]); v > 0 && v <= math.MaxInt64 {
					data64 = int64(v)
				}
			}
		case "fmt ":
			if size < 14 {
				return 0, fmt.Errorf("%w: short fmt chunk", ErrFormat)
			}
			var fmtBody [maxFormat]byte
			used = int(min(size, maxFormat))
			if err := h.full(fmtBody[:used]); err != nil {
				return 0, err
			}
			if !haveFmt { // a second one has no meaning
				if err := d.setFormat(fmtBody[:used]); err != nil {
					return 0, err
				}
				haveFmt = true
			}
		}
		if err := h.skip(int64(size) - int64(used) + int64(size&1)); err != nil {
			return 0, err
		}
	}
	return 0, fmt.Errorf("%w: more than %d chunks before the samples", ErrTooLarge, maxChunks)
}

// maxFormat is the most of a fmt chunk that is read: Microsoft's ADPCM with
// the largest table of predictors.
const maxFormat = 22 + 4*256

// setFormat reads the body of the fmt chunk, 14 to maxFormat bytes.
func (d *Reader) setFormat(b []byte) error {
	le := binary.LittleEndian
	tag := le.Uint16(b)
	channels := int(le.Uint16(b[2:]))
	rate := le.Uint32(b[4:])
	align := int(le.Uint16(b[12:]))
	bits := 0
	if len(b) >= 16 {
		bits = int(le.Uint16(b[14:]))
	} else if channels > 0 {
		bits = align / channels * 8 // WAVEFORMAT without a sample size
	}
	layout := audio.DefaultLayout(channels)
	if tag == tagExtensible {
		if len(b) < 40 {
			return fmt.Errorf("%w: short extensible fmt chunk", ErrFormat)
		}
		if string(b[26:40]) != guidTail {
			return fmt.Errorf("%w: codec %x", ErrUnsupported, b[24:40])
		}
		tag = le.Uint16(b[24:])
		layout = audio.LayoutFromMask(le.Uint32(b[20:]), channels)
	}
	switch {
	case channels == 0:
		return fmt.Errorf("%w: no channels", ErrFormat)
	case channels > MaxChannels:
		return fmt.Errorf("%w: %d channels", ErrTooLarge, channels)
	case rate == 0 || rate > math.MaxInt32:
		return fmt.Errorf("%w: sample rate %d", ErrFormat, rate)
	}
	// A sample may be stored in more bytes than it has bits (20 bits in
	// 3 bytes, 24 in 4), at the top of them. The frame size tells, unless
	// it makes no sense.
	width := (bits + 7) / 8
	if w := align / channels; tag == tagPCM && align%channels == 0 && w > width && w <= 4 {
		width = w
	}
	d.f = audio.Format{SampleRate: int(rate), Channels: channels, Layout: layout, BitsPerSample: width * 8}
	switch tag {
	case tagMSADPCM, tagIMAADPCM:
		return d.setADPCM(tag, bits, align, b)
	case tagG721, tagG726, tagG726APICOM, tagG722:
		return d.setPhone(tag, bits, le.Uint32(b[8:]))
	}
	switch {
	case bits == 0:
		return fmt.Errorf("%w: no sample size", ErrFormat)
	case tag == tagPCM && width <= 4:
		d.enc = encU8 + encoding(width-1)
	case tag == tagFloat && (bits == 32 && width == 4 || bits == 64 && width == 8):
		d.enc = encF32
		if width == 8 {
			d.enc = encF64
		}
		d.f.Float = true
	case tag == tagALaw && width == 1:
		d.enc, d.f.BitsPerSample = encALaw, 16
	case tag == tagMuLaw && width == 1:
		d.enc, d.f.BitsPerSample = encMuLaw, 16
	default:
		return fmt.Errorf("%w: codec 0x%04x with %d bits in %d bytes", ErrUnsupported, tag, bits, width)
	}
	d.align = channels * width
	return nil
}

// setADPCM finishes setFormat for ADPCM, whose blocks become 16-bit samples.
func (d *Reader) setADPCM(tag uint16, bits, align int, b []byte) error {
	d.adpcmKind = adpcm.IMA
	if tag == tagMSADPCM {
		d.adpcmKind = adpcm.MS
	}
	switch {
	case bits != 4:
		// IMA also has 3 bits a sample, which nothing writes.
		return fmt.Errorf("%w: ADPCM of %d bits", ErrUnsupported, bits)
	case d.f.Channels > adpcm.MaxChannels:
		return fmt.Errorf("%w: ADPCM with %d channels", ErrUnsupported, d.f.Channels)
	case align < 7*d.f.Channels:
		return fmt.Errorf("%w: ADPCM blocks of %d bytes", ErrFormat, align)
	}
	if len(b) > 18 {
		n := int(binary.LittleEndian.Uint16(b[16:]))
		d.extra = append([]byte(nil), b[18:min(len(b), 18+n)]...)
	}
	d.blockAlign, d.align = align, 2*d.f.Channels
	d.enc, d.f.BitsPerSample = encS16, 16
	return nil
}

// setPhone finishes setFormat for G.722 and G.726, whose codes become 16-bit
// samples. byteRate is what the header says of the bytes of a second.
func (d *Reader) setPhone(tag uint16, bits int, byteRate uint32) error {
	if d.f.Channels != 1 {
		// How codecs of telephones share a file between channels is not
		// written down anywhere that is known.
		return fmt.Errorf("%w: G.72x with %d channels", ErrUnsupported, d.f.Channels)
	}
	switch tag {
	case tagG722:
		// Telephone protocols count G.722 as 8000 Hz; it is 16000.
		if d.f.SampleRate == 8000 {
			d.f.SampleRate = 16000
		}
	case tagG721:
		d.codeBits = 4
	default:
		if bits == 0 {
			bits = int((uint64(byteRate)*8 + uint64(d.f.SampleRate)/2) / uint64(d.f.SampleRate))
		}
		if bits < 2 || bits > 5 {
			return fmt.Errorf("%w: G.726 of %d bits", ErrUnsupported, bits)
		}
		d.codeBits, d.packing = bits, g72x.HighFirst
	}
	d.isPhone, d.align = true, 2
	d.enc, d.f.BitsPerSample = encS16, 16
	return nil
}

// Format describes the samples. BitsPerSample is the size a sample is
// stored in: 24 for a file that says it has 20 valid bits in 3 bytes.
// A-law, mu-law, ADPCM, G.722 and G.726 count as 16 bits, which holds them
// exactly.
func (d *Reader) Format() audio.Format { return d.f }

// Length returns the number of frames, or -1 when the header does not
// say and the input cannot seek.
func (d *Reader) Length() int64 { return d.frames }

// SeekFrame moves to a frame, counted from 0. A frame past the end is
// the end. It returns an error that matches audio.ErrNotSeekable, and
// changes nothing, when the input cannot seek. A negative frame is an error
// and changes nothing either.
func (d *Reader) SeekFrame(frame int64) error {
	if d.track != nil {
		return d.seekTrack(frame)
	}
	if d.rs == nil {
		return errNotSeekable
	}
	if frame < 0 {
		return errors.New("wav: negative frame")
	}
	frame = min(frame, d.frames)
	d.off, d.end = 0, 0
	if d.blocks != nil {
		return d.seekBlock(frame)
	}
	if d.phone != nil {
		// The decoder says from which byte on it has to go again.
		at := d.phone.Rewind(frame, d.data)
		if _, err := d.rs.Seek(d.start+at, io.SeekStart); err != nil {
			d.err = fmt.Errorf("wav: %w", err)
			return d.err
		}
		d.err = nil
		return nil
	}
	if _, err := d.rs.Seek(d.start+frame*int64(d.align), io.SeekStart); err != nil {
		d.err = fmt.Errorf("wav: %w", err)
		return d.err
	}
	d.left = (d.frames - frame) * int64(d.align)
	d.err = nil
	return nil
}

// seekBlock goes to the block that holds a frame.
func (d *Reader) seekBlock(frame int64) error {
	n := frame / int64(d.blockFrames)
	at := min(n*int64(d.blockAlign), d.data)
	if _, err := d.input.(io.Seeker).Seek(d.start+at, io.SeekStart); err != nil {
		d.err = fmt.Errorf("wav: %w", err)
		return d.err
	}
	d.blocks.Reset(d.data-at, int(frame-n*int64(d.blockFrames)))
	d.err = nil
	return nil
}

var (
	errNotSeekable = errs.Kind("wav: input is not seekable", audio.ErrNotSeekable)
	errFloatInt    = errs.Kind("wav: integer samples of a floating-point file", ErrUnsupported)
)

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

// fill reads until buf holds a whole frame. It does not wait for more,
// so a slow input is not delayed by the size of the buffer.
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
		case d.track != nil && errors.Is(err, audio.ErrDamaged):
			return err // once: the next read goes on behind it
		case err == io.EOF:
			d.err = io.EOF
		case err != nil:
			d.err = fmt.Errorf("wav: %w", err)
		case n > 0:
			idle = 0
		default:
			if idle++; idle == 100 {
				d.err = fmt.Errorf("wav: %w", io.ErrNoProgress)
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
	switch d.enc {
	case encU8:
		for i := range dst {
			dst[i] = float32(int(b[i])-128) * (1.0 / 128)
		}
	case encS16:
		for i := range dst {
			dst[i] = float32(int16(binary.LittleEndian.Uint16(b[2*i:]))) * (1.0 / (1 << 15))
		}
	case encS24:
		for i := range dst {
			v := b[3*i : 3*i+3 : 3*i+3]
			dst[i] = float32(int32(uint32(v[0])<<8|uint32(v[1])<<16|uint32(v[2])<<24)>>8) * (1.0 / (1 << 23))
		}
	case encS32:
		for i := range dst {
			dst[i] = float32(int32(binary.LittleEndian.Uint32(b[4*i:]))) * (1.0 / (1 << 31))
		}
	case encF32:
		for i := range dst {
			dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
		}
	case encF64:
		for i := range dst {
			dst[i] = float32(math.Float64frombits(binary.LittleEndian.Uint64(b[8*i:])))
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

// ReadInt32 implements audio.IntSource. 8-bit samples, which a file
// stores as 0 to 255, come as -128 to 127. For a floating-point file it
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
	switch d.enc {
	case encU8:
		for i := range dst {
			dst[i] = int32(b[i]) - 128
		}
	case encS16:
		for i := range dst {
			dst[i] = int32(int16(binary.LittleEndian.Uint16(b[2*i:])))
		}
	case encS24:
		for i := range dst {
			v := b[3*i : 3*i+3 : 3*i+3]
			dst[i] = int32(uint32(v[0])<<8|uint32(v[1])<<16|uint32(v[2])<<24) >> 8
		}
	case encS32:
		for i := range dst {
			dst[i] = int32(binary.LittleEndian.Uint32(b[4*i:]))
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
