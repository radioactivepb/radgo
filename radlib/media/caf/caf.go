// Package caf reads Core Audio Format files (.caf), Apple's container for
// sound, as a media.Demuxer and media.Seeker with one audio track, so that
// the codec packages can read what is in it.
//
// The codec of the track is
//
//   - media.CodecPCM for linear PCM of 8 to 32 bits and floating point of
//     32 and 64 bits, big or little-endian, described by Track.PCM;
//   - media.CodecAAC, with the AudioSpecificConfig as CodecPrivate;
//   - media.CodecALAC for Apple Lossless, with the 24 bytes of its
//     ALACSpecificConfig as CodecPrivate;
//   - media.CodecOpus, with an OpusHead packet as CodecPrivate; a file
//     without one, such as FFmpeg writes, gets one made for it, without the
//     pre-skip, which such a file has not kept;
//   - media.CodecMP3;
//   - media.CodecFLAC, with the start of a FLAC stream as CodecPrivate,
//     made from the first frame when the file has none;
//   - otherwise the four characters that the file names its format with,
//     such as "ulaw", "alaw" or "ima4".
//
// There is no writer.
//
// # Quick start
//
//	f, err := os.Open("sound.caf")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	d, err := caf.NewReader(f)
//	if err != nil {
//		return err
//	}
//	t := d.Tracks()[0]
//	fmt.Println(t.Codec, t.SampleRate, t.Channels)
//
// Uncompressed, A-law and mu-law tracks play with wav.NewTrackReader of
// media/wav, and MP3, Opus and FLAC with NewTrackReader of their packages.
//
// # Packets and time
//
// Timestamps count frames (Track.Timescale is the sample rate) from the
// first frame that is stored. Of those, Track.CodecDelay at the start are
// the priming of the encoder, and Track.Duration frames follow that are the
// sound; both come from the "pakt" chunk. Packets of uncompressed sound
// hold up to 4,096 frames each.
//
// # Input without Seek
//
// The table of the packets (the "pakt" chunk) of a compressed file often
// comes behind the packets. Then the input has to be an io.ReadSeeker.
// Uncompressed files and those with the table first are read from a plain
// io.Reader.
//
// # Untrusted input
//
// Memory does not depend on what the file claims. A Reader keeps the packet
// table, of at most ReaderOptions.MaxHeader bytes, and an index of it; a
// packet is at most ReaderOptions.MaxPacket bytes. A file that was cut off
// ends with io.EOF behind its last whole packet or frame.
//
// # Status
//
// Experimental: new in 1.3. It has been checked against FFmpeg with the
// files that FFmpeg writes, which record no priming and count the last
// packet as full. FFmpeg cannot write AAC into CAF, and no file from Apple's
// own programs has been tried.
package caf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/internal/corechan"
)

// Errors returned, possibly wrapped.
var (
	// ErrFormat means that the input is not a CAF file or is broken.
	ErrFormat = errors.New("caf: not a valid CAF file")
	// ErrTooLarge means that a file goes over a limit of ReaderOptions, has
	// more than MaxChannels channels or an unreasonable number of chunks.
	// It matches media.ErrTooLarge.
	ErrTooLarge = errs.Kind("caf: too large", media.ErrTooLarge)
)

// MaxChannels is the largest number of channels that Reader accepts.
const MaxChannels = 1024

// Default limits, used when the matching ReaderOptions field is zero.
const (
	DefaultMaxHeader = 64 << 20 // bytes of the packet table
	DefaultMaxPacket = 16 << 20 // bytes of one packet
)

// ReaderOptions bounds what a Reader loads into memory. A nil
// *ReaderOptions or a zero field means the default; a negative field means
// no limit, for trusted input only.
type ReaderOptions struct {
	MaxHeader int64 // bytes of the packet table; zero means DefaultMaxHeader
	MaxPacket int64 // bytes of one packet; zero means DefaultMaxPacket
}

const (
	maxChunks = 1 << 12
	maxCookie = 64 << 10
	step      = 256       // packets between the entries of the index
	chunkStep = 1 << 20   // bytes read at once of what may be large
	pcmFrames = 4096      // frames in a packet of uncompressed sound
	pcmBytes  = 64 << 10  // and bytes, unless a frame is larger
	maxEntry  = 1<<31 - 1 // the largest size or length of a packet
)

// entry is a place in the packets.
type entry struct {
	table int   // offset in the packet table
	off   int64 // offset in the audio data
	pos   int64 // frames before
}

// Reader demultiplexes a CAF file. It implements media.Demuxer and
// media.Seeker. Use it from one goroutine at a time.
type Reader struct {
	r    io.Reader
	rs   io.ReadSeeker // nil when r cannot seek
	base int64         // where the file begins in rs
	at   int64         // where r is, counted from the start of the file

	track  media.Track
	tracks []media.Track
	layout audio.Layout

	bytesPerPacket  int64 // 0: the table has the sizes
	framesPerPacket int64 // 0: the table has the lengths
	data, dataSize  int64 // where the packets are; a size of -1: up to the end
	group           int64 // packets that ReadPacket puts together

	table   []byte // the entries of the packet table
	index   []entry
	packets int64 // their number, -1 if unknown

	next      entry // of the next packet
	number    int64 // and its number
	held      *media.Packet
	maxPacket int64
	err       error
}

var (
	_ media.Demuxer = (*Reader)(nil)
	_ media.Seeker  = (*Reader)(nil)
)

// NewReader reads the description of a CAF file and returns a Reader at its
// first packet. The file begins at r's current position. If r is an
// io.ReadSeeker that can seek, Seek works, and the packet table may come
// behind the packets.
//
// It returns an error that matches ErrFormat or ErrTooLarge, one that
// matches media.ErrUnsupported when the input cannot seek and the file
// needs it, or the error of r.
func NewReader(r io.Reader) (*Reader, error) {
	return NewReaderOptions(r, nil)
}

// limit resolves an option: zero is def, negative is no limit.
func limit(v, def int64) int64 {
	switch {
	case v == 0:
		return def
	case v < 0:
		return math.MaxInt
	}
	return min(v, math.MaxInt)
}

// info is what the chunks say.
type info struct {
	format             string
	flags              uint32
	rate               float64
	channels           int
	bits               uint32
	cookie             []byte
	haveDesc, haveData bool
	havePakt           bool
	count, valid       int64
	priming            int64
}

// NewReaderOptions is NewReader with limits on what the Reader loads into
// memory; nil means the defaults, as for NewReader.
func NewReaderOptions(r io.Reader, opt *ReaderOptions) (*Reader, error) {
	var o ReaderOptions
	if opt != nil {
		o = *opt
	}
	rd := &Reader{r: r, maxPacket: limit(o.MaxPacket, DefaultMaxPacket), packets: -1, group: 1}
	size := int64(-1) // of the file
	if rs, ok := r.(io.ReadSeeker); ok {
		if base, err := rs.Seek(0, io.SeekCurrent); err == nil {
			if end, err := rs.Seek(0, io.SeekEnd); err == nil {
				if _, err = rs.Seek(base, io.SeekStart); err != nil {
					return nil, fmt.Errorf("caf: %w", err)
				}
				rd.rs, rd.base, size = rs, base, max(end-base, 0)
			}
		}
	}
	var i info
	if err := rd.chunks(&i, size, limit(o.MaxHeader, DefaultMaxHeader)); err != nil {
		return nil, err
	}
	if err := rd.setup(&i); err != nil {
		return nil, err
	}
	return rd, nil
}

// full reads len(b) bytes of the header. Behind the end of the input the
// error is io.EOF if not one byte was there.
func (rd *Reader) full(b []byte) error {
	n, err := io.ReadFull(rd.r, b)
	rd.at += int64(n)
	switch err {
	case nil, io.EOF:
		return err
	case io.ErrUnexpectedEOF:
		return fmt.Errorf("%w: it is cut off", ErrFormat)
	}
	return fmt.Errorf("caf: %w", err)
}

// cut is full where the end of the input is a fault.
func (rd *Reader) cut(b []byte) error {
	if err := rd.full(b); err != nil {
		if err == io.EOF {
			return fmt.Errorf("%w: it is cut off", ErrFormat)
		}
		return err
	}
	return nil
}

// load reads n bytes, or as many as there are, without making room for them
// before they are there.
func (rd *Reader) load(n int64) ([]byte, error) {
	var p []byte
	for int64(len(p)) < n {
		m := int(min(n-int64(len(p)), chunkStep))
		p = append(p, make([]byte, m)...)
		got, err := io.ReadFull(rd.r, p[len(p)-m:])
		rd.at += int64(got)
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return p[:len(p)-m+got], nil
		}
		if err != nil {
			return nil, fmt.Errorf("caf: %w", err)
		}
	}
	return p, nil
}

// skipTo moves to an offset of the file.
func (rd *Reader) skipTo(off int64) error {
	if off == rd.at {
		return nil
	}
	if rd.rs != nil {
		if _, err := rd.rs.Seek(rd.base+off, io.SeekStart); err != nil {
			rd.at = -1
			return fmt.Errorf("caf: %w", err)
		}
		rd.at = off
		return nil
	}
	if off < rd.at {
		return errors.New("caf: cannot go back in a stream")
	}
	n, err := io.CopyN(io.Discard, rd.r, off-rd.at)
	rd.at += n
	if err != nil && err != io.EOF {
		return fmt.Errorf("caf: %w", err)
	}
	return err
}

// chunks reads the chunks of the file. With Seek it reads all of them,
// without it up to the audio data if that can be read then.
func (rd *Reader) chunks(i *info, size, maxHeader int64) error {
	var b [32]byte
	if err := rd.cut(b[:8]); err != nil {
		return err
	}
	if string(b[:4]) != "caff" || binary.BigEndian.Uint16(b[4:]) != 1 {
		return ErrFormat
	}
	for range maxChunks {
		if size >= 0 && rd.at >= size {
			return nil
		}
		if err := rd.full(b[:12]); err != nil {
			if err == io.EOF {
				return nil
			}
			if errors.Is(err, ErrFormat) && i.haveData {
				return nil // a few bytes behind the last chunk
			}
			return err
		}
		id, n := string(b[:4]), int64(binary.BigEndian.Uint64(b[4:]))
		if !i.haveDesc && id != "desc" {
			return fmt.Errorf("%w: it does not begin with its description", ErrFormat)
		}
		if n < 0 && (id != "data" || n != -1) || n > math.MaxInt64/2 {
			return fmt.Errorf("%w: a chunk of %d bytes", ErrFormat, n)
		}
		end := rd.at + n
		switch id {
		case "desc":
			if i.haveDesc {
				break
			}
			if n < 32 {
				return fmt.Errorf("%w: short description", ErrFormat)
			}
			if err := rd.cut(b[:32]); err != nil {
				return err
			}
			be := binary.BigEndian
			i.rate = math.Float64frombits(be.Uint64(b[:]))
			i.format = string(b[8:12])
			i.flags = be.Uint32(b[12:])
			rd.bytesPerPacket = int64(be.Uint32(b[16:]))
			rd.framesPerPacket = int64(be.Uint32(b[20:]))
			channels := be.Uint32(b[24:])
			i.bits = be.Uint32(b[28:])
			switch {
			case !(i.rate >= 0.5 && i.rate <= math.MaxInt32):
				return fmt.Errorf("%w: sample rate %v", ErrFormat, i.rate)
			case channels == 0:
				return fmt.Errorf("%w: no channels", ErrFormat)
			case channels > MaxChannels:
				return fmt.Errorf("%w: %d channels", ErrTooLarge, channels)
			case rd.bytesPerPacket > rd.maxPacket || rd.bytesPerPacket > maxEntry || rd.framesPerPacket > maxEntry:
				return fmt.Errorf("%w: packets of %d bytes and %d frames", ErrTooLarge, rd.bytesPerPacket, rd.framesPerPacket)
			}
			i.channels = int(channels)
			i.haveDesc = true
		case "chan":
			p, err := rd.load(min(n, corechan.MaxSize))
			if err != nil {
				return err
			}
			if l, ok := corechan.Layout(p, i.channels); ok {
				rd.layout = l
			}
		case "kuki":
			if i.cookie != nil {
				break
			}
			if n > maxCookie {
				return fmt.Errorf("%w: setup data of %d bytes", ErrTooLarge, n)
			}
			var err error
			if i.cookie, err = rd.load(n); err != nil {
				return err
			}
		case "pakt":
			if i.havePakt {
				break
			}
			if n < 24 {
				return fmt.Errorf("%w: short packet table", ErrFormat)
			}
			if err := rd.cut(b[:24]); err != nil {
				return err
			}
			be := binary.BigEndian
			i.count = int64(be.Uint64(b[:]))
			i.valid = max(int64(be.Uint64(b[8:])), 0)
			i.priming = max(int64(int32(be.Uint32(b[16:]))), 0)
			if i.count < 0 {
				return fmt.Errorf("%w: %d packets", ErrFormat, i.count)
			}
			// A table of a file with packets of one size and length has no
			// entries.
			if rd.bytesPerPacket == 0 || rd.framesPerPacket == 0 {
				if n-24 > maxHeader {
					return fmt.Errorf("%w: a packet table of %d bytes", ErrTooLarge, n-24)
				}
				var err error
				if rd.table, err = rd.load(n - 24); err != nil {
					return err
				}
			}
			i.havePakt = true
		case "data":
			if i.haveData {
				break
			}
			if n >= 0 && n < 4 {
				return fmt.Errorf("%w: short audio data", ErrFormat)
			}
			if err := rd.cut(b[:4]); err != nil { // the edit count
				return err
			}
			i.haveData = true
			rd.data, rd.dataSize = rd.at, -1
			if n >= 0 {
				rd.dataSize = n - 4
			}
			if size >= 0 && (n < 0 || rd.dataSize > size-rd.data) {
				rd.dataSize = max(size-rd.data, 0)
			}
			variable := rd.bytesPerPacket == 0 || rd.framesPerPacket == 0
			if rd.rs == nil {
				if variable && !i.havePakt {
					return fmt.Errorf("caf: the packet table behind the packets needs an io.ReadSeeker: %w", media.ErrUnsupported)
				}
				return nil
			}
			if n < 0 {
				return nil // up to the end
			}
		}
		if size >= 0 && end >= size {
			return nil
		}
		if err := rd.skipTo(end); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
	return fmt.Errorf("%w: more than %d chunks", ErrTooLarge, maxChunks)
}

// setup fills in the track and the index of the packets.
func (rd *Reader) setup(i *info) error {
	switch {
	case !i.haveDesc:
		return fmt.Errorf("%w: no description", ErrFormat)
	case !i.haveData:
		return fmt.Errorf("%w: no audio data", ErrFormat)
	case (rd.bytesPerPacket == 0 || rd.framesPerPacket == 0) && !i.havePakt:
		return fmt.Errorf("%w: no packet table", ErrFormat)
	}
	rate := max(int(math.Round(i.rate)), 1)
	t := media.Track{ID: 1, Kind: media.KindAudio, Default: true, Timescale: int64(rate), SampleRate: rate, Channels: i.channels}
	t.PCM.BitsPerSample = int(min(i.bits, 64))

	var first []byte // the first packet of a FLAC track
	if i.format == "flac" && rd.bytesPerPacket == 0 {
		var err error
		if first, err = rd.peek(); err != nil {
			return err
		}
		// FFmpeg writes a table with the sizes only, and puts 0 or nonsense
		// into the frames per packet of the description. Each FLAC frame
		// says how long it is.
		if n := blockSize(first); n > 0 && numbers(rd.table) == i.count {
			rd.framesPerPacket = n
		}
	}
	if rd.bytesPerPacket == 0 || rd.framesPerPacket == 0 {
		rd.walk(i.count, i.format == "flac")
	} else if rd.dataSize >= 0 {
		rd.packets = rd.dataSize / rd.bytesPerPacket
		if i.havePakt && i.count > 0 {
			rd.packets = min(rd.packets, i.count)
		}
	}
	switch {
	case i.havePakt:
		t.CodecDelay = i.priming
		t.Duration = i.valid
		t.ExactEnd = true
	case rd.packets >= 0 && rd.framesPerPacket > 0 && rd.packets <= math.MaxInt64/rd.framesPerPacket:
		t.Duration = rd.packets * rd.framesPerPacket
	}

	switch i.format {
	case "lpcm":
		t.Codec = "lpcm"
		if rd.framesPerPacket == 1 && rd.bytesPerPacket%int64(i.channels) == 0 {
			width := rd.bytesPerPacket / int64(i.channels)
			float, little := i.flags&1 != 0, i.flags&2 != 0
			if float && (width == 4 && i.bits == 32 || width == 8 && i.bits == 64) ||
				!float && width >= 1 && width <= 4 && i.bits >= 1 && int64(i.bits) <= 8*width {
				t.Codec = media.CodecPCM
				// A sample with fewer bits is at the top of its bytes.
				t.PCM = media.PCMFormat{BitsPerSample: int(8 * width), Float: float, BigEndian: !little && width > 1, Signed: !float && width == 1}
			}
		}
	case "aac ", "aach", "aacp":
		t.Codec = media.CodecAAC
		t.CodecPrivate = aacConfig(i.cookie)
	case "alac":
		t.Codec = "alac"
		t.CodecPrivate = alacConfig(i.cookie)
		if len(t.CodecPrivate) == alacSize {
			t.PCM.BitsPerSample = int(t.CodecPrivate[5])
		}
	case "opus":
		t.Codec = media.CodecOpus
		t.SeekPreroll = 80000000
		switch {
		case len(i.cookie) >= 19 && string(i.cookie[:8]) == "OpusHead":
			t.CodecPrivate = i.cookie
		case i.channels <= 2:
			// The pre-skip counts samples at 48 kHz.
			t.CodecPrivate = opusHead(i.channels, int(min(t.CodecDelay, 1<<32)*48000/int64(rate)&0xffff))
		}
	case ".mp3":
		t.Codec = media.CodecMP3
	case "flac":
		t.Codec = media.CodecFLAC
		if t.CodecPrivate = flacHeader(i.cookie); t.CodecPrivate == nil {
			t.CodecPrivate = flacFromFrame(first, rate, i.channels, int(rd.framesPerPacket), t.Duration)
		}
	default:
		t.Codec = i.format
	}

	// Frames of uncompressed sound go many at once.
	if rd.framesPerPacket == 1 && rd.bytesPerPacket > 0 {
		rd.group = max(min(pcmFrames, min(pcmBytes, rd.maxPacket)/rd.bytesPerPacket), 1)
	}
	switch {
	case rd.rs != nil:
	case first != nil && rd.packets > 0:
		// The input cannot go back, so the packet that was read is kept.
		_, frames, _, _ := rd.entry(entry{})
		rd.held = &media.Packet{Track: 1, Duration: frames, Key: true, Data: first, Pos: rd.data}
		rd.next, rd.number = rd.after(entry{}, 0), 1
	case rd.at > rd.data:
		rd.err = io.EOF // the input ended in the first packet
	default:
		if err := rd.skipTo(rd.data); err != nil {
			return err
		}
	}
	rd.track = t
	rd.tracks = []media.Track{t}
	return nil
}

// peek reads the first packet, or returns nil if it is not all there.
func (rd *Reader) peek() ([]byte, error) {
	size, n := varint(rd.table)
	if n == 0 || size == 0 || size > rd.maxPacket || rd.dataSize >= 0 && size > rd.dataSize {
		return nil, nil
	}
	if err := rd.skipTo(rd.data); err != nil {
		return nil, err
	}
	b, err := rd.load(size)
	if int64(len(b)) < size {
		b = nil
	}
	return b, err
}

// numbers returns how many numbers a packet table holds.
func numbers(table []byte) (n int64) {
	for _, c := range table {
		if c&0x80 == 0 {
			n++
		}
	}
	return n
}

// varint reads a number of the packet table.
func varint(b []byte) (v int64, n int) {
	for i, c := range b {
		v = v<<7 | int64(c&0x7f)
		if v > maxEntry {
			break
		}
		if c&0x80 == 0 {
			return v, i + 1
		}
	}
	return 0, 0
}

// entry returns the size and the length of the packet at place e, and how
// many bytes of the table they take; false if the table ends or is broken.
func (rd *Reader) entry(e entry) (size, frames int64, n int, ok bool) {
	size, frames = rd.bytesPerPacket, rd.framesPerPacket
	b := rd.table[min(e.table, len(rd.table)):]
	if rd.bytesPerPacket == 0 {
		v, m := varint(b)
		if m == 0 {
			return 0, 0, 0, false
		}
		size, b, n = v, b[m:], m
	}
	if rd.framesPerPacket == 0 {
		v, m := varint(b)
		if m == 0 {
			return 0, 0, 0, false
		}
		frames, n = v, n+m
	}
	return size, frames, n, true
}

// walk goes through the packet table once and builds the index. FFmpeg ends a
// FLAC track with an empty packet, which is not counted.
func (rd *Reader) walk(count int64, flac bool) {
	var e entry
	n := int64(0)
	for ; n < count; n++ {
		size, frames, m, ok := rd.entry(e)
		if !ok || size == 0 && flac {
			break
		}
		if n%step == 0 {
			rd.index = append(rd.index, e)
		}
		e = entry{e.table + m, e.off + size, e.pos + frames}
	}
	rd.packets = n
}

// after returns the place behind the packet at e.
func (rd *Reader) after(e entry, number int64) entry {
	if rd.bytesPerPacket > 0 && rd.framesPerPacket > 0 {
		return entry{0, (number + 1) * rd.bytesPerPacket, (number + 1) * rd.framesPerPacket}
	}
	size, frames, m, _ := rd.entry(e)
	return entry{e.table + m, e.off + size, e.pos + frames}
}

// Tracks returns the one track of the file. Do not change the slice.
func (rd *Reader) Tracks() []media.Track { return rd.tracks }

// Layout returns the speaker positions of the channels as the file's "chan"
// chunk names them, or 0 if it has none that audio.Layout can express.
func (rd *Reader) Layout() audio.Layout { return rd.layout }

// ReadPacket returns the next packet, or io.EOF. An error is returned again
// until a Seek.
func (rd *Reader) ReadPacket() (media.Packet, error) {
	if rd.err != nil {
		return media.Packet{}, rd.err
	}
	if p := rd.held; p != nil {
		rd.held = nil
		return *p, nil
	}
	p, err := rd.read()
	if err != nil {
		rd.err = err
	}
	return p, err
}

// read reads the packet at rd.next.
func (rd *Reader) read() (media.Packet, error) {
	var none media.Packet
	if rd.packets >= 0 && rd.number >= rd.packets {
		return none, io.EOF
	}
	e := rd.next
	size, frames, count := rd.bytesPerPacket, rd.framesPerPacket, int64(1)
	switch {
	case size > 0 && frames > 0:
		count = rd.group
		if rd.packets >= 0 {
			count = min(count, rd.packets-rd.number)
		}
		e.off = rd.number * size
		e.pos = rd.number * frames
		size, frames = size*count, frames*count
	default:
		var ok bool
		if size, frames, _, ok = rd.entry(e); !ok {
			return none, io.EOF
		}
	}
	if size > rd.maxPacket {
		return none, fmt.Errorf("%w: a packet of %d bytes", ErrTooLarge, size)
	}
	if rd.dataSize >= 0 && e.off+size > rd.dataSize {
		return none, io.EOF // cut off
	}
	if err := rd.skipTo(rd.data + e.off); err != nil {
		if err == io.EOF {
			return none, io.EOF
		}
		return none, err
	}
	data, err := rd.load(size)
	if err != nil {
		return none, err
	}
	if int64(len(data)) < size {
		// The end of the input: whole frames of uncompressed sound are
		// still of use.
		if rd.group == 1 {
			return none, io.EOF
		}
		count = int64(len(data)) / rd.bytesPerPacket
		if count == 0 {
			return none, io.EOF
		}
		data, frames = data[:count*rd.bytesPerPacket], count*rd.framesPerPacket
		rd.packets = rd.number + count
	}
	p := media.Packet{Track: 1, PTS: e.pos, DTS: e.pos, Duration: frames, Key: true, Data: data, Pos: rd.data + e.off}
	if rd.bytesPerPacket > 0 && rd.framesPerPacket > 0 {
		rd.number += count
		rd.next = entry{0, rd.number * rd.bytesPerPacket, rd.number * rd.framesPerPacket}
	} else {
		rd.next = rd.after(e, rd.number)
		rd.number++
	}
	return p, nil
}

// Seek moves to the last packet that begins at or before t. The track is 1
// or 0. t is presentation time, as for media/mp4: the priming frames are
// added to it, and a t before them means the first packet.
func (rd *Reader) Seek(track int, t time.Duration) error {
	if rd.rs == nil {
		return errors.New("caf: Seek needs an io.ReadSeeker")
	}
	if track != 0 && track != 1 {
		return fmt.Errorf("caf: no track %d", track)
	}
	rate := rd.track.Timescale
	// At most 30 years, so that the sum fits.
	t = max(min(t, 1<<60), -1<<60)
	goal := max(media.FromDuration(t, rate)+min(rd.track.CodecDelay, 1<<40), 0)
	rd.err, rd.held = nil, nil
	if rd.bytesPerPacket > 0 && rd.framesPerPacket > 0 {
		n := goal / rd.framesPerPacket
		if rd.packets >= 0 {
			n = min(n, max(rd.packets-1, 0))
		}
		n -= n % rd.group // the packets that ReadPacket makes
		n = min(n, math.MaxInt64/max(rd.bytesPerPacket, rd.framesPerPacket)/2)
		rd.number = n
		rd.next = entry{0, n * rd.bytesPerPacket, n * rd.framesPerPacket}
		return nil
	}
	lo, hi := 0, len(rd.index)
	for hi-lo > 1 {
		if mid := (lo + hi) / 2; rd.index[mid].pos <= goal {
			lo = mid
		} else {
			hi = mid
		}
	}
	var e entry
	n := int64(0)
	if len(rd.index) > 0 {
		e, n = rd.index[lo], int64(lo)*step
	}
	for n+1 < rd.packets {
		next := rd.after(e, n)
		if next.pos > goal {
			break
		}
		e, n = next, n+1
	}
	rd.next, rd.number = e, n
	return nil
}
