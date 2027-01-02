// Package mpegts reads MPEG transport streams (ISO/IEC 13818-1): .ts files,
// the .m2ts and .mts files of cameras and Blu-ray discs, broadcast
// recordings and the segments of HTTP live streams.
//
// Reader implements media.Demuxer and media.Seeker. It reads the streams of
// one program. It gives what MP4 and Matroska readers give: H.264 and H.265
// pictures as NAL units with their lengths before them, with an avcC or
// hvcC record in the track; AAC frames without their ADTS headers, with an
// AudioSpecificConfig; and one packet for each frame of MPEG audio, AC-3 and
// E-AC-3. Subtitles of transport streams are pictures or teletext pages:
// their packets are as the file has them, except that those of DVB subtitles
// are the segments alone, as Matroska has them.
//
// A DVB subtitle stream can carry several services, such as two languages,
// and a teletext stream several pages of subtitles. Each is a track with its
// own setup; the first has the PID as its ID, the others IDs above 65535, and
// all of them get the stream's packets.
//
// A transport stream has no index. Seek searches the file for the time,
// which takes a few reads, and goes back to a picture that decoding can
// begin with. It assumes that the times only go forward.
//
// Files are hostile input: ReaderOptions bounds what one may take.
//
// # Status
//
// Experimental: new in 1.3.
package mpegts

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/annexb"
	"git.radon.win/radon/radgo/radlib/media/internal/frames"
	"git.radon.win/radon/radgo/radlib/media/internal/mpegvideo"
	"git.radon.win/radon/radgo/radlib/media/internal/vfw"
)

// Errors the reader returns, possibly wrapped.
var (
	ErrFormat = errors.New("mpegts: malformed stream")
	// ErrTooLarge is for data over the reader's limits. It matches
	// media.ErrTooLarge.
	ErrTooLarge = errs.Kind("mpegts: too large", media.ErrTooLarge)
)

// Limits used when the matching field of ReaderOptions is zero.
const (
	DefaultProbe     = 8 << 20  // bytes read to find the streams
	DefaultMaxPacket = 32 << 20 // bytes of one packet
)

// ReaderOptions changes how a Reader reads. A nil *ReaderOptions, or a zero or
// negative field, means the default.
type ReaderOptions struct {
	// Program is the number of the program to read; 0 is the first that
	// has pictures, or else the first.
	Program int
	// Probe is how far into the stream NewReader looks for the tables and
	// for the setup of each track.
	Probe int64
	// MaxPacket bounds the data of one packet.
	MaxPacket int64
}

// clock is the rate of a transport stream's timestamps.
const clock = 90000

const (
	syncByte = 0x47
	tsSize   = 188
	wrap     = 1 << 33
	// maxStreams bounds the streams of a program, and maxPrograms the
	// programs that are looked at.
	maxStreams  = 64
	maxPrograms = 64
)

type streamKind uint8

const (
	kindOther streamKind = iota // a PES packet is a packet
	kindAVC
	kindHEVC
	kindMPEGVideo
	kindADTS
	kindMPEGAudio
	kindAC3
	kindDVBSub
	kindTeletext
)

// stream puts one elementary stream together.
type stream struct {
	pid   int
	idx   int   // in tracks
	also  []int // the IDs of further tracks that get the same packets
	kind  streamKind
	ready bool // the track has its setup

	cc     int // the continuity counter, -1 before the first packet
	open   bool
	pes    []byte
	pesPos int64
	random bool // the random access indicator of the PES's first packet

	last     int64 // the last timestamp, unwrapped
	hasLast  bool
	duration int64 // between the last two pictures

	annex *annexb.Stream

	sound frames.Sounds
	// MPEG video is cut where its pictures begin, which need not be where
	// PES packets do.
	video   *mpegvideo.Splitter
	seenPES bool // since the start or a jump
}

// Reader reads a transport stream.
type Reader struct {
	in      input
	size    int64 // -1 if unknown
	pktSize int   // 188, 192 or 204
	begin   int64 // offset of the first sync byte

	tracks  []media.Track
	streams map[int]*stream
	order   []*stream // by idx

	queue []media.Packet
	eof   bool
	fail  error // returned after the queue

	start     int64 // the timestamp that is time 0, unwrapped
	ref       int64 // the first timestamp seen
	hasRef    bool
	duration  time.Duration
	scrambled bool

	// After Seek: give a packet of this track first, and leave out its
	// packets before from.
	firstTrack int
	from       int64

	maxPacket int
}

// NewReader reads the tables of a stream and the start of each of its
// elementary streams. With an io.ReadSeeker Seek works and Duration is
// known.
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
	rd := &Reader{size: -1, streams: map[int]*stream{}, maxPacket: int(min(o.MaxPacket, 1<<30))}
	rd.in.r = r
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
			rd.in.rs, rd.in.off, rd.size = rs, at, end
		}
	}
	if err := rd.sync(); err != nil {
		return nil, err
	}
	rd.in.keep = true
	program, err := rd.tables(o.Program, o.Probe)
	if err != nil {
		return nil, err
	}
	rd.in.rewind(rd.begin)
	rd.in.keep = false
	rd.addStreams(program)
	if len(rd.tracks) == 0 {
		return nil, fmt.Errorf("%w: a program without streams", ErrFormat)
	}
	if err := rd.probe(o.Probe); err != nil {
		return nil, err
	}
	if rd.in.rs != nil {
		if err := rd.measure(); err != nil {
			return nil, err
		}
	}
	return rd, nil
}

// Tracks returns the program's streams; their IDs are the PIDs, but for the
// further services of a DVB subtitle stream and further subtitle pages of a
// teletext stream. Do not change the slice.
func (rd *Reader) Tracks() []media.Track { return rd.tracks }

// Start returns the stream's own time, in ticks of 90 kHz, that the
// Reader's time 0 stands for: what a transport stream's times are counted
// from, which is rarely 0.
//
// Experimental: new in 1.3.
func (rd *Reader) Start() int64 { return rd.start }

// Duration returns the length of the stream, or 0 when the input cannot
// seek.
func (rd *Reader) Duration() time.Duration { return rd.duration }

// probe reads until every track has its setup, and finds the time that the
// stream begins at.
func (rd *Reader) probe(limit int64) error {
	ready := func() bool {
		for _, s := range rd.order {
			if !s.ready {
				return false
			}
		}
		return true
	}
	for !ready() && !rd.eof && rd.in.pos()-rd.begin < limit {
		if err := rd.step(); err != nil {
			return err
		}
	}
	// Time 0 is the earliest time among the packets so far.
	for len(rd.queue) == 0 && !rd.eof && rd.in.pos()-rd.begin < limit {
		if err := rd.step(); err != nil {
			return err
		}
	}
	if len(rd.queue) == 0 && rd.scrambled {
		return fmt.Errorf("mpegts: a scrambled stream: %w", media.ErrUnsupported)
	}
	rd.start = rd.ref
	for i, p := range rd.queue {
		if i == 0 || p.DTS < rd.start {
			rd.start = p.DTS
		}
	}
	// A stream whose first PES packet is still open can start earlier.
	for _, s := range rd.order {
		if _, dts, ok := rd.peekTime(s.pes); ok {
			rd.start = min(rd.start, rd.ref+diff(dts, rd.ref))
		}
	}
	for _, s := range rd.order {
		rd.setup(s)
	}
	return nil
}

// setup fills in the track of s from what its stream has had.
func (rd *Reader) setup(s *stream) {
	if s.annex == nil {
		return
	}
	record, in := s.annex.Record()
	t := &rd.tracks[s.idx]
	t.CodecPrivate = record
	t.Width, t.Height = in.Width, in.Height
	if in.SARWidth > 0 && in.SARHeight > 0 && in.SARWidth != in.SARHeight && in.Width > 0 {
		t.DisplayWidth = int(min(max(int64(in.Width)*int64(in.SARWidth)/int64(in.SARHeight), 1), 1<<20))
		t.DisplayHeight = in.Height
	}
	t.Color = media.ColorInfo{Primaries: in.Primaries, Transfer: in.Transfer, Matrix: in.Matrix, FullRange: in.FullRange, BitDepth: in.LumaBits}
}

// ReadPacket returns the next packet. Packets come in the order in which
// their ends are in the stream. Times count from the earliest timestamp at
// the start of the stream.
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
				if p.PTS-rd.start < rd.from {
					continue
				}
				rd.firstTrack = 0
				rd.queue = append(held, rd.queue...) // the others follow it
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
			rd.fail = nil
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

// step reads one transport packet.
func (rd *Reader) step() error {
	b, pos, err := rd.packet()
	if err != nil {
		if err == io.EOF {
			rd.finish()
			return nil
		}
		return err
	}
	pid := int(b[1]&0x1f)<<8 | int(b[2])
	s := rd.streams[pid]
	if s == nil || b[1]&0x80 != 0 { // not ours, or marked damaged
		return nil
	}
	if b[3]&0xc0 != 0 {
		rd.scrambled = true
		return nil
	}
	payload, random, jump := split(b)
	if payload == nil {
		return nil
	}
	cc := int(b[3] & 15)
	if cc == s.cc && !jump {
		return nil // sent twice
	}
	if s.cc >= 0 && cc != (s.cc+1)&15 && !jump {
		s.sound.Reset() // packets are lost
	}
	s.cc = cc
	if b[1]&0x40 != 0 {
		rd.flush(s)
		s.open, s.pesPos, s.random = true, pos, random
		s.pes = s.pes[:0]
	}
	if !s.open {
		return nil
	}
	if len(s.pes)+len(payload) > rd.maxPacket {
		s.open, s.pes = false, nil
		rd.fail = fmt.Errorf("%w: a packet over %d bytes", ErrTooLarge, rd.maxPacket)
		return nil
	}
	s.pes = append(s.pes, payload...)
	// A PES packet that gives its length ends without waiting for the next.
	if len(s.pes) >= 6 {
		if n := int(s.pes[4])<<8 | int(s.pes[5]); n > 0 && len(s.pes) >= 6+n {
			s.pes = s.pes[:6+n]
			rd.flush(s)
		}
	}
	return nil
}

// split returns the payload of a transport packet, and whether its
// adaptation field marks a place to begin or a jump.
func split(b []byte) (payload []byte, random, jump bool) {
	at := 4
	if b[3]&0x20 != 0 {
		n := int(b[4])
		if n > 0 && n <= tsSize-5 {
			jump, random = b[5]&0x80 != 0, b[5]&0x40 != 0
		}
		at += 1 + n
	}
	if b[3]&0x10 == 0 || at >= tsSize {
		return nil, random, jump
	}
	return b[at:tsSize], random, jump
}

// finish ends every stream at the end of the input.
func (rd *Reader) finish() {
	if rd.eof {
		return
	}
	rd.eof = true
	open := slices.Clone(rd.order)
	slices.SortFunc(open, func(a, b *stream) int { return int(a.pesPos - b.pesPos) })
	for _, s := range open {
		rd.flush(s)
		s.sound.Reset()
		if s.video != nil {
			s.video.Flush(rd.picture(s))
		}
	}
}

// timestamp reads the 33 bits of a PTS or DTS.
func timestamp(b []byte) int64 {
	return int64(b[0]>>1&7)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
}

// diff is a-b of two timestamps, of which one may have started over.
func diff(a, b int64) int64 {
	d := (a - b) & (wrap - 1)
	if d >= wrap/2 {
		d -= wrap
	}
	return d
}

// parsePES returns the payload of a PES packet and its timestamps.
func parsePES(b []byte) (payload []byte, pts, dts int64, timed, ok bool) {
	if len(b) < 6 || b[0] != 0 || b[1] != 0 || b[2] != 1 {
		return nil, 0, 0, false, false
	}
	switch b[3] {
	case 0xbc, 0xbe, 0xbf, 0xf0, 0xf1, 0xf2, 0xf8, 0xff: // no header
		return b[6:], 0, 0, false, true
	}
	if len(b) < 9 || b[6]&0xc0 != 0x80 {
		return nil, 0, 0, false, false
	}
	n := 9 + int(b[8])
	if n > len(b) {
		return nil, 0, 0, false, false
	}
	if b[7]&0x80 != 0 && n >= 14 {
		pts = timestamp(b[9:])
		dts, timed = pts, true
		if b[7]&0x40 != 0 && n >= 19 {
			dts = timestamp(b[14:])
		}
	}
	return b[n:], pts, dts, timed, true
}

func (rd *Reader) peekTime(pes []byte) (pts, dts int64, ok bool) {
	_, pts, dts, timed, ok := parsePES(pes)
	return pts, dts, ok && timed && rd.hasRef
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

// flush makes packets of the PES packet that s has put together.
func (rd *Reader) flush(s *stream) {
	if !s.open {
		return
	}
	s.open = false
	data, pts, dts, timed, ok := parsePES(s.pes)
	if !ok || len(data) == 0 {
		return
	}
	if s.kind == kindMPEGVideo {
		rd.mpegPictures(s, data, pts, dts, timed)
		return
	}
	id := rd.tracks[s.idx].ID
	if timed {
		d := diff(pts, dts)
		before, had := s.last, s.hasLast
		dts = rd.unwrap(s, dts)
		pts = dts + d
		if had && dts > before && dts-before < clock {
			s.duration = dts - before
		}
	} else {
		dts = rd.ref
		if s.hasLast {
			dts = s.last + s.duration
			s.last = dts
		}
		pts = dts
	}
	switch s.kind {
	case kindAVC, kindHEVC:
		rd.pictures(s, data, pts, dts)
		return
	case kindADTS:
		rd.sounds(s, frames.ADTS, data, pts, timed)
		return
	case kindMPEGAudio:
		rd.sounds(s, frames.MPEG, data, pts, timed)
		return
	case kindAC3:
		rd.sounds(s, frames.AC3, data, pts, timed)
		return
	case kindDVBSub:
		// As Matroska has them: without the two bytes before the
		// segments and the marker after them.
		if len(data) >= 2 && data[0] == 0x20 && data[1] == 0 {
			data = data[2:]
			if len(data) > 0 && data[len(data)-1] == 0xff {
				data = data[:len(data)-1]
			}
		}
		if len(data) == 0 {
			return
		}
	}
	key := rd.tracks[s.idx].Codec != media.CodecMPEG4 || vfw.KeyMPEG4(data)
	data = bytes.Clone(data)
	rd.queue = append(rd.queue, media.Packet{Track: id, PTS: pts, DTS: dts, Key: key, Pos: s.pesPos, Data: data})
	for _, id := range s.also {
		rd.queue = append(rd.queue, media.Packet{Track: id, PTS: pts, DTS: dts, Key: key, Pos: s.pesPos, Data: data})
	}
}

// mpegPictures takes a PES packet of MPEG-1 or MPEG-2 video. Its times are
// those of the first picture that begins in it.
func (rd *Reader) mpegPictures(s *stream, data []byte, pts, dts int64, timed bool) {
	if timed {
		d := diff(pts, dts)
		before, had := s.last, s.hasLast
		dts = rd.unwrap(s, dts)
		pts = dts + d
		if had && dts > before && dts-before < clock {
			s.duration = dts - before
		}
	}
	if !s.seenPES {
		s.seenPES, s.video.Next = true, rd.ref
	}
	if !s.video.Push(data, s.pesPos, pts, dts, timed, rd.picture(s)) {
		rd.fail = fmt.Errorf("%w: a picture over %d bytes", ErrTooLarge, rd.maxPacket)
	}
}

// picture makes a packet of a picture of s.
func (rd *Reader) picture(s *stream) func(mpegvideo.Picture) {
	return func(p mpegvideo.Picture) {
		t := &rd.tracks[s.idx]
		s.video.Info().Apply(t)
		s.ready = s.ready || p.Key
		rd.queue = append(rd.queue, media.Packet{Track: t.ID, PTS: p.PTS, DTS: p.DTS, Key: p.Key, Pos: p.Pos, Data: p.Data})
	}
}

// pictures makes packets of H.264 or H.265: one for each access unit, which
// a delimiter begins where a PES packet holds several.
func (rd *Reader) pictures(s *stream, data []byte, pts, dts int64) {
	delimiter := []byte{0, 0, 1, 0x09}
	if s.kind == kindHEVC {
		delimiter = []byte{0, 0, 1, 0x46}
	}
	for n := 0; len(data) > 0; n++ {
		unit := data
		if i := bytes.Index(data[min(4, len(data)):], delimiter); i >= 0 && n < 64 {
			// Only a delimiter after a picture begins another.
			unit = data[:i+4]
		}
		data = data[len(unit):]
		out, key := s.annex.Convert(unit)
		if len(out) == 0 {
			continue
		}
		rd.queue = append(rd.queue, media.Packet{
			Track: rd.tracks[s.idx].ID, PTS: pts, DTS: dts, Key: key || s.random && n == 0, Pos: s.pesPos, Data: out,
		})
		pts, dts = pts+s.duration, dts+s.duration
	}
	if record, _ := s.annex.Record(); record != nil && !s.ready {
		s.ready = true
	}
}

// sounds cuts the bytes of a sound stream into frames. The PES packet's time
// is that of the first frame that begins in it.
func (rd *Reader) sounds(s *stream, parse frames.Parser, data []byte, pts int64, timed bool) {
	t := &rd.tracks[s.idx]
	s.sound.Parse, s.sound.Sync = parse, syncStart(s.kind)
	s.sound.Push(data, s.pesPos, pts, timed, func(c frames.Cut) {
		f := c.Frame
		if !s.ready {
			s.ready = true
			t.SampleRate, t.Channels = f.Rate, f.Channels
			switch {
			case s.kind == kindADTS:
				t.CodecPrivate = []byte{f.Config[0], f.Config[1]}
			case s.kind == kindMPEGAudio && f.Layer == 3:
				t.Codec = media.CodecMP3
			case s.kind == kindMPEGAudio:
				t.Codec = fmt.Sprintf("mp%d", f.Layer)
			}
		}
		if c.Join {
			last := &rd.queue[len(rd.queue)-1]
			last.Data = append(last.Data, c.Data...)
			return
		}
		rd.queue = append(rd.queue, media.Packet{
			Track: t.ID, PTS: c.PTS, DTS: c.PTS, Duration: c.Duration, Key: true, Pos: c.Pos,
			Data: c.Data[f.Header:],
		})
	})
}

func syncStart(k streamKind) byte {
	if k == kindAC3 {
		return 0x0b
	}
	return 0xff
}
