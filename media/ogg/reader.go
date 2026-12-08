package ogg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"git.radon.win/radon/radlib-go/media"
)

// Reader demultiplexes an Ogg file. It implements media.Demuxer, and
// media.Seeker when created from an io.ReadSeeker.
//
// Tracks are found from the beginning-of-stream pages. Chained files
// (a new group of streams after the previous ones end, as written by
// internet radio) add tracks as they appear; Tracks returns the ones seen
// so far.
type Reader struct {
	rs     io.ReadSeeker
	pr     *PageReader
	size   int64
	tracks []media.Track
	st     map[uint32]*stream
	order  []*stream
	queue  []media.Packet
	eof    bool
	// MaxPacket bounds the size of one packet (default 16 MiB).
	MaxPacket int
}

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
	gran      int64 // granule at the end of the last page; -1 before the first audio page
	pending   []media.Packet
	rate      int64 // granule units per second
	preSkip   int64
	theora    uint // Theora granule shift; 0 for other codecs
	vorbisBS  [2]int64
	vorbisMd  []bool // mode block flags
	vorbisPrv int64  // previous block size, 0 at start
	flacBlock int64  // fixed block size from STREAMINFO (if min == max)
	ended     bool
	resume    bool // after a seek: drop complete packets on the first page
}

// NewReader reads the stream headers of r and returns a Reader. If r is
// an io.ReadSeeker, Seek and duration discovery are available.
func NewReader(r io.Reader) (*Reader, error) {
	rd := &Reader{st: map[uint32]*stream{}, MaxPacket: 16 << 20}
	if rs, ok := r.(io.ReadSeeker); ok {
		start, err := rs.Seek(0, io.SeekCurrent)
		if err == nil {
			rd.rs = rs
			if end, err := rs.Seek(0, io.SeekEnd); err == nil {
				rd.size = end
			}
			if _, err := rs.Seek(start, io.SeekStart); err != nil {
				return nil, err
			}
		}
	}
	rd.pr = NewPageReader(r)
	// Read until every stream that has started has its headers.
	for {
		if len(rd.order) > 0 && rd.allReady() {
			break
		}
		if err := rd.readPage(); err != nil {
			if err == io.EOF {
				if len(rd.order) == 0 {
					return nil, errors.New("ogg: no streams")
				}
				break
			}
			return nil, err
		}
	}
	if rd.rs != nil {
		rd.findDurations()
	}
	return rd, nil
}

func (rd *Reader) allReady() bool {
	for _, s := range rd.order {
		if !s.ready {
			return false
		}
	}
	return true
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
	s := rd.st[pg.Serial]
	if s == nil {
		if pg.Flags&FlagBOS == 0 {
			return nil // stray page of an unknown stream
		}
		s = &stream{serial: pg.Serial, gran: -1}
		rd.st[pg.Serial] = s
		rd.order = append(rd.order, s)
	}
	if s.codec == "skip" {
		if pg.Flags&FlagEOS != 0 {
			delete(rd.st, pg.Serial)
		}
		return nil
	}
	parts, lastComplete := pg.Packets()
	if s.resume {
		s.resume = false
		s.partial = nil
		s.skipCont = false
		if !lastComplete {
			s.partial = append([]byte(nil), parts[len(parts)-1]...)
		}
		if pg.Granule != -1 {
			s.gran = pg.Granule
		}
		return nil
	}
	cont := pg.Flags&FlagContinued != 0
	var done [][]byte
	for i, part := range parts {
		var pkt []byte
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
			s.partial = nil
		} else {
			if s.partial != nil {
				// Packet was left unfinished but this page does not continue it.
				s.partial = nil
			}
			s.skipCont = false
			pkt = part
		}
		if len(pkt) > rd.MaxPacket {
			return fmt.Errorf("ogg: packet larger than %d bytes", rd.MaxPacket)
		}
		if i == len(parts)-1 && !lastComplete {
			s.partial = append([]byte(nil), pkt...)
			continue
		}
		done = append(done, append([]byte(nil), pkt...))
	}
	for _, pkt := range done {
		if !s.ready {
			if err := rd.header(s, pkt); err != nil {
				return err
			}
			continue
		}
		s.pending = append(s.pending, media.Packet{Track: s.id, Data: pkt, Pos: pg.Pos})
	}
	if s.ready && pg.Granule != -1 && len(s.pending) > 0 {
		rd.timePage(s, pg)
	}
	if pg.Flags&FlagEOS != 0 {
		s.ended = true
		rd.flushStream(s)
		delete(rd.st, pg.Serial) // a chained file may reuse the serial
	}
	return nil
}

// header handles one header packet of a stream.
func (rd *Reader) header(s *stream, pkt []byte) error {
	if len(s.headers) == 0 {
		if err := rd.identify(s, pkt); err != nil {
			return err
		}
	}
	s.headers = append(s.headers, pkt)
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
		bs := p[28]
		s.vorbisBS = [2]int64{1 << (bs & 15), 1 << (bs >> 4)}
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
		s.nheaders = 3
	default:
		// Unknown or metadata stream (Skeleton, Speex, ...): ignore it.
		s.codec = "skip"
		s.ready = true
		return nil
	}
	s.codec = t.Codec
	s.id = t.ID
	rd.tracks = append(rd.tracks, t)
	return nil
}

func (rd *Reader) finishHeaders(s *stream) {
	s.ready = true
	t := rd.track(s)
	switch s.codec {
	case media.CodecOpus:
		t.CodecPrivate = s.headers[0]
		parseOpusTags(t, s.headers[1])
	case media.CodecVorbis, media.CodecTheora:
		t.CodecPrivate = XiphLace(s.headers)
		if s.codec == media.CodecVorbis {
			s.vorbisMd = vorbisModes(s.headers[2], t.Channels)
		}
	case media.CodecFLAC:
		var b []byte
		b = append(b, s.headers[0][9:]...)
		for _, h := range s.headers[1:] {
			b = append(b, h...)
		}
		t.CodecPrivate = b
	}
	s.headers = nil
}

func (rd *Reader) track(s *stream) *media.Track {
	for i := range rd.tracks {
		if rd.tracks[i].ID == s.id {
			return &rd.tracks[i]
		}
	}
	return &media.Track{}
}

// parseOpusTags reads the language and title from the comment header.
func parseOpusTags(t *media.Track, p []byte) {
	for _, kv := range vorbisComments(p, "OpusTags") {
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
	if vl < 0 || 4+vl+4 > len(p) {
		return nil
	}
	p = p[4+vl:]
	n := int(binary.LittleEndian.Uint32(p))
	p = p[4:]
	var out []string
	for i := 0; i < n && len(p) >= 4; i++ {
		l := int(binary.LittleEndian.Uint32(p))
		if l < 0 || 4+l > len(p) {
			break
		}
		out = append(out, string(p[4:4+l]))
		p = p[4+l:]
	}
	return out
}

// Comments returns the Vorbis comments (KEY=value) of an Opus or Vorbis
// track, parsed from its comment header. It is only available for tracks
// whose headers were read by this Reader.
func Comments(t media.Track, commentHeader []byte) []string {
	switch t.Codec {
	case media.CodecOpus:
		return vorbisComments(commentHeader, "OpusTags")
	case media.CodecVorbis:
		return vorbisComments(commentHeader, "\x03vorbis")
	}
	return nil
}

// packetSamples returns a packet's duration in granule units, or -1.
func (s *stream) packetSamples(p []byte) int64 {
	switch s.codec {
	case media.CodecOpus:
		return OpusPacketSamples(p)
	case media.CodecVorbis:
		if len(p) == 0 || p[0]&1 != 0 || len(s.vorbisMd) == 0 {
			return -1
		}
		nm := len(s.vorbisMd)
		bits := 0
		for (1 << bits) < nm {
			bits++
		}
		mode := int(p[0]>>1) & (1<<bits - 1)
		if mode >= nm {
			return -1
		}
		cur := s.vorbisBS[0]
		if s.vorbisMd[mode] {
			cur = s.vorbisBS[1]
		}
		prev := s.vorbisPrv
		s.vorbisPrv = cur
		if prev == 0 {
			return 0
		}
		return prev/4 + cur/4
	case media.CodecFLAC:
		return flacFrameSamples(p, s.flacBlock)
	case media.CodecTheora:
		return 1
	}
	return -1
}

// timePage assigns timestamps to the packets that ended on page pg,
// working back from its granule position.
func (rd *Reader) timePage(s *stream, pg *Page) {
	end := pg.Granule
	if s.theora > 0 || s.codec == media.CodecTheora {
		// Theora: granule = keyframe index << shift | frames since.
		end = end>>s.theora + end&(1<<s.theora-1) // frames up to the end of this page
	}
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
	if s.gran >= 0 {
		start = s.gran // the previous page's granule is authoritative
	} else if start < 0 && s.codec != media.CodecOpus {
		start = 0
	}
	t := start
	for i := range s.pending {
		p := &s.pending[i]
		p.PTS, p.DTS = rd.scale(s, t), rd.scale(s, t)
		d := durs[i]
		if pg.Flags&FlagEOS != 0 && i == len(s.pending)-1 && t+d > end && known {
			d = end - t // trimmed final packet
			if d < 0 {
				d = 0
			}
		}
		p.Duration = rd.scale(s, d)
		p.Key = s.codec != media.CodecTheora || (len(p.Data) > 0 && p.Data[0]&0x40 == 0)
		t += durs[i]
	}
	s.gran = end
	rd.queue = append(rd.queue, s.pending...)
	s.pending = s.pending[:0]
}

// scale converts granule units to the track's timescale.
func (rd *Reader) scale(s *stream, v int64) int64 {
	if s.codec == media.CodecTheora {
		return v * s.flacBlock // flacBlock holds the frame-rate denominator
	}
	return v
}

func (rd *Reader) flushStream(s *stream) {
	if len(s.pending) == 0 {
		return
	}
	t := s.gran
	if t < 0 {
		t = 0
	}
	for i := range s.pending {
		p := &s.pending[i]
		p.PTS, p.DTS = rd.scale(s, t), rd.scale(s, t)
		d := s.packetSamples(p.Data)
		if d < 0 {
			d = 0
		}
		p.Duration = rd.scale(s, d)
		p.Key = true
		t += d
	}
	s.gran = t
	rd.queue = append(rd.queue, s.pending...)
	s.pending = s.pending[:0]
}

func (rd *Reader) flushPending() {
	for _, s := range rd.order {
		rd.flushStream(s)
	}
}

// OpusPacketSamples returns the number of 48 kHz samples in an Opus
// packet (RFC 6716 section 3), or -1 if the packet is malformed.
func OpusPacketSamples(p []byte) int64 {
	if len(p) == 0 {
		return -1
	}
	toc := p[0]
	var fs int64 // samples per frame at 48 kHz
	cfg := toc >> 3
	switch {
	case cfg < 12: // SILK: 10, 20, 40, 60 ms
		fs = []int64{480, 960, 1920, 2880}[cfg&3]
	case cfg < 16: // hybrid: 10, 20 ms
		fs = []int64{480, 960}[cfg&1]
	default: // CELT: 2.5, 5, 10, 20 ms
		fs = []int64{120, 240, 480, 960}[cfg&3]
	}
	var n int64
	switch toc & 3 {
	case 0:
		n = 1
	case 1, 2:
		n = 2
	case 3:
		if len(p) < 2 {
			return -1
		}
		n = int64(p[1] & 63)
		if n == 0 {
			return -1
		}
	}
	if n*fs > 5760 {
		return -1
	}
	return n * fs
}

func flacFrameSamples(p []byte, fixed int64) int64 {
	if len(p) < 5 || p[0] != 0xff || p[1]&0xfe != 0xf8 {
		return -1
	}
	bs := p[2] >> 4
	// Skip the UTF-8-like coded number to reach optional block size bytes.
	i := 4
	c := p[4]
	for c&0x80 != 0 && i < 10 {
		c <<= 1
		i++
	}
	if p[4]&0x80 == 0 {
		i = 4
	}
	i++
	switch {
	case bs == 1:
		return 192
	case bs >= 2 && bs <= 5:
		return 576 << (bs - 2)
	case bs == 6:
		if i < len(p) {
			return int64(p[i]) + 1
		}
	case bs == 7:
		if i+1 < len(p) {
			return int64(binary.BigEndian.Uint16(p[i:])) + 1
		}
	case bs >= 8:
		return 256 << (bs - 8)
	}
	if fixed > 0 {
		return fixed
	}
	return -1
}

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

// vorbisModes returns the block flag of each mode in a Vorbis setup
// header. Like most demuxers it reads the mode table backwards from the
// framing bit instead of parsing the codebooks.
func vorbisModes(setup []byte, _ int) []bool {
	n := len(setup)
	if n < 8 || setup[0] != 5 {
		return nil
	}
	rev := make([]byte, n)
	for i := range setup {
		rev[i] = setup[n-1-i]
	}
	pos, total := 0, n*8
	get := func(k int) int {
		v := 0
		for i := 0; i < k; i++ {
			if pos >= total {
				return v << (k - i)
			}
			v = v<<1 | int(rev[pos>>3]>>(7-pos&7))&1
			pos++
		}
		return v
	}
	framing := -1
	for total-pos > 97 {
		if get(1) == 1 {
			framing = pos
			break
		}
	}
	if framing < 0 {
		return nil
	}
	count, gotHeader := 0, false
	for total-pos >= 97 {
		if get(8) > 63 || get(16) != 0 || get(16) != 0 {
			break
		}
		get(1)
		count++
		if count > 64 {
			break
		}
		save := pos
		if get(6)+1 == count {
			gotHeader = true
		}
		pos = save
	}
	if !gotHeader || count > 64 {
		return nil
	}
	modes := make([]bool, count)
	pos = framing
	for i := count - 1; i >= 0; i-- {
		pos += 40
		modes[i] = get(1) == 1
	}
	return modes
}
