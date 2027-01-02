// Package avi reads AVI files (RIFF, with the OpenDML extension that lets
// them pass 2 GB).
//
// Reader implements media.Demuxer and media.Seeker. It gives H.264 and H.265
// as MP4 and Matroska readers do, with lengths before the NAL units and an
// avcC or hvcC record, and splits MPEG audio and AC-3 into their frames, and
// ADPCM into its blocks.
// Seeking uses the file's index, or without one reads through the file once
// to make it.
//
// An AVI file holds its pictures in the order of decoding and no times, so a
// packet's PTS is its DTS: with H.264 or MPEG-4 pictures that are shown out
// of order, the decoder has to put them in order. A packet of MPEG-4 may hold
// two pictures, and the one after it none ("packed bitstream").
//
// Files are hostile input: ReaderOptions bounds what one may take.
//
// # Status
//
// Experimental: new in 1.3.
package avi

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/adpcm"
	"git.radon.win/radon/radgo/radlib/media/internal/annexb"
	"git.radon.win/radon/radgo/radlib/media/internal/frames"
	"git.radon.win/radon/radgo/radlib/media/internal/seekat"
	"git.radon.win/radon/radgo/radlib/media/internal/vfw"
)

// Errors the reader returns, possibly wrapped.
var (
	ErrFormat = errors.New("avi: malformed file")
	// ErrTooLarge is for data over the reader's limits. It matches
	// media.ErrTooLarge.
	ErrTooLarge = errs.Kind("avi: too large", media.ErrTooLarge)
)

// Limits used when the matching field of ReaderOptions is zero.
const (
	DefaultMaxHeader = 16 << 20 // bytes of one header list
	DefaultMaxPacket = 64 << 20 // bytes of one chunk
	DefaultMaxChunks = 1 << 22  // chunks in the index
)

// ReaderOptions bounds what a Reader loads into memory. A nil
// *ReaderOptions, or a zero or negative field, means the default.
type ReaderOptions struct {
	MaxHeader int64
	MaxPacket int64
	MaxChunks int
}

const maxStreams = 64

type streamKind uint8

const (
	kindChunk streamKind = iota // a chunk is a packet
	kindAVC
	kindHEVC
	kindMPEG // MPEG audio
	kindAC3
	kindADPCM
	kindSkip // not listed as a track
)

type stream struct {
	track int // in tracks, or -1
	kind  streamKind

	scale, rate uint32 // of a unit: scale/rate seconds
	start       uint32 // units before the first chunk
	length      uint32 // units in the file, as the header says
	sampleSize  uint32 // bytes of a unit, or 0: a chunk is a unit
	blockAlign  uint32
	avgBytes    uint32
	// Frames of a whole block of ADPCM.
	blockSamples int

	// The index of the stream's chunks, by offset.
	index []entry
	super []uint64 // offsets of OpenDML "ix" chunks

	units int64 // before the next chunk
	annex *annexb.Stream

	// Split sound.
	rest    []byte
	samples int64 // before the next frame, from since
	since   int64 // in ticks
	synced  bool
}

// entry is a chunk in the index.
type entry struct {
	off   int64 // of its data
	units int64 // of its stream before it
	size  uint32
	key   bool
}

// Reader reads an AVI file.
type Reader struct {
	// Title is the file's title, or "".
	Title string

	r    io.Reader
	rs   io.ReadSeeker
	pos  int64
	size int64 // -1 if unknown

	streams []*stream
	tracks  []media.Track

	movi    int64 // offset of the first chunk of the first "movi" list
	moviEnd int64 // where the list ends, or -1
	// The old index's place.
	idx1, idx1Size int64

	indexed bool // the streams' indexes are complete
	queue   []media.Packet
	// After Seek: the track whose packet comes first.
	firstTrack int
	chunks     int

	maxHeader, maxPacket int64
	maxChunks            int
}

// NewReader reads the headers of an AVI file. With an io.ReadSeeker the
// index at the end is read and Seek works.
func NewReader(r io.Reader) (*Reader, error) { return NewReaderOptions(r, nil) }

// NewReaderOptions is NewReader with limits.
func NewReaderOptions(r io.Reader, opt *ReaderOptions) (*Reader, error) {
	var o ReaderOptions
	if opt != nil {
		o = *opt
	}
	if o.MaxHeader <= 0 {
		o.MaxHeader = DefaultMaxHeader
	}
	if o.MaxPacket <= 0 {
		o.MaxPacket = DefaultMaxPacket
	}
	if o.MaxChunks <= 0 {
		o.MaxChunks = DefaultMaxChunks
	}
	rd := &Reader{r: r, size: -1, moviEnd: -1, maxHeader: min(o.MaxHeader, 1<<30), maxPacket: min(o.MaxPacket, 1<<30), maxChunks: o.MaxChunks}
	if rs, ok := r.(io.ReadSeeker); ok {
		if at, err := rs.Seek(0, io.SeekCurrent); err == nil {
			end, err := rs.Seek(0, io.SeekEnd)
			if err != nil {
				return nil, err
			}
			if _, err := rs.Seek(at, io.SeekStart); err != nil {
				return nil, err
			}
			rd.rs, rd.pos, rd.size = rs, at, end
		}
	}
	if err := rd.headers(); err != nil {
		return nil, err
	}
	if rd.rs != nil {
		if err := rd.readIndex(); err != nil {
			return nil, err
		}
		if err := rd.goTo(rd.movi); err != nil {
			return nil, err
		}
	}
	if err := rd.probe(); err != nil {
		return nil, err
	}
	return rd, nil
}

// read fills p from the current place.
func (rd *Reader) read(p []byte) error {
	n, err := io.ReadFull(rd.r, p)
	rd.pos += int64(n)
	return err
}

// goTo moves to an offset; a stream can only go forward.
func (rd *Reader) goTo(off int64) error {
	switch {
	case off == rd.pos:
		return nil
	case rd.rs != nil:
		if _, err := rd.rs.Seek(off, io.SeekStart); err != nil {
			return err
		}
		rd.pos = off
		return nil
	case off < rd.pos:
		return fmt.Errorf("%w: chunks out of order", ErrFormat)
	}
	n, err := io.CopyN(io.Discard, rd.r, off-rd.pos)
	rd.pos += n
	return err
}

// chunk reads a chunk header.
func (rd *Reader) chunk() (id string, size int64, err error) {
	var h [8]byte
	if err := rd.read(h[:]); err != nil {
		return "", 0, err
	}
	return string(h[:4]), int64(binary.LittleEndian.Uint32(h[4:])), nil
}

func (rd *Reader) load(size, limit int64) ([]byte, error) {
	if size > limit {
		return nil, fmt.Errorf("%w: a chunk of %d bytes", ErrTooLarge, size)
	}
	if rd.size >= 0 && size > rd.size-rd.pos {
		return nil, io.ErrUnexpectedEOF
	}
	b := make([]byte, size)
	return b, rd.read(b)
}

// grow reads size bytes, taking memory as they come: a chunk can say more
// than the file holds.
func (rd *Reader) grow(size int64) ([]byte, error) {
	const step = 1 << 20
	b := make([]byte, min(size, step))
	if err := rd.read(b); err != nil {
		return nil, err
	}
	for int64(len(b)) < size {
		n := int(min(size-int64(len(b)), step))
		b = append(b, make([]byte, n)...)
		if err := rd.read(b[len(b)-n:]); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// headers reads up to the first chunk of the "movi" list.
func (rd *Reader) headers() error {
	id, _, err := rd.chunk()
	if err != nil || id != "RIFF" {
		return fmt.Errorf("%w: not a RIFF file", ErrFormat)
	}
	var form [4]byte
	if rd.read(form[:]) != nil || string(form[:]) != "AVI " {
		return fmt.Errorf("%w: not an AVI file", ErrFormat)
	}
	budget := rd.maxHeader
	for range 1024 {
		id, size, err := rd.chunk()
		if err != nil {
			return fmt.Errorf("%w: no movi list: %w", ErrFormat, unexpected(err))
		}
		end := rd.pos + size + size&1
		switch id {
		case "LIST":
			var typ [4]byte
			if size < 4 || rd.read(typ[:]) != nil {
				return fmt.Errorf("%w: a list", ErrFormat)
			}
			switch string(typ[:]) {
			case "movi":
				rd.movi = rd.pos
				if size > 4 && (rd.size < 0 || rd.pos+size-4 <= rd.size) {
					rd.moviEnd = rd.pos + size - 4
				}
				if len(rd.tracks) == 0 {
					return fmt.Errorf("%w: no streams", ErrFormat)
				}
				return nil
			case "hdrl", "INFO":
				b, err := rd.load(size-4, budget)
				if err != nil {
					return unexpected(err)
				}
				budget -= int64(len(b))
				if string(typ[:]) == "INFO" {
					rd.info(b)
				} else if err := rd.hdrl(b); err != nil {
					return err
				}
			}
		}
		if err := rd.goTo(end); err != nil {
			return unexpected(err)
		}
	}
	return fmt.Errorf("%w: no movi list", ErrFormat)
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// each calls fn for the chunks in b, lists among them.
func each(b []byte, fn func(id string, body []byte) error) error {
	for len(b) >= 8 {
		id := string(b[:4])
		n := int(binary.LittleEndian.Uint32(b[4:]))
		b = b[8:]
		if n < 0 || n > len(b) {
			n = len(b)
		}
		body := b[:n]
		if id == "LIST" && len(body) >= 4 {
			id, body = "LIST"+string(body[:4]), body[4:]
		}
		if err := fn(id, body); err != nil {
			return err
		}
		b = b[min(n+n&1, len(b)):]
	}
	return nil
}

func text(b []byte) string {
	s, _, _ := strings.Cut(string(b[:min(len(b), 1024)]), "\x00")
	return strings.ToValidUTF8(s, "\uFFFD")
}

func (rd *Reader) info(b []byte) {
	each(b, func(id string, body []byte) error {
		if id == "INAM" {
			rd.Title = text(body)
		}
		return nil
	})
}

func (rd *Reader) hdrl(b []byte) error {
	return each(b, func(id string, body []byte) error {
		switch id {
		case "LISTstrl":
			if len(rd.streams) >= maxStreams {
				return fmt.Errorf("%w: over %d streams", ErrTooLarge, maxStreams)
			}
			rd.addStream(body)
		case "LISTINFO":
			rd.info(body)
		}
		return nil
	})
}

// addStream reads a stream's header list. A list that says nothing usable
// still takes its number.
func (rd *Reader) addStream(b []byte) {
	s := &stream{track: -1, kind: kindSkip}
	rd.streams = append(rd.streams, s)
	var strh, strf []byte
	var name string
	each(b, func(id string, body []byte) error {
		switch id {
		case "strh":
			strh = body
		case "strf":
			strf = body
		case "strn":
			name = text(body)
		case "indx":
			s.super = superIndex(body)
		}
		return nil
	})
	if len(strh) < 48 {
		return
	}
	le := binary.LittleEndian
	t := media.Track{ID: len(rd.streams), Name: name}
	s.scale, s.rate = le.Uint32(strh[20:]), le.Uint32(strh[24:])
	s.start, s.length = le.Uint32(strh[28:]), le.Uint32(strh[32:])
	s.sampleSize = le.Uint32(strh[44:])
	if s.scale == 0 || s.rate == 0 {
		return
	}
	t.Timescale = int64(s.rate)
	switch string(strh[:4]) {
	case "vids":
		if len(strf) < 40 {
			return
		}
		t.Kind = media.KindVideo
		s.kind = kindChunk
		s.sampleSize = 0 // a chunk is a picture whatever the header says
		t.Width = abs(int32(le.Uint32(strf[4:])))
		t.Height = abs(int32(le.Uint32(strf[8:]))) // negative: top row first
		t.FrameRate = float64(s.rate) / float64(s.scale)
		videoCodec(s, &t, string(strf[16:20]), strf[40:])
	case "auds":
		if len(strf) < 14 {
			return
		}
		t.Kind = media.KindAudio
		s.kind = kindChunk
		audioFormat(s, &t, strf)
	default:
		t.Kind = media.KindData
		s.kind = kindChunk
		t.Codec = strings.TrimRight(string(strh[:4]), " \x00")
	}
	t.Duration = s.ticks(int64(s.start)+int64(s.length), t.Timescale)
	t.Default = !slices.ContainsFunc(rd.tracks, func(o media.Track) bool { return o.Kind == t.Kind })
	s.track = len(rd.tracks)
	rd.tracks = append(rd.tracks, t)
}

func abs(v int32) int {
	if v < 0 {
		v = -max(v, -1<<30)
	}
	return int(v)
}

func videoCodec(s *stream, t *media.Track, fourcc string, extra []byte) {
	if c := vfw.Codec(fourcc); c != "" {
		t.Codec = c
	} else if fourcc == "\x00\x00\x00\x00" {
		t.Codec = "rawvideo"
	} else {
		t.Codec = strings.TrimRight(fourcc, " \x00")
	}
	t.CodecPrivate = slices.Clone(extra)
	switch t.Codec {
	case media.CodecH264, media.CodecH265:
		hevc := t.Codec == media.CodecH265
		if len(extra) >= 7 && extra[0] == 1 {
			return // a record: the chunks have lengths
		}
		s.kind = kindAVC
		if hevc {
			s.kind = kindHEVC
		}
		s.annex = &annexb.Stream{HEVC: hevc}
		s.annex.Convert(extra) // parameter sets with start codes
		t.CodecPrivate = nil
	}
}

func audioFormat(s *stream, t *media.Track, f []byte) {
	le := binary.LittleEndian
	tag := le.Uint16(f)
	t.Channels = int(le.Uint16(f[2:]))
	t.SampleRate = int(min(le.Uint32(f[4:]), 1<<30))
	s.avgBytes = le.Uint32(f[8:])
	s.blockAlign = uint32(le.Uint16(f[12:]))
	bits := 0
	if len(f) >= 16 {
		bits = int(le.Uint16(f[14:]))
	}
	var extra []byte
	if len(f) >= 18 {
		extra = f[18:min(len(f), 18+int(le.Uint16(f[16:])))]
	}
	if tag == 0xfffe && len(extra) >= 8 { // the tag is in the GUID
		tag = le.Uint16(extra[6:])
		extra = nil
	}
	switch tag {
	case 0x0001, 0x0003:
		t.Codec = media.CodecPCM
		t.PCM = media.PCMFormat{BitsPerSample: bits, Float: tag == 3}
	case 0x0006:
		t.Codec = "alaw"
	case 0x0007:
		t.Codec = "ulaw"
	case 0x0050, 0x0055:
		t.Codec, s.kind = media.CodecMP3, kindMPEG
	case 0x00ff, 0x706d:
		t.Codec = media.CodecAAC
		t.CodecPrivate = slices.Clone(extra)
	case 0x2000:
		t.Codec, s.kind = media.CodecAC3, kindAC3
	case 0x2001:
		t.Codec = media.CodecDTS
	case 0x0002, 0x0011:
		// ADPCM: a packet is a block, and decodes alone.
		t.Codec = fmt.Sprintf("wave:0x%04x", tag)
		t.CodecPrivate = slices.Clone(extra)
		kind := adpcm.IMA
		if tag == 2 {
			kind = adpcm.MS
		}
		align := int(s.blockAlign)
		if d, err := adpcm.New(kind, t.Channels, align, extra); err == nil && align > 0 && t.SampleRate > 0 {
			s.kind, s.blockSamples = kindADPCM, d.Frames(align)
		}
	case 0x0161:
		t.Codec = "wmav2"
		t.CodecPrivate = slices.Clone(extra)
	default:
		t.Codec = fmt.Sprintf("wave:0x%04x", tag)
		t.CodecPrivate = slices.Clone(extra)
	}
	// Split streams count samples; their times are exact in the rate.
	if (s.kind == kindMPEG || s.kind == kindAC3 || s.kind == kindADPCM) && t.SampleRate > 0 {
		t.Timescale = int64(t.SampleRate)
	}
}

// Tracks returns the file's streams; their IDs count from 1. Do not change
// the slice.
func (rd *Reader) Tracks() []media.Track { return rd.tracks }

// Duration returns the length of the longest stream.
func (rd *Reader) Duration() time.Duration {
	var d time.Duration
	for _, s := range rd.streams {
		if s.track < 0 {
			continue
		}
		units := int64(s.start) + int64(s.length)
		if n := len(s.index); rd.indexed && n > 0 {
			// The header of a file that was not closed says too little.
			last := s.index[n-1]
			units = max(units, last.units+s.unitsOf(last.size))
		}
		d = max(d, s.time(units))
	}
	return d
}

func (s *stream) time(units int64) time.Duration {
	return media.ToDuration(units*int64(s.scale), int64(s.rate))
}

// ticks is time in a track's time base, to the nearest tick. By way of a
// time.Duration a sample would be lost to the rounding.
func (s *stream) ticks(units, timescale int64) int64 {
	v, rate := max(units*int64(s.scale), 0), int64(s.rate)
	return v/rate*timescale + int64((uint64(v%rate)*uint64(timescale)+uint64(rate)/2)/uint64(rate))
}

// unitsOf returns how far a chunk of n bytes moves its stream on.
func (s *stream) unitsOf(n uint32) int64 {
	if s.sampleSize == 0 {
		if s.blockAlign > 0 && s.kind == kindMPEG {
			return int64((n + s.blockAlign - 1) / s.blockAlign)
		}
		return 1
	}
	return int64(n / s.sampleSize)
}

// streamOf returns the stream of a chunk ID such as "01wb", or nil.
func (rd *Reader) streamOf(id string) *stream {
	hex := func(c byte) int {
		switch {
		case c >= '0' && c <= '9':
			return int(c - '0')
		case c >= 'A' && c <= 'F':
			return int(c-'A') + 10
		}
		return -1
	}
	a, b := hex(id[0]), hex(id[1])
	if a < 0 || b < 0 || id[2:] == "pc" || id[2:] == "ix" {
		return nil
	}
	n := a*10 + b
	if n >= len(rd.streams) || rd.streams[n].track < 0 {
		return nil
	}
	return rd.streams[n]
}

// next reads the header of the next chunk that holds data of a stream,
// going into lists and on into further RIFF parts.
func (rd *Reader) next() (s *stream, id string, at, size int64, err error) {
	for skipped := 0; ; skipped++ {
		if rd.size >= 0 && rd.pos+8 > rd.size || skipped > 1<<20 {
			return nil, "", 0, 0, io.EOF
		}
		id, size, err = rd.chunk()
		if err != nil {
			if err == io.ErrUnexpectedEOF {
				err = io.EOF
			}
			return nil, "", 0, 0, err
		}
		if id == "LIST" || id == "RIFF" {
			var typ [4]byte
			if err := rd.read(typ[:]); err != nil {
				return nil, "", 0, 0, io.EOF
			}
			switch string(typ[:]) {
			case "movi", "rec ", "AVIX":
				continue // what is in it
			}
			size -= 4
		} else if s = rd.streamOf(id); s != nil {
			at = rd.pos
			if rd.size >= 0 && size > rd.size-at {
				return nil, "", 0, 0, io.EOF // cut off
			}
			return s, id, at, size, nil
		} else if id == "\x00\x00\x00\x00" {
			return nil, "", 0, 0, io.EOF // space that was never written
		}
		if err := rd.goTo(rd.pos + size + size&1); err != nil {
			return nil, "", 0, 0, io.EOF
		}
	}
}

// ReadPacket returns the next packet in file order.
func (rd *Reader) ReadPacket() (media.Packet, error) {
	at, held := 0, 0 // the packets that wait behind the sought track's
	for {
		for ; at < len(rd.queue); at++ {
			p := rd.queue[at]
			if rd.firstTrack == 0 || p.Track == rd.firstTrack {
				rd.firstTrack = 0
				rd.queue = slices.Delete(rd.queue, at, at+1)
				return p, nil
			}
			held += len(p.Data)
		}
		// A file that keeps the sought track far behind the others is not
		// waited for without end.
		if rd.firstTrack != 0 && (at >= 1<<12 || held >= 32<<20) {
			rd.firstTrack, at = 0, 0
			continue
		}
		if err := rd.step(); err != nil {
			if err == io.EOF && rd.firstTrack != 0 {
				rd.firstTrack, at = 0, 0
				continue
			}
			return media.Packet{}, err
		}
	}
}

// step reads one chunk.
func (rd *Reader) step() error {
	s, _, at, size, err := rd.next()
	if err != nil {
		return err
	}
	if size > rd.maxPacket {
		return fmt.Errorf("%w: a chunk of %d bytes", ErrTooLarge, size)
	}
	data, err := rd.grow(size)
	if err != nil {
		return io.EOF
	}
	if size&1 != 0 {
		// The last chunk of a cut file may lack its pad byte.
		rd.goTo(rd.pos + 1)
	}
	units := s.units
	s.units += s.unitsOf(uint32(size))
	if size == 0 {
		return nil // a picture that was left out: the last one stays
	}
	t := &rd.tracks[s.track]
	p := media.Packet{Track: t.ID, Pos: at - 8, Data: data, Key: true}
	p.PTS = units * int64(s.scale)
	switch s.kind {
	case kindMPEG:
		rd.sounds(s, frames.MPEG, p)
		return nil
	case kindAC3:
		rd.sounds(s, frames.AC3, p)
		return nil
	case kindADPCM:
		rd.sounds(s, s.block, p)
		return nil
	case kindAVC, kindHEVC:
		out, key := s.annex.Convert(data)
		p.Data, p.Key = out, key
		if len(out) == 0 {
			return nil
		}
	default:
		if t.Kind == media.KindVideo {
			p.Key = keyPicture(t.Codec, data)
		}
	}
	// The index knows better than the bytes what is a key. (But not of Motion
	// JPEG, which has nothing else.)
	if i, ok := slices.BinarySearchFunc(s.index, at, func(e entry, at int64) int { return int(min(max(e.off-at, -1), 1)) }); ok && t.Kind == media.KindVideo && t.Codec != media.CodecMJPEG {
		p.Key = s.index[i].key
	}
	p.DTS = p.PTS
	if t.Kind == media.KindVideo {
		p.Duration = int64(s.scale)
	} else if s.sampleSize != 0 {
		p.Duration = s.unitsOf(uint32(size)) * int64(s.scale)
	}
	rd.queue = append(rd.queue, p)
	return nil
}

// keyPicture reports whether a picture of a codec needs no other.
func keyPicture(codec string, d []byte) bool {
	switch codec {
	case media.CodecMJPEG, "rawvideo":
		return true
	case media.CodecVP8:
		return len(d) > 0 && d[0]&1 == 0
	case media.CodecMPEG4:
		return vfw.KeyMPEG4(d)
	}
	return false
}

// block is the frames.Parser of a stream of ADPCM: its blocks have one size.
func (s *stream) block(b []byte) (f frames.Frame, more, ok bool) {
	if len(b) < int(s.blockAlign) {
		return f, true, false
	}
	// Rate 0 says that Samples count in the track's time base.
	return frames.Frame{Size: int(s.blockAlign), Samples: s.blockSamples}, false, true
}

// sounds cuts a chunk of MPEG audio, AC-3 or ADPCM into its frames.
func (rd *Reader) sounds(s *stream, parse frames.Parser, chunk media.Packet) {
	t := &rd.tracks[s.track]
	if !s.synced {
		// The chunk's place in time starts the count of samples.
		s.since, s.samples, s.synced = s.ticks(chunk.PTS/int64(s.scale), t.Timescale), 0, true
		s.rest = nil
	}
	buf := chunk.Data
	if len(s.rest) > 0 {
		buf = append(s.rest, chunk.Data...)
	}
	at := 0
	for at < len(buf) {
		f, more, ok := parse(buf[at:])
		if !ok {
			if more {
				break
			}
			at++
			continue
		}
		if f.Size > len(buf)-at {
			break
		}
		if t.SampleRate == 0 {
			t.SampleRate, t.Channels = f.Rate, f.Channels
		}
		pts := s.since + s.samples
		if f.Rate > 0 && int64(f.Rate) != t.Timescale {
			pts = s.since + s.samples*t.Timescale/int64(f.Rate)
		}
		rd.queue = append(rd.queue, media.Packet{
			Track: chunk.Track, PTS: pts, DTS: pts, Duration: int64(f.Samples), Key: true, Pos: chunk.Pos,
			Data: slices.Clone(buf[at : at+f.Size]),
		})
		s.samples += int64(f.Samples)
		at += f.Size
	}
	s.rest = append([]byte(nil), buf[at:]...)
	if len(s.rest) > 1<<16 {
		s.rest = nil
	}
}

// probe reads ahead until the video tracks have their setup.
func (rd *Reader) probe() error {
	need := func() bool {
		for _, s := range rd.streams {
			if s.annex != nil {
				if r, _ := s.annex.Record(); r == nil {
					return true
				}
			}
		}
		return false
	}
	// A stream keeps the packets read here; a file that can seek reads
	// them again.
	for n := 0; need() && n < 256; n++ {
		if err := rd.step(); err != nil {
			if err == io.EOF {
				break
			}
			return err
		}
	}
	for _, s := range rd.streams {
		if s.annex == nil {
			continue
		}
		record, in := s.annex.Record()
		t := &rd.tracks[s.track]
		t.CodecPrivate = record
		t.Color = media.ColorInfo{Primaries: in.Primaries, Transfer: in.Transfer, Matrix: in.Matrix, FullRange: in.FullRange, BitDepth: in.LumaBits}
		if in.SARWidth > 0 && in.SARHeight > 0 && in.SARWidth != in.SARHeight {
			t.DisplayWidth = int(min(max(int64(t.Width)*int64(in.SARWidth)/int64(in.SARHeight), 1), 1<<20))
			t.DisplayHeight = t.Height
		}
	}
	if rd.rs != nil {
		return rd.place(rd.movi)
	}
	return nil
}

// place continues reading at the chunk at off.
func (rd *Reader) place(off int64) error {
	rd.queue, rd.firstTrack = rd.queue[:0], 0
	for _, s := range rd.streams {
		i, _ := slices.BinarySearchFunc(s.index, off+8, func(e entry, at int64) int { return int(min(max(e.off-at, -1), 1)) })
		switch {
		case off == rd.movi || len(s.index) == 0:
			s.units = int64(s.start)
		case i < len(s.index):
			s.units = s.index[i].units
		default:
			last := s.index[len(s.index)-1]
			s.units = last.units + s.unitsOf(last.size)
		}
		s.synced, s.rest = false, nil
	}
	return rd.goTo(off)
}

// Seek moves to the last picture at or before t on the given track that
// decoding can begin with (0: the first video track, else the first track).
// The next ReadPacket returns it; packets of other tracks that come after it
// in the file follow. It needs an io.ReadSeeker.
func (rd *Reader) Seek(track int, t time.Duration) error {
	if rd.rs == nil {
		return errors.New("avi: Seek needs an io.ReadSeeker")
	}
	var s *stream
	for _, x := range rd.streams {
		if x.track < 0 {
			continue
		}
		tr := rd.tracks[x.track]
		if tr.ID == track || track == 0 && (s == nil || rd.tracks[s.track].Kind != media.KindVideo && tr.Kind == media.KindVideo) {
			s = x
		}
	}
	if s == nil {
		return errors.New("avi: no such track")
	}
	if !rd.indexed {
		if err := rd.scanIndex(); err != nil {
			return err
		}
	}
	t = seekat.Before(t, 0)
	// The chunks after i start later than t.
	lo, hi := 0, len(s.index)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if s.time(s.index[m].units) <= t {
			lo = m + 1
		} else {
			hi = m
		}
	}
	i := lo - 1
	for i >= 0 && (!s.index[i].key || s.index[i].size == 0) {
		i--
	}
	off := rd.movi
	if i >= 0 {
		off = s.index[i].off - 8
	}
	if err := rd.place(off); err != nil {
		return err
	}
	rd.firstTrack = rd.tracks[s.track].ID
	return nil
}
