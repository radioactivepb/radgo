// Package mpegps reads MPEG program streams (ISO/IEC 11172-1 and 13818-1):
// .mpg and .mpeg files, Video CDs and the .vob files of DVDs.
//
// Reader implements media.Demuxer and media.Seeker. It reads MPEG-1 and
// MPEG-2 video, one packet for each frame; MPEG audio, AC-3 and DTS, one
// packet for each frame; the PCM sound of DVDs, as big endian samples of 16
// or 24 bits; and DVD subtitle pictures, which media/subtitle's
// PictureDecoder reads. A DVD keeps the colors of its subtitles in its .IFO
// files, not in the .vob, so the decoder chooses them.
//
// A program stream has no list of its streams: a track is added when its
// first packet is read. NewReader reads the beginning of the file for the
// tracks, and a subtitle track that starts later is added to Tracks as
// ReadPacket reaches it.
//
// It has no index either. Seek searches the file for the time, which takes a
// few reads, and goes back to a picture that decoding can begin with. It
// assumes that the times only go forward, which is not so where a disc's
// files were joined from parts that each count from their own start.
//
// An encrypted disc is not read: the error matches media.ErrUnsupported.
//
// Files are hostile input: ReaderOptions bounds what one may take.
//
// # Status
//
// Experimental: new in 1.3.
package mpegps

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/frames"
	"git.radon.win/radon/radgo/radlib/media/internal/mpegvideo"
)

// Errors the reader returns, possibly wrapped.
var (
	ErrFormat = errors.New("mpegps: malformed stream")
	// ErrTooLarge is for data over the reader's limits. It matches
	// media.ErrTooLarge.
	ErrTooLarge = errs.Kind("mpegps: too large", media.ErrTooLarge)
	// ErrEncrypted is for a scrambled stream, such as that of a protected
	// DVD. It matches media.ErrUnsupported.
	ErrEncrypted = errs.Kind("mpegps: an encrypted stream", media.ErrUnsupported)
)

// Limits used when the matching field of ReaderOptions is zero.
const (
	DefaultProbe     = 8 << 20  // bytes read to find the streams
	DefaultMaxPacket = 16 << 20 // bytes of one packet
)

// ReaderOptions changes how a Reader reads. A nil *ReaderOptions, or a zero or
// negative field, means the default.
type ReaderOptions struct {
	// Probe bounds how far into the stream NewReader looks for its
	// tracks.
	Probe int64
	// MaxPacket bounds the data of one packet.
	MaxPacket int64
}

const (
	clock = frames.Clock
	wrap  = 1 << 33
	// settle is how far NewReader reads at least, so that the streams that
	// play from the start are all seen.
	settle = 1 << 20
)

// Start codes. Those from codeEnd on are a program stream's; those below are
// the video's own.
const (
	codeEnd     = 0xb9
	codePack    = 0xba
	codePrivate = 0xbd
)

type streamKind uint8

const (
	kindOther streamKind = iota
	kindVideo
	kindMPEGAudio
	kindAC3
	kindDTS
	kindPCM
	kindSubpicture
)

// stream puts one elementary stream together.
type stream struct {
	id   int // the stream ID, or 0xbd00 and the substream
	idx  int // in tracks
	kind streamKind

	video *mpegvideo.Splitter
	sound frames.Sounds
	seen  bool // since the start or a jump

	last     int64 // the last timestamp, unwrapped
	hasLast  bool
	duration int64 // between the last two timestamps

	// A subtitle picture that is half read.
	spu    []byte
	spuPTS int64
	spuPos int64

	// Uncompressed sound: the bytes of a group of samples that the next
	// packet ends, and the time of the sample after the last.
	rest    []byte
	since   int64
	samples int64
	synced  bool
}

// Reader reads a program stream.
type Reader struct {
	r    io.Reader
	rs   io.ReadSeeker
	br   *bufio.Reader
	off  int64 // of the next byte of br
	size int64 // -1 if unknown

	begin int64 // of the first pack header

	tracks  []media.Track
	streams map[int]*stream

	queue []media.Packet
	eof   bool
	fail  error // returned after the queue

	start    int64 // the timestamp that is time 0, unwrapped
	ref      int64 // the first timestamp seen
	hasRef   bool
	duration time.Duration

	// After a Seek: the packets of other tracks wait for the first of this
	// one.
	firstTrack int
	from       int64

	maxPacket int
}

var (
	_ media.Demuxer = (*Reader)(nil)
	_ media.Seeker  = (*Reader)(nil)
)

// NewReader reads the beginning of a program stream from r. Given an
// io.ReadSeeker, the file also has a Duration, packets say where they are
// (Pos) and Seek works.
func NewReader(r io.Reader) (*Reader, error) { return NewReaderOptions(r, nil) }

// NewReaderOptions is NewReader with options.
func NewReaderOptions(r io.Reader, opt *ReaderOptions) (*Reader, error) {
	var o ReaderOptions
	if opt != nil {
		o = *opt
	}
	if o.Probe <= 0 {
		o.Probe = DefaultProbe
	}
	if o.MaxPacket <= 0 {
		o.MaxPacket = DefaultMaxPacket
	}
	rd := &Reader{r: r, size: -1, streams: map[int]*stream{}, maxPacket: int(min(o.MaxPacket, 1<<30))}
	if rs, ok := r.(io.ReadSeeker); ok {
		at, err := rs.Seek(0, io.SeekCurrent)
		if err == nil {
			end, err := rs.Seek(0, io.SeekEnd)
			if err != nil {
				return nil, err
			}
			if _, err := rs.Seek(at, io.SeekStart); err != nil {
				return nil, err
			}
			rd.rs, rd.off, rd.size = rs, at, end
		}
	}
	rd.br = bufio.NewReaderSize(r, 128<<10)
	if err := rd.findPack(); err != nil {
		if err == io.EOF {
			err = fmt.Errorf("%w: no pack header", ErrFormat)
		}
		return nil, err
	}
	rd.begin = rd.off
	if err := rd.probe(o.Probe); err != nil {
		return nil, err
	}
	if rd.rs != nil {
		if err := rd.measure(); err != nil {
			return nil, err
		}
	}
	return rd, nil
}

// Tracks returns the streams seen so far. Their IDs are the stream IDs of
// the file; those of the private stream are 0xbd00 and the substream. Do
// not change the slice.
func (rd *Reader) Tracks() []media.Track { return rd.tracks }

// Duration returns the length of the stream, or 0 when the input cannot
// seek.
func (rd *Reader) Duration() time.Duration { return rd.duration }

// probe reads until the tracks seen have their setup, and finds the time
// that the stream begins at.
func (rd *Reader) probe(limit int64) error {
	ready := func() bool {
		if len(rd.tracks) == 0 {
			return false
		}
		for _, s := range rd.streams {
			t := &rd.tracks[s.idx]
			if t.Kind == media.KindVideo && t.Width == 0 && s.video != nil ||
				t.Kind == media.KindAudio && t.SampleRate == 0 {
				return false
			}
		}
		return true
	}
	size := 0
	for !rd.eof && rd.fail == nil && rd.off-rd.begin < limit && size < 64<<20 &&
		(rd.off-rd.begin < settle || !ready() || len(rd.queue) == 0) {
		n := len(rd.queue)
		if err := rd.step(); err != nil {
			return err
		}
		for _, p := range rd.queue[min(n, len(rd.queue)):] {
			size += len(p.Data)
		}
	}
	if errors.Is(rd.fail, ErrEncrypted) {
		return rd.fail
	}
	if len(rd.tracks) == 0 {
		return fmt.Errorf("%w: no streams", ErrFormat)
	}
	// Time 0 is the earliest time among the packets so far.
	rd.start = rd.ref
	for i, p := range rd.queue {
		if i == 0 || p.DTS < rd.start {
			rd.start = p.DTS
		}
	}
	// Video first, then sound, then subtitles, each in the order of the
	// IDs.
	rank := map[media.Kind]int{media.KindVideo: 0, media.KindAudio: 1, media.KindSubtitle: 2}
	slices.SortFunc(rd.tracks, func(a, b media.Track) int {
		return cmp.Or(cmp.Compare(rank[a.Kind], rank[b.Kind]), cmp.Compare(a.ID, b.ID))
	})
	for i, t := range rd.tracks {
		rd.streams[t.ID].idx = i
	}
	for _, s := range rd.streams {
		if s.kind == kindSubpicture {
			rd.subtitleSetup(&rd.tracks[s.idx])
		}
	}
	return nil
}

// subtitleSetup gives a subtitle track the size of the video, which its
// positions refer to.
func (rd *Reader) subtitleSetup(t *media.Track) {
	for _, v := range rd.tracks {
		if v.Kind == media.KindVideo && v.Width > 0 {
			t.Width, t.Height = v.Width, v.Height
			t.CodecPrivate = fmt.Appendf(nil, "size: %dx%d\n", v.Width, v.Height)
			return
		}
	}
}

// ReadPacket returns the next packet. Packets come in the order in which
// their ends are in the stream; a video packet comes after the start of the
// next picture, or later where it has no time of its own. Times are in
// units of 90 kHz from the earliest timestamp at the start of the stream.
func (rd *Reader) ReadPacket() (media.Packet, error) {
	var held []media.Packet // as they are in the queue
	size := 0               // bytes of held
	for {
		for len(rd.queue) > 0 {
			p := rd.queue[0]
			rd.queue = rd.queue[1:]
			if rd.firstTrack != 0 {
				if p.Track != rd.firstTrack {
					held = append(held, p)
					size += len(p.Data)
					continue
				}
				if !p.Key || p.PTS-rd.start < rd.from {
					continue
				}
				rd.firstTrack = 0
				rd.queue = append(held, rd.queue...) // the others follow it
				held = nil
			}
			p.PTS -= rd.start
			p.DTS -= rd.start
			return p, nil
		}
		if len(held) > 0 && (rd.eof || rd.fail != nil || len(held) > maxHeld || size > maxHeldBytes) {
			// The track does not come: give the others.
			rd.firstTrack = 0
			rd.queue, held, size = held, nil, 0
			continue
		}
		if rd.fail != nil {
			err := rd.fail
			if !errors.Is(err, ErrEncrypted) {
				rd.fail = nil
			}
			return media.Packet{}, err
		}
		if rd.eof {
			return media.Packet{}, io.EOF
		}
		if err := rd.step(); err != nil {
			return media.Packet{}, err
		}
	}
}

// maxHeld and maxHeldBytes bound the packets that wait after a Seek for the
// first one of its track.
const (
	maxHeld      = 1 << 14
	maxHeldBytes = 64 << 20
)

// discard skips n bytes, or what is left.
func (rd *Reader) discard(n int) {
	m, _ := rd.br.Discard(n)
	rd.off += int64(m)
}

// findPack skips to the next pack header. It is how the reader finds its
// place after a jump.
func (rd *Reader) findPack() error {
	for {
		b, err := rd.br.Peek(4)
		if len(b) < 4 {
			return cmp.Or(err, io.EOF)
		}
		if n := max(rd.br.Buffered(), 4); n > 4 {
			b, _ = rd.br.Peek(n)
		}
		if i := bytes.Index(b, []byte{0, 0, 1, codePack}); i >= 0 {
			rd.discard(i)
			return nil
		}
		rd.discard(len(b) - 3)
	}
}

// next returns the next PES packet, whole, and where it begins, or nil after
// reading something else. Damaged stretches are skipped. The slice is good
// until the next call.
func (rd *Reader) next() ([]byte, int64, error) {
	b, err := rd.br.Peek(6)
	if len(b) < 4 {
		return nil, 0, cmp.Or(err, io.EOF)
	}
	if b[0] != 0 || b[1] != 0 || b[2] != 1 || b[3] < codeEnd {
		// Lost: look for the next start code of the system's.
		if n := rd.br.Buffered(); n > len(b) {
			b, _ = rd.br.Peek(n)
		}
		at := 1
		for {
			i := bytes.Index(b[at:], []byte{0, 0, 1})
			if i < 0 || at+i+3 >= len(b) {
				rd.discard(max(1, len(b)-3))
				return nil, 0, nil
			}
			at += i
			if b[at+3] >= codeEnd {
				rd.discard(at)
				return nil, 0, nil
			}
			at += 3
		}
	}
	switch b[3] {
	case codeEnd:
		rd.discard(4)
		return nil, 0, nil
	case codePack:
		b, err := rd.br.Peek(14)
		if len(b) < 12 {
			return nil, 0, cmp.Or(err, io.EOF)
		}
		switch {
		case b[4]&0xc0 == 0x40 && len(b) == 14: // MPEG-2
			rd.discard(14 + int(b[13]&7))
		case b[4]&0xf0 == 0x20: // MPEG-1
			rd.discard(12)
		default:
			rd.discard(4)
		}
		return nil, 0, nil
	}
	if len(b) < 6 {
		return nil, 0, cmp.Or(err, io.EOF)
	}
	n := 6 + int(binary.BigEndian.Uint16(b[4:]))
	b, err = rd.br.Peek(n)
	if len(b) < n {
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return nil, 0, err
		}
		// The file ends in the middle of a packet.
		n = len(b)
	}
	pos := rd.off
	// The bytes stay in br's buffer until it is read from again.
	rd.discard(n)
	return b[:n], pos, nil
}

// pes is what a PES packet's header says.
type pes struct {
	data      []byte
	pts, dts  int64
	timed     bool
	scrambled bool
}

// parse reads the header of a PES packet, in the form of MPEG-2 or of
// MPEG-1.
func parse(b []byte) (p pes, ok bool) {
	if len(b) < 7 {
		return p, false
	}
	b = b[6:]
	if b[0]&0xc0 == 0x80 { // MPEG-2
		if len(b) < 3 || 3+int(b[2]) > len(b) {
			return p, false
		}
		p.scrambled = b[0]&0x30 != 0
		if b[1]&0x80 != 0 && b[2] >= 5 {
			p.pts = timestamp(b[3:])
			p.dts, p.timed = p.pts, true
			if b[1]&0x40 != 0 && b[2] >= 10 {
				p.dts = timestamp(b[8:])
			}
		}
		p.data = b[3+int(b[2]):]
		return p, true
	}
	for i := 0; i < 16 && len(b) > 0 && b[0] == 0xff; i++ {
		b = b[1:]
	}
	if len(b) >= 2 && b[0]&0xc0 == 0x40 { // the size of the decoder's buffer
		b = b[2:]
	}
	switch {
	case len(b) >= 5 && b[0]&0xf0 == 0x20:
		p.pts = timestamp(b)
		p.dts, p.timed = p.pts, true
		p.data = b[5:]
	case len(b) >= 10 && b[0]&0xf0 == 0x30:
		p.pts, p.dts, p.timed = timestamp(b), timestamp(b[5:]), true
		p.data = b[10:]
	case len(b) >= 1 && b[0] == 0x0f:
		p.data = b[1:]
	default:
		return p, false
	}
	return p, true
}

func timestamp(b []byte) int64 {
	return int64(b[0]>>1&7)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
}

// diff returns a-b for two 33-bit times, which may have started over between
// them.
func diff(a, b int64) int64 {
	d := (a - b) % wrap
	switch {
	case d >= wrap/2:
		d -= wrap
	case d < -wrap/2:
		d += wrap
	}
	return d
}

// unwrap turns a 33-bit timestamp of s into one that does not start over.
func (rd *Reader) unwrap(s *stream, ts int64) int64 {
	if !rd.hasRef {
		rd.ref, rd.hasRef = ts, true
	}
	if !s.hasLast {
		s.last, s.hasLast = rd.ref, true
	}
	s.last += diff(ts, s.last)
	return s.last
}

// stamp unwraps the times of p and notes how far apart they come.
func (rd *Reader) stamp(s *stream, p pes) (pts, dts int64) {
	d := diff(p.pts, p.dts)
	before, had := s.last, s.hasLast
	dts = rd.unwrap(s, p.dts)
	if had && dts > before && dts-before < clock {
		s.duration = dts - before
	}
	return dts + d, dts
}

// step reads the next piece of the file into the queue.
func (rd *Reader) step() error {
	b, pos, err := rd.next()
	if err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			rd.finish()
			return nil
		}
		return err
	}
	if b == nil {
		return nil
	}
	id := int(b[3])
	if id != codePrivate && (id < 0xc0 || id > 0xef) {
		return nil // padding, navigation data and the headers of the system
	}
	p, ok := parse(b)
	if !ok || len(p.data) == 0 {
		return nil
	}
	if p.scrambled {
		rd.fail = ErrEncrypted
		return nil
	}
	data := p.data
	kind := kindVideo
	var header []byte // of the sound of the private stream
	switch {
	case id == codePrivate:
		sub := int(data[0])
		switch {
		case data[0] == 0x0b && len(data) > 1 && data[1] == 0x77:
			// AC-3 without the header that DVDs add.
			kind = kindAC3
		case sub >= 0x20 && sub <= 0x3f:
			id, kind, data = id<<8|sub, kindSubpicture, data[1:]
		case sub >= 0x80 && sub <= 0x87 && len(data) > 4:
			id, kind, data = id<<8|sub, kindAC3, data[4:]
		case sub >= 0x88 && sub <= 0x8f && len(data) > 4:
			id, kind, data = id<<8|sub, kindDTS, data[4:]
		case sub >= 0xa0 && sub <= 0xa7 && len(data) > 7:
			id, kind, header, data = id<<8|sub, kindPCM, data[:7], data[7:]
		default:
			return nil
		}
	case id < 0xe0:
		kind = kindMPEGAudio
	}
	s := rd.streams[id]
	if s == nil {
		if s = rd.add(id, kind, header); s == nil {
			return nil
		}
	}
	var pts, dts int64
	if p.timed {
		pts, dts = rd.stamp(s, p)
	}
	switch s.kind {
	case kindVideo:
		if !s.seen {
			s.seen, s.video.Next = true, rd.ref
		}
		if !s.video.Push(data, pos, pts, dts, p.timed, rd.picture(s)) {
			rd.fail = fmt.Errorf("%w: a picture over %d bytes", ErrTooLarge, rd.maxPacket)
		}
	case kindSubpicture:
		rd.subpicture(s, data, pos, pts, p.timed)
	case kindPCM, kindMPEGAudio, kindAC3, kindDTS:
		// Sound without a time cannot be placed until one has come.
		if s.seen = s.seen || p.timed; !s.seen {
			return nil
		}
		if s.kind == kindPCM {
			rd.pcm(s, header, data, pos, pts, p.timed)
		} else {
			rd.sounds(s, data, pos, pts, p.timed)
		}
	default:
		rd.queue = append(rd.queue, media.Packet{Track: id, PTS: pts, DTS: dts, Key: true, Pos: pos, Data: bytes.Clone(data)})
	}
	return nil
}

// add makes the track of a stream seen for the first time, or returns nil
// for one that cannot be described.
func (rd *Reader) add(id int, kind streamKind, header []byte) *stream {
	s := &stream{id: id, idx: len(rd.tracks), kind: kind}
	t := media.Track{ID: id, Kind: media.KindAudio, Timescale: clock}
	switch kind {
	case kindVideo:
		t.Kind, t.Codec = media.KindVideo, media.CodecMPEG2
		s.video = &mpegvideo.Splitter{MaxPicture: rd.maxPacket}
	case kindMPEGAudio:
		t.Codec = "mp2"
		s.sound = frames.Sounds{Parse: frames.MPEG, Sync: 0xff}
	case kindAC3:
		t.Codec = media.CodecAC3
		s.sound = frames.Sounds{Parse: frames.AC3, Sync: 0x0b}
	case kindDTS:
		t.Codec = "dts"
		s.sound = frames.Sounds{Parse: frames.DTS, Sync: 0x7f}
	case kindPCM:
		f, ok := pcmFormat(header)
		if !ok {
			return nil
		}
		t.Codec, t.SampleRate, t.Channels = media.CodecPCM, f.rate, f.channels
		t.PCM = media.PCMFormat{BitsPerSample: f.output(), BigEndian: true}
	case kindSubpicture:
		t.Kind, t.Codec = media.KindSubtitle, media.CodecVobSub
		rd.subtitleSetup(&t)
	}
	rd.streams[id] = s
	rd.tracks = append(rd.tracks, t)
	return s
}

// picture makes a packet of a picture of s.
func (rd *Reader) picture(s *stream) func(mpegvideo.Picture) {
	return func(p mpegvideo.Picture) {
		t := &rd.tracks[s.idx]
		if t.Width == 0 {
			in := s.video.Info()
			in.Apply(t)
			if !in.MPEG2 {
				t.Codec = media.CodecMPEG1
			}
		}
		rd.queue = append(rd.queue, media.Packet{Track: s.id, PTS: p.PTS, DTS: p.DTS, Key: p.Key, Pos: p.Pos, Data: p.Data})
	}
}

// sounds cuts the bytes of a sound stream into frames.
func (rd *Reader) sounds(s *stream, data []byte, pos, pts int64, timed bool) {
	s.sound.Push(data, pos, pts, timed, func(c frames.Cut) {
		f := c.Frame
		t := &rd.tracks[s.idx]
		if t.SampleRate == 0 {
			t.SampleRate, t.Channels = f.Rate, f.Channels
			switch {
			case s.kind == kindMPEGAudio && f.Layer == 3:
				t.Codec = media.CodecMP3
			case s.kind == kindMPEGAudio:
				t.Codec = fmt.Sprintf("mp%d", f.Layer)
			case s.kind == kindAC3 && len(c.Data) > 5 && c.Data[5]>>3 > 10:
				t.Codec = media.CodecEAC3
			}
		}
		if c.Join {
			if n := len(rd.queue); n > 0 && rd.queue[n-1].Track == s.id {
				rd.queue[n-1].Data = append(rd.queue[n-1].Data, c.Data...)
			}
			return
		}
		rd.queue = append(rd.queue, media.Packet{
			Track: s.id, PTS: c.PTS, DTS: c.PTS, Duration: c.Duration, Key: true, Pos: c.Pos, Data: c.Data,
		})
	})
}

// subpicture puts together one subtitle picture, whose first two bytes are
// its size.
func (rd *Reader) subpicture(s *stream, data []byte, pos, pts int64, timed bool) {
	if timed { // a new one begins
		s.spu, s.spuPTS, s.spuPos = append(s.spu[:0], data...), pts, pos
	} else if len(s.spu) > 0 {
		s.spu = append(s.spu, data...)
	}
	if len(s.spu) < 2 {
		return
	}
	n := int(binary.BigEndian.Uint16(s.spu))
	if len(s.spu) < n {
		return
	}
	if n >= 4 {
		rd.queue = append(rd.queue, media.Packet{Track: s.id, PTS: s.spuPTS, DTS: s.spuPTS, Key: true, Pos: s.spuPos, Data: bytes.Clone(s.spu[:n])})
	}
	s.spu = s.spu[:0]
}

// finish ends every stream at the end of the input.
func (rd *Reader) finish() {
	if rd.eof {
		return
	}
	rd.eof = true
	for _, t := range rd.tracks {
		if s := rd.streams[t.ID]; s.video != nil {
			s.video.Flush(rd.picture(s))
		}
	}
}
