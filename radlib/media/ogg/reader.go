package ogg

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdur"
)

// Reader demultiplexes an Ogg file. It implements media.Demuxer, and
// media.Seeker when created from an io.ReadSeeker.
//
// Tracks are found from the beginning-of-stream pages. Chained files
// (a new group of streams after the previous ones end, as written by
// internet radio) add tracks as they appear; Tracks returns the ones seen
// so far.
//
// In a file that was cut, the first packets of a track can be from before
// its start: their times are less than 0.
//
// Pages with a wrong checksum are skipped. What they held is missing, and so
// is a packet that was only partly on them; the packets after it keep their
// times, so the gap shows there.
type Reader struct {
	rs     io.ReadSeeker
	pr     *PageReader
	size   int64
	tracks []media.Track
	st     map[uint32]*stream
	order  []*stream
	queue  []media.Packet
	eof    bool
	// group numbers the groups of a chained file; sawData is set by a
	// page that is not a BOS page, so the next BOS page starts a group.
	group   int
	sawData bool
	// bos finds a ready stream by its BOS page, for seen.
	bos map[bosKey]*stream
	// chained holds what nextGroup found for a group, -1 for nothing.
	chained map[int]int64
	// MaxPacket bounds the size of one packet, in bytes; a larger one
	// fails ReadPacket. Zero means DefaultMaxPacket. A negative value
	// means no limit, for trusted input only: a packet may continue
	// over any number of pages, so a hostile stream can then make the
	// Reader hold a packet as large as the stream. NewReader sets it to
	// DefaultMaxPacket and reads the stream headers under that limit, so
	// a change applies only to later packets; NewReaderOptions sets it
	// from ReaderOptions.MaxPacket before reading anything.
	MaxPacket int

	headerMax int   // the largest MaxPacket header packets were read under, -1 for none
	base      int64 // where r stood at the start; positions count from it
	unready   int   // streams whose headers are not complete
	failed    error // the streams hold more than holdLimit: ReadPacket ends here
	// curGroup is the group being read and cur its streams (see
	// enterGroup). held is what they hold, as stream.holds counts it, and
	// pastHeld what the streams of the other groups do.
	curGroup       int
	cur            []*stream
	held, pastHeld int64
	farthest       int64 // the largest page position read

	headless int    // see Headless
	stray    uint32 // serial number of the last one of them

	// Duration is the length of the longest track NewReader found, from
	// the last granule position of each stream (Track.Duration), or 0
	// when unknown: r is not an io.ReadSeeker, or no stream's last page
	// was found in the final 4 MiB. Tracks of a chained file that start
	// after NewReader returns are not counted.
	Duration time.Duration
}

// Headless returns how many streams were left out so far because the page
// that begins them, and says what they hold, is damaged or missing. In a
// chained file that can be a whole song. A recording that starts in the
// middle of a stream counts as well.
func (rd *Reader) Headless() int { return rd.headless }

// DefaultMaxPacket is the packet size limit, in bytes, used when
// Reader.MaxPacket is zero (16 MiB).
const DefaultMaxPacket = 16 << 20

type stream struct {
	serial   uint32
	id       int
	codec    string
	headers  [][]byte
	nheaders int // total header packets; 0 until known
	ready    bool
	partial  []byte
	skipCont bool // drop the continuation of a packet whose start was lost
	// Timing.
	gran      int64 // granule at the end of the last page (for Theora the frames up to there), or noGran before the first audio page
	onlyPage  bool  // times begin at 0 by the rule for a single page, see timePage
	begin     bool  // no page of data has come since the headers
	oldTheora bool  // a version whose granules count from 0, not 1
	pending   []media.Packet
	rate      int64 // granule units per second
	preSkip   int64
	theora    uint  // Theora granule shift; 0 for other codecs
	skipTo    int64 // after a seek: drop Theora's frames before this one until a key frame, or noGran
	vorbis    *pktdur.Vorbis
	// Of Speex: the samples of a packet; how far the times of the packets are
	// ahead of the granule positions, which is the encoder's lookahead; and
	// the delay of the decoder.
	speexPacket, speexAhead, speexTail int64

	flacBlock int64 // fixed block size from STREAMINFO (if min == max)
	ended     bool
	resume    bool   // after a seek: drop complete packets on the first page
	lead      []byte // then the first byte of the last Vorbis packet that ends there
	seq       int64  // sequence number of the last page, -1 if that says nothing
	lost      bool   // pages are missing since the granule position gran
	group     int    // the chain group the stream belongs to
	bosPos    int64  // position of its BOS page
	replay    int    // header packets to drop when its BOS page is read again
	hdrEnd    int64  // position of the page with its last header packet, once ready
	hdrCount  int    // how many header packets it had, once ready
	// What the stream counts towards Reader.held.
	hdrCost  int64 // its header packets, and the Track once ready
	pendData int64 // the data of pending
	held     int64 // its share of Reader.held or pastHeld
	past     bool  // its chain group is over: only the Track is left
}

// The Reader keeps the header packets of every stream, packets that
// continue on a later page and packets waiting for a granule position.
// MaxPacket bounds each one; these bound them together, over all streams,
// counting what an empty packet or stream costs too, so a small file of
// many small pieces cannot take gigabytes (#103). The streams of earlier
// groups of a chained file stay for good, for Tracks and Seek, but count
// only by what they take over the size of the file read: a radio station
// may send any number of songs.
const (
	holdPackets = 16       // the total is this many times MaxPacket
	minHold     = 16 << 20 // but no less than this, in bytes
	streamCost  = 1 << 10  // a stream, its Track and its map entries
	packetCost  = 128      // a packet, over its data
)

// holds returns the bytes s holds. A ready stream of an earlier group
// leaves out its headers, which are no larger than they were in the file.
func (s *stream) holds() int64 {
	n := streamCost + s.pendData + packetCost*int64(cap(s.pending)) + int64(cap(s.partial))
	if !s.past || !s.ready {
		n += s.hdrCost
	}
	return n
}

// enterGroup makes g the chain group being read.
func (rd *Reader) enterGroup(g int) {
	if g == rd.curGroup {
		return
	}
	for _, x := range rd.cur {
		if len(x.pending) == 0 {
			x.pending = nil
		}
		rd.setPast(x, true)
	}
	rd.cur = rd.cur[:0]
	rd.curGroup = g
}

// setPast says whether s belongs to an earlier group.
func (rd *Reader) setPast(s *stream, past bool) {
	if s.past != past {
		*rd.share(s) -= s.held
		s.held = 0
		s.past = past
	}
	rd.account(s) // the page being read checks the limit
}

// share returns the sum s counts towards.
func (rd *Reader) share(s *stream) *int64 {
	if s.past {
		return &rd.pastHeld
	}
	return &rd.held
}

// account brings the sum of what the streams hold up to date with s and
// returns an error when it is over holdLimit.
func (rd *Reader) account(s *stream) error {
	n := s.holds()
	*rd.share(s) += n - s.held
	s.held = n
	if limit := rd.holdLimit(); limit >= 0 && rd.held+max(0, rd.pastHeld-rd.farthest) > limit {
		return fmt.Errorf("%w: the headers and unfinished packets of all streams together are larger than %d bytes", ErrTooLarge, limit)
	}
	return nil
}

// holdLimit returns the most bytes all streams may hold together, or -1
// for no limit. It follows the largest of MaxPacket now and when header
// packets were read, as those are still held.
func (rd *Reader) holdLimit() int64 {
	limit := rd.maxPacket()
	if limit < 0 || rd.headerMax < 0 {
		return -1
	}
	most := int64(max(limit, rd.headerMax))
	if most > math.MaxInt64/holdPackets {
		return math.MaxInt64
	}
	return max(minHold, holdPackets*most)
}

// maxPacket returns MaxPacket, DefaultMaxPacket when it is zero, or -1
// (no limit) when it is negative.
func (rd *Reader) maxPacket() int {
	switch {
	case rd.MaxPacket == 0:
		return DefaultMaxPacket
	case rd.MaxPacket < 0:
		return -1
	}
	return rd.MaxPacket
}

// NewReader reads the stream headers of r and returns a Reader. If r is
// an io.ReadSeeker, Seek and duration discovery are available.
func NewReader(r io.Reader) (*Reader, error) {
	return NewReaderOptions(r, nil)
}

// ReaderOptions bounds what a Reader loads into memory. A nil
// *ReaderOptions or a zero field means the default; a negative field
// means no limit, for trusted input only. Going over a limit gives an
// error wrapping ErrTooLarge, which also matches media.ErrTooLarge.
//
// The header packets and unfinished packets of all streams that play
// together are also bounded together, at 16 times MaxPacket or 16 MiB,
// whichever is more (256 MiB by default).
type ReaderOptions struct {
	// MaxPacket bounds the size of one packet, stream headers included,
	// in bytes; it becomes Reader.MaxPacket. Zero means DefaultMaxPacket;
	// a negative value means no limit, for trusted input only (see
	// Reader.MaxPacket). It is an int, not an int64 as in matroska and
	// mp4, because Reader.MaxPacket is an int.
	MaxPacket int
}

// NewReaderOptions is NewReader with limits on what the Reader loads
// into memory; nil means the defaults, as for NewReader. The limits
// apply from the first page.
func NewReaderOptions(r io.Reader, opt *ReaderOptions) (*Reader, error) {
	rd := &Reader{st: map[uint32]*stream{}, MaxPacket: DefaultMaxPacket}
	if opt != nil && opt.MaxPacket != 0 {
		rd.MaxPacket = opt.MaxPacket
	}
	if rs, ok := r.(io.ReadSeeker); ok {
		start, err := rs.Seek(0, io.SeekCurrent)
		if err == nil {
			rd.rs = rs
			rd.base = start
			if end, err := rs.Seek(0, io.SeekEnd); err == nil {
				rd.size = end
			}
			if _, err := rs.Seek(start, io.SeekStart); err != nil {
				return nil, err
			}
		}
	}
	rd.pr = NewPageReader(r)
	// Read until every stream that has started has its headers. A stream
	// may never complete them, so the packets of the others that queue up
	// meanwhile are bounded too.
	counted, queued := 0, int64(0)
	for {
		for ; counted < len(rd.queue); counted++ {
			queued += packetCost + int64(cap(rd.queue[counted].Data))
		}
		if limit := rd.holdLimit(); limit >= 0 && queued > limit {
			break
		}
		if len(rd.order) > 0 && rd.unready == 0 {
			break
		}
		if err := rd.readPage(); err != nil {
			if err == io.EOF {
				if len(rd.order) == 0 {
					return nil, fmt.Errorf("%w: no streams", ErrFormat)
				}
				break
			}
			return nil, err
		}
	}
	if rd.rs != nil {
		rd.findDurations()
		for _, t := range rd.tracks {
			rd.Duration = max(rd.Duration, media.ToDuration(t.Duration, t.Timescale))
		}
	}
	return rd, nil
}

// Tracks returns the tracks found so far.
func (rd *Reader) Tracks() []media.Track { return rd.tracks }

// Serial returns the Ogg serial number of a track.
func (rd *Reader) Serial(track int) uint32 {
	for _, s := range rd.order {
		if s.id == track {
			return s.serial
		}
	}
	return 0
}

// ReadPacket returns the next data packet. Header packets are not
// returned; they are in the tracks' CodecPrivate.
func (rd *Reader) ReadPacket() (media.Packet, error) {
	for len(rd.queue) == 0 {
		if rd.failed != nil {
			return media.Packet{}, rd.failed
		}
		if rd.eof {
			return media.Packet{}, io.EOF
		}
		if err := rd.readPage(); err != nil {
			if err == io.EOF {
				rd.eof = true
				rd.flushPending()
				continue
			}
			return media.Packet{}, err
		}
	}
	p := rd.queue[0]
	rd.queue = rd.queue[1:]
	return p, nil
}

func (rd *Reader) readPage() error {
	pg, err := rd.pr.ReadPage()
	if err != nil {
		return err
	}
	rd.farthest = max(rd.farthest, pg.Pos)
	if pg.Flags&FlagBOS == 0 {
		rd.sawData = true
	}
	s := rd.st[pg.Serial]
	if s == nil {
		if pg.Flags&FlagBOS == 0 {
			// A stray page of an unknown stream.
			if rd.headless == 0 || rd.stray != pg.Serial {
				rd.stray = pg.Serial
				rd.headless++
			}
			return nil
		}
		if s = rd.seen(pg); s == nil {
			if rd.sawData {
				rd.group++
				rd.sawData = false
			}
			s = &stream{serial: pg.Serial, gran: noGran, group: rd.group, bosPos: pg.Pos}
			rd.order = append(rd.order, s)
			rd.unready++
			if rd.bos == nil {
				rd.bos = map[bosKey]*stream{}
			}
			rd.bos[bosKey{pg.Serial, pg.Pos}] = s
		}
		rd.st[pg.Serial] = s
		rd.enterGroup(s.group)
		rd.setPast(s, false)
		rd.cur = append(rd.cur, s)
	}
	err = rd.streamPage(s, pg)
	if e := rd.account(s); e != nil {
		rd.failed = e
		if err == nil {
			err = e
		}
	}
	return err
}

// streamPage takes the packets of page pg of stream s.
func (rd *Reader) streamPage(s *stream, pg *Page) error {
	if s.codec == "skip" {
		if pg.Flags&FlagEOS != 0 {
			delete(rd.st, pg.Serial)
		}
		return nil
	}
	if pg.Flags&FlagBOS != 0 {
		s.seq = -1
	}
	if s.seq >= 0 && int32(pg.Sequence-uint32(s.seq)) > 1 {
		rd.gap(s)
	}
	s.seq = int64(pg.Sequence)
	parts, lastComplete := pg.Packets()
	if s.resume {
		s.resume = false
		s.partial = nil
		s.skipCont = false
		if pg.Flags&FlagEOS != 0 {
			s.ended = true
			delete(rd.st, pg.Serial)
			return nil
		}
		if !lastComplete {
			s.partial = append([]byte(nil), parts[len(parts)-1]...)
			parts = parts[:len(parts)-1]
		}
		if s.vorbis != nil {
			// The next packet needs the size of the one before it, which
			// can begin on an earlier page. Seek has seen it there.
			s.vorbis.Next(s.lead)
		}
		if pg.Granule != -1 {
			s.gran = s.frames(pg.Granule)
		}
		return nil
	}
	cont := pg.Flags&FlagContinued != 0
	var done [][]byte
	for i, part := range parts {
		// A header packet read before (see seen) is only counted. Its
		// first byte stands for it, so MaxPacket, which may be lower
		// now, does not refuse it.
		drop := len(done) < s.replay
		if drop {
			part = part[:min(len(part), 1)]
		}
		var pkt []byte
		owned := false // pkt is ours, not a part of the page's buffer
		if i == 0 && cont {
			if s.skipCont || s.partial == nil {
				// Lost the start of this packet.
				s.partial = nil
				if i == len(parts)-1 && !lastComplete {
					s.skipCont = true
					continue
				}
				s.skipCont = false
				continue
			}
			pkt = append(s.partial, part...)
			owned = true
			s.partial = nil
		} else {
			if s.partial != nil {
				// Packet was left unfinished but this page does not continue it.
				s.partial = nil
			}
			s.skipCont = false
			pkt = part
		}
		if drop {
			pkt = pkt[:min(len(pkt), 1)]
		}
		if limit := rd.maxPacket(); limit >= 0 && len(pkt) > limit {
			return fmt.Errorf("%w: larger than %d bytes", ErrTooLarge, limit)
		}
		if !owned {
			pkt = append([]byte(nil), pkt...)
		}
		if i == len(parts)-1 && !lastComplete {
			// Not copied when owned: a packet over many small pages
			// would be copied whole for each of them.
			s.partial = pkt
			continue
		}
		done = append(done, pkt)
	}
	for _, pkt := range done {
		if s.codec == "skip" {
			break // found out from an earlier packet of this page
		}
		if s.replay > 0 {
			s.replay--
			continue
		}
		if !s.ready {
			if err := rd.header(s, pkt); err != nil {
				return err
			}
			s.hdrEnd, s.begin = pg.Pos, true
			continue
		}
		s.pending = append(s.pending, media.Packet{Track: s.id, Data: pkt, Pos: pg.Pos})
		s.pendData += int64(cap(pkt))
	}
	if s.ready && pg.Granule != -1 && len(s.pending) > 0 {
		rd.timePage(s, pg)
	}
	if pg.Flags&FlagEOS != 0 {
		s.ended = true
		s.partial = nil
		rd.flushStream(s)
		s.dropPending()
		delete(rd.st, pg.Serial) // a chained file may reuse the serial
	}
	return nil
}

// gap tells s that pages are missing before the one being read (#384).
func (rd *Reader) gap(s *stream) {
	s.partial = nil // its end is lost
	if !s.ready || s.resume {
		return
	}
	if s.gran == noGran && !s.begin {
		s.dropPending() // nothing says their time
	}
	rd.flushStream(s)
	s.lost = true
	if s.vorbis != nil {
		s.vorbis.Reset()
	}
}

// seen returns the stream whose BOS page pg is, read again after a Seek
// back past it (a later group of a chained file), made ready to replay:
// the header packets it has are dropped instead of adding a track again.
func (rd *Reader) seen(pg *Page) *stream {
	x := rd.bos[bosKey{pg.Serial, pg.Pos}]
	if x == nil {
		return nil
	}
	x.ended = false
	x.dropPending()
	x.partial = nil
	x.skipCont = false
	x.resume = false
	x.gran = noGran
	x.lost = false
	x.begin = true
	if x.vorbis != nil {
		x.vorbis.Reset()
	}
	x.replay = x.hdrCount
	if !x.ready {
		x.replay = len(x.headers) // the rest are still to come
	}
	return x
}

// dropPending empties s.pending, and frees it when it is large or the
// stream is over.
func (s *stream) dropPending() {
	clear(s.pending) // the packets are the caller's now, or gone
	s.pending = s.pending[:0]
	if s.ended || cap(s.pending) > 1<<10 {
		s.pending = nil
	}
	s.pendData = 0
}

// bosKey names a stream by its BOS page.
type bosKey struct {
	serial uint32
	pos    int64
}

// header handles one header packet of a stream.
func (rd *Reader) header(s *stream, pkt []byte) error {
	if len(s.headers) == 0 {
		if err := rd.identify(s, pkt); err != nil {
			return err
		}
		if s.codec == "skip" {
			return nil
		}
	}
	if m := rd.maxPacket(); m < 0 || rd.headerMax < 0 {
		rd.headerMax = -1
	} else {
		rd.headerMax = max(rd.headerMax, m)
	}
	s.headers = append(s.headers, pkt)
	s.hdrCost += packetCost + int64(cap(pkt))
	if s.codec == media.CodecFLAC && s.nheaders <= 0 && len(s.headers) > 1 && len(pkt) > 0 && pkt[0]&0x80 != 0 {
		rd.finishHeaders(s) // last-metadata-block flag
		return nil
	}
	if s.nheaders > 0 && len(s.headers) >= s.nheaders {
		rd.finishHeaders(s)
	}
	return nil
}

func (rd *Reader) identify(s *stream, p []byte) error {
	t := media.Track{ID: len(rd.tracks) + 1}
	switch {
	case len(p) >= 19 && string(p[:8]) == "OpusHead":
		t.Kind, t.Codec = media.KindAudio, media.CodecOpus
		t.Channels = int(p[9])
		s.preSkip = int64(binary.LittleEndian.Uint16(p[10:]))
		t.SampleRate = int(binary.LittleEndian.Uint32(p[12:]))
		if t.SampleRate == 0 {
			t.SampleRate = 48000
		}
		t.CodecDelay = s.preSkip
		t.SeekPreroll = int64(80 * time.Millisecond)
		t.Timescale, s.rate = 48000, 48000
		s.nheaders = 2
	case len(p) >= 30 && p[0] == 1 && string(p[1:7]) == "vorbis":
		t.Kind, t.Codec = media.KindAudio, media.CodecVorbis
		t.Channels = int(p[11])
		t.SampleRate = int(binary.LittleEndian.Uint32(p[12:]))
		t.Timescale, s.rate = int64(t.SampleRate), int64(t.SampleRate)
		s.nheaders = 3
	case len(p) >= 51 && p[0] == 0x7f && string(p[1:5]) == "FLAC" && string(p[9:13]) == "fLaC":
		t.Kind, t.Codec = media.KindAudio, media.CodecFLAC
		si := p[17:]
		minB := int64(binary.BigEndian.Uint16(si[0:]))
		maxB := int64(binary.BigEndian.Uint16(si[2:]))
		if minB == maxB {
			s.flacBlock = minB
		}
		v := binary.BigEndian.Uint64(si[10:])
		t.SampleRate = int(v >> 44)
		t.Channels = int(v>>41&7) + 1
		t.PCM.BitsPerSample = int(v>>36&31) + 1
		t.Timescale, s.rate = int64(t.SampleRate), int64(t.SampleRate)
		nh := int(binary.BigEndian.Uint16(p[7:]))
		if nh == 0 {
			nh = -1 // unknown: headers run until the last-metadata-block flag
		}
		s.nheaders = 1 + nh
	case len(p) >= 42 && p[0] == 0x80 && string(p[1:7]) == "theora":
		t.Kind, t.Codec = media.KindVideo, media.CodecTheora
		t.Width = int(binary.BigEndian.Uint16(p[10:])) << 4
		t.Height = int(binary.BigEndian.Uint16(p[12:])) << 4
		pw := int(p[14])<<16 | int(p[15])<<8 | int(p[16])
		ph := int(p[17])<<16 | int(p[18])<<8 | int(p[19])
		if pw > 0 && ph > 0 {
			t.DisplayWidth, t.DisplayHeight = pw, ph
		}
		num := int64(binary.BigEndian.Uint32(p[22:]))
		den := int64(binary.BigEndian.Uint32(p[26:]))
		if num > 0 && den > 0 {
			t.FrameRate = float64(num) / float64(den)
		}
		t.Timescale = num
		s.rate = num // granule frames are scaled by den below
		s.theora = uint(binary.BigEndian.Uint16(p[40:])>>5) & 31
		s.flacBlock = den
		s.oldTheora = p[7] < 3 || p[7] == 3 && (p[8] < 2 || p[8] == 2 && p[9] < 1)
		s.nheaders = 3
	case isSpeex(p):
		t.Kind, t.Codec = media.KindAudio, codecSpeex
		field := func(at int) int { return int(int32(binary.LittleEndian.Uint32(p[at:]))) }
		mode := field(40)
		t.SampleRate, t.Channels = field(36), min(max(field(48), 1), 2)
		s.speexPacket = int64(160<<mode) * int64(max(field(64), 1))
		// The header does not say how far the encoder and the decoder look
		// ahead; these are libspeex's.
		s.speexAhead = [3]int64{40, 143, 349}[mode]
		s.speexTail = 40 << mode
		t.CodecDelay = s.speexAhead + s.speexTail
		t.ExactEnd = true
		t.Timescale, s.rate = int64(t.SampleRate), int64(t.SampleRate)
		s.nheaders = 2 + field(68)
	default:
		// Unknown or metadata stream (Skeleton, ...): ignore it.
		s.codec = "skip"
		s.ready = true
		rd.unready--
		return nil
	}
	s.codec = t.Codec
	s.id = t.ID
	rd.tracks = append(rd.tracks, t)
	return nil
}

// codecSpeex is the Codec of a Speex track. Its CodecPrivate is the header
// packet.
const codecSpeex = "speex"

// isSpeex reports whether p is the header packet of a Speex stream that can
// be timed.
func isSpeex(p []byte) bool {
	if len(p) < 80 || string(p[:8]) != "Speex   " {
		return false
	}
	field := func(at int) int32 { return int32(binary.LittleEndian.Uint32(p[at:])) }
	rate, mode, frames, extra := field(36), field(40), field(64), field(68)
	return rate > 0 && rate <= 192000 && mode >= 0 && mode <= 2 && frames <= 64 && extra >= 0 && extra <= 16
}

func (rd *Reader) finishHeaders(s *stream) {
	s.ready = true
	rd.unready--
	t := rd.track(s)
	switch s.codec {
	case codecSpeex:
		t.CodecPrivate = s.headers[0]
		parseTags(t, vorbisComments(s.headers[1], ""))
	case media.CodecOpus:
		t.CodecPrivate = s.headers[0]
		parseOpusTags(t, s.headers[1])
	case media.CodecVorbis, media.CodecTheora:
		t.CodecPrivate = XiphLace(s.headers)
		if s.codec == media.CodecVorbis {
			s.vorbis = pktdur.NewVorbis(s.headers[0], s.headers[2])
		}
	case media.CodecFLAC:
		var b []byte
		b = append(b, s.headers[0][9:]...)
		for _, h := range s.headers[1:] {
			b = append(b, h...)
		}
		t.CodecPrivate = b
	}
	s.hdrCount = len(s.headers)
	s.headers = nil
	s.hdrCost = int64(cap(t.CodecPrivate) + len(t.Language) + len(t.Name))
}

func (rd *Reader) track(s *stream) *media.Track {
	if s.id > 0 && s.id <= len(rd.tracks) {
		return &rd.tracks[s.id-1] // see identify
	}
	return &media.Track{}
}

// parseOpusTags reads the language and title from the comment header.
func parseOpusTags(t *media.Track, p []byte) {
	parseTags(t, vorbisComments(p, "OpusTags"))
}

func parseTags(t *media.Track, comments []string) {
	for _, kv := range comments {
		k, v, _ := bytes.Cut([]byte(kv), []byte("="))
		switch string(bytes.ToUpper(k)) {
		case "LANGUAGE":
			t.Language = string(v)
		case "TITLE":
			t.Name = string(v)
		}
	}
}

// vorbisComments parses a Vorbis comment block after the given magic.
func vorbisComments(p []byte, magic string) []string {
	if len(p) < len(magic)+8 || string(p[:len(magic)]) != magic {
		return nil
	}
	p = p[len(magic):]
	vl := int(binary.LittleEndian.Uint32(p))
	if vl < 0 || vl > len(p)-8 { // no 4+vl+4: it wraps on 32-bit
		return nil
	}
	p = p[4+vl:]
	n := int(binary.LittleEndian.Uint32(p))
	p = p[4:]
	var out []string
	for i := 0; i < n && len(p) >= 4; i++ {
		l := int(binary.LittleEndian.Uint32(p))
		if l < 0 || l > len(p)-4 {
			break
		}
		out = append(out, string(p[4:4+l]))
		p = p[4+l:]
	}
	return out
}

// Comments returns the Vorbis comments (KEY=value) of an Opus, Vorbis or
// Speex track, parsed from commentHeader, the track's comment header packet
// (for Opus "OpusTags", for Vorbis and Speex the second header). It returns nil for
// other codecs or a header of the wrong kind.
func Comments(t media.Track, commentHeader []byte) []string {
	switch t.Codec {
	case media.CodecOpus:
		return vorbisComments(commentHeader, "OpusTags")
	case media.CodecVorbis:
		return vorbisComments(commentHeader, "\x03vorbis")
	case codecSpeex:
		return vorbisComments(commentHeader, "")
	}
	return nil
}

// packetSamples returns a packet's duration in granule units, or -1.
func (s *stream) packetSamples(p []byte) int64 {
	switch s.codec {
	case media.CodecOpus:
		return OpusPacketSamples(p)
	case media.CodecVorbis:
		if s.vorbis == nil {
			return -1
		}
		return s.vorbis.Next(p)
	case media.CodecFLAC:
		return pktdur.FLAC(p, s.flacBlock)
	case media.CodecTheora:
		return 1
	case codecSpeex:
		return s.speexPacket
	}
	return -1
}

// noGran stands for a granule position that is not known, or none. The others can be
// less than 0 in a file that was cut.
const noGran = math.MinInt64

// frames returns the granule position g without the split that Theora
// makes: keyframe index << shift | frames since. It keeps g so small that
// sums with it do not overflow.
func (s *stream) frames(g int64) int64 {
	g = min(max(g, -1<<61), 1<<61)
	if s.codec == media.CodecTheora {
		return g>>s.theora + g&(1<<s.theora-1)
	}
	return g
}

// timePage assigns timestamps to the packets that ended on page pg,
// working back from its granule position.
func (rd *Reader) timePage(s *stream, pg *Page) {
	end := s.frames(pg.Granule)
	durs := make([]int64, len(s.pending))
	sum := int64(0)
	known := true
	for i, p := range s.pending {
		d := s.packetSamples(p.Data)
		if d < 0 {
			known = false
			d = 0
		}
		durs[i] = d
		sum += d
	}
	start := end - sum
	switch {
	case s.gran != noGran && s.lost:
		start = max(start, s.gran)
	case s.gran != noGran:
		start = s.gran // the previous page's granule is authoritative
	case s.codec == codecSpeex && start < -s.speexAhead && (s.begin || s.onlyPage) && pg.Flags&FlagEOS != 0:
		// The only page: the granule position cuts the last packet, and the
		// first begins where it always does.
		start = -s.speexAhead
		s.onlyPage = true
	case s.oldTheora && start == -1:
		start = 0
	case start < 0 && (s.begin || s.onlyPage) && pg.Flags&FlagEOS != 0 && end > sum-durs[len(durs)-1]:
		// The only page, and too long by less than a packet: the end of the
		// last packet is cut off. By RFC 7845 more can be cut off there, but
		// whole packets too many mean that the start of the file was cut.
		start = 0
		s.onlyPage = true // also after a Seek of another track
	}
	s.begin, s.lost = false, false
	t, from := start, 0
	for i := range s.pending {
		p := &s.pending[i]
		p.PTS, p.DTS = rd.scale(s, t), rd.scale(s, t)
		d := durs[i]
		last := pg.Flags&FlagEOS != 0 && i == len(s.pending)-1 && known
		switch {
		case last && s.codec == codecSpeex:
			// The sound goes on past the granule position by as much as the
			// decoder is late. An encoder that did not send that much leaves
			// the packet longer than what it decodes to.
			d = max(min(end+s.speexTail-t, d+s.speexTail), 0)
		case last && t+d > end:
			d = max(end-t, 0) // trimmed final packet
		}
		p.Duration = rd.length(s, d)
		p.Key = s.isKey(p.Data)
		if s.skipTo != noGran && (p.Key || t >= s.skipTo) {
			s.skipTo, from = noGran, i
		}
		t += durs[i]
	}
	s.gran = end
	if s.skipTo != noGran {
		from = len(s.pending)
	}
	rd.queue = append(rd.queue, s.pending[from:]...)
	s.dropPending()
}

// isKey reports whether a packet can be decoded without those before it.
func (s *stream) isKey(p []byte) bool {
	return s.codec != media.CodecTheora || len(p) > 0 && p[0]&0x40 == 0
}

// length is scale for a number of samples or frames and not a position.
func (rd *Reader) length(s *stream, v int64) int64 {
	return rd.scale(s, v) - s.speexAhead
}

// scale converts a granule position to the track's timescale.
func (rd *Reader) scale(s *stream, v int64) int64 {
	if s.codec == media.CodecTheora {
		return v * s.flacBlock // flacBlock holds the frame-rate denominator
	}
	return v + s.speexAhead // 0 for other codecs
}

func (rd *Reader) flushStream(s *stream) {
	if len(s.pending) == 0 {
		return
	}
	t := s.gran
	if t == noGran {
		t = -s.speexAhead
	}
	for i := range s.pending {
		p := &s.pending[i]
		p.PTS, p.DTS = rd.scale(s, t), rd.scale(s, t)
		d := s.packetSamples(p.Data)
		if d < 0 {
			d = 0
		}
		p.Duration = rd.length(s, d)
		p.Key = s.isKey(p.Data)
		t += d
	}
	s.gran = t
	rd.queue = append(rd.queue, s.pending...)
	s.dropPending()
}

func (rd *Reader) flushPending() {
	for _, s := range rd.order {
		rd.flushStream(s)
		rd.account(s)
	}
}

// OpusPacketSamples returns the number of 48 kHz samples in an Opus
// packet (RFC 6716 section 3.1), or -1 if the packet is malformed.
func OpusPacketSamples(p []byte) int64 { return pktdur.Opus(p) }

// XiphLace joins packets with Xiph lacing (as in Matroska's CodecPrivate
// for Vorbis and Theora): a count byte, the sizes of all but the last
// packet in 255-runs, then the packets.
func XiphLace(pkts [][]byte) []byte {
	b := []byte{byte(len(pkts) - 1)}
	for _, p := range pkts[:len(pkts)-1] {
		n := len(p)
		for n >= 255 {
			b = append(b, 255)
			n -= 255
		}
		b = append(b, byte(n))
	}
	for _, p := range pkts {
		b = append(b, p...)
	}
	return b
}

// XiphUnlace splits a Xiph-laced block.
func XiphUnlace(b []byte) ([][]byte, error) {
	if len(b) < 1 {
		return nil, ErrFormat
	}
	n := int(b[0]) + 1
	b = b[1:]
	sizes := make([]int, n)
	total := 0
	for i := 0; i < n-1; i++ {
		for {
			if len(b) == 0 {
				return nil, ErrFormat
			}
			v := int(b[0])
			b = b[1:]
			// Bound each step by the bytes left so sizes[i] and
			// total cannot wrap int on 32-bit targets (#165).
			if v > len(b)-total-sizes[i] {
				return nil, ErrFormat
			}
			sizes[i] += v
			if v < 255 {
				break
			}
		}
		total += sizes[i]
	}
	if total > len(b) {
		return nil, ErrFormat
	}
	sizes[n-1] = len(b) - total
	out := make([][]byte, n)
	for i, s := range sizes {
		out[i] = b[:s]
		b = b[s:]
	}
	return out, nil
}
