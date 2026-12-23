package ogg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdur"
)

// Writer multiplexes tracks into an Ogg file. It implements media.Muxer
// for Opus, Vorbis, FLAC and Theora tracks.
//
// Packet timestamps must be in the track's granule units: 48 kHz samples
// for Opus (including pre-skip, so the first packet has PTS 0), the
// sample rate for Vorbis and FLAC, frames for Theora (Timescale is the
// frame rate numerator and Duration multiples of the denominator are not
// needed: PTS counts frames). Each packet's end time (PTS + Duration) is
// its granule position; Duration may be 0 for Opus, whose packets carry
// their length. A Theora granule position also records the last key
// frame, taken from the frame header (Packet.Key for packets that do not
// have one); a frame further from its key frame than the header's granule
// shift allows is an error.
type Writer struct {
	pw      *PageWriter
	streams []*wstream
	started bool
	closed  bool
	// Vendor is written in Opus and Vorbis comment headers.
	Vendor string
	// PageDuration bounds the time span of one page in granule units of
	// each track's rate, in seconds. Shorter pages seek more precisely
	// and stream with less delay. Zero, negative or NaN
	// means DefaultPageDuration.
	PageDuration float64
	// PageSize is the body size, in bytes, at which a page is flushed.
	// Zero or negative means DefaultPageSize; 1 gives a page per packet.
	PageSize int
}

// Defaults for Writer.PageDuration (in seconds) and Writer.PageSize (in
// bytes), used when the field is zero or negative.
const (
	DefaultPageDuration = 1.0
	DefaultPageSize     = 4096
)

func (w *Writer) pageSize() int {
	if w.PageSize <= 0 {
		return DefaultPageSize
	}
	return w.PageSize
}

func (w *Writer) pageDuration() float64 {
	if !(w.PageDuration > 0) { // NaN too
		return DefaultPageDuration
	}
	return w.PageDuration
}

type wstream struct {
	t        media.Track
	serial   uint32
	seq      uint32
	headers  [][]byte
	segs     []uint8
	data     []byte
	ends     []pktEnd // packets that end in segs
	pageGran int64    // granule of the first packet on the current page
	lastGran int64
	rate     int64
	nPkts    int
	vorbis   *pktdur.Vorbis
	short    bool  // the last packet in segs is cut short, so it is the end
	keyFrame int64 // Theora: number (from 1) of the last key frame; 0 before one
	// cont is true when the last page written ended mid-packet, so the
	// next page carries FlagContinued. It lives here, not in flush,
	// because the rest of a split packet may wait for a later flush.
	cont bool
}

type pktEnd struct {
	seg  int // index in segs of the packet's last lacing value
	gran int64
}

// NewWriter returns a Writer that writes to w.
func NewWriter(w io.Writer) *Writer {
	return &Writer{pw: NewPageWriter(w), Vendor: "radlib-go", PageDuration: DefaultPageDuration, PageSize: DefaultPageSize}
}

// AddTrack adds a track. For Opus, CodecPrivate may hold an OpusHead
// packet; otherwise one is built from Channels (1 or 2), SampleRate and
// CodecDelay (pre-skip, default 312). Vorbis and Theora need their three
// Xiph-laced headers and FLAC its "fLaC" header in CodecPrivate.
func (w *Writer) AddTrack(t media.Track) (int, error) {
	if w.started {
		return 0, errors.New("ogg: AddTrack after the first packet")
	}
	s := &wstream{t: t, serial: rand.Uint32(), lastGran: noGran}
	for _, o := range w.streams {
		if o.serial == s.serial {
			s.serial++
		}
	}
	switch t.Codec {
	case media.CodecOpus:
		head := t.CodecPrivate
		if len(head) < 19 || string(head[:8]) != "OpusHead" {
			if t.Channels < 1 || t.Channels > 2 {
				return 0, errors.New("ogg: Opus tracks with more than 2 channels need an OpusHead in CodecPrivate")
			}
			pre := t.CodecDelay
			if pre == 0 {
				pre = 312
			}
			rate := t.SampleRate
			if rate == 0 {
				rate = 48000
			}
			head = []byte("OpusHead")
			head = append(head, 1, byte(t.Channels))
			head = binary.LittleEndian.AppendUint16(head, uint16(pre))
			head = binary.LittleEndian.AppendUint32(head, uint32(rate))
			head = append(head, 0, 0, 0)
		}
		var tags []string
		if t.Name != "" {
			tags = append(tags, "TITLE="+t.Name)
		}
		if t.Language != "" {
			tags = append(tags, "LANGUAGE="+t.Language)
		}
		s.headers = [][]byte{head, commentHeader("OpusTags", w.Vendor, tags)}
		s.rate = 48000
	case media.CodecVorbis, media.CodecTheora:
		h, err := XiphUnlace(t.CodecPrivate)
		if err != nil || len(h) != 3 {
			return 0, fmt.Errorf("ogg: %s CodecPrivate must hold three Xiph-laced headers", t.Codec)
		}
		s.headers = h
		s.rate = int64(t.SampleRate)
		if t.Codec == media.CodecVorbis {
			s.vorbis = pktdur.NewVorbis(h[0], h[2])
		}
		if t.Codec == media.CodecTheora {
			s.rate = int64(t.FrameRate + 0.5)
		}
	case media.CodecFLAC:
		p := t.CodecPrivate
		if len(p) < 42 || string(p[:4]) != "fLaC" || p[4]&0x7f != 0 {
			return 0, errors.New("ogg: FLAC CodecPrivate must start with fLaC and STREAMINFO")
		}
		var blocks [][]byte
		for off := 4; off+4 <= len(p); {
			n := int(p[off+1])<<16 | int(p[off+2])<<8 | int(p[off+3])
			if off+4+n > len(p) {
				return 0, errors.New("ogg: truncated FLAC metadata")
			}
			blocks = append(blocks, p[off:off+4+n])
			off += 4 + n
		}
		first := []byte{0x7f, 'F', 'L', 'A', 'C', 1, 0}
		first = binary.BigEndian.AppendUint16(first, uint16(len(blocks)-1))
		first = append(first, "fLaC"...)
		first = append(first, blocks[0]...)
		s.headers = append([][]byte{first}, blocks[1:]...)
		s.rate = int64(t.SampleRate)
	default:
		return 0, fmt.Errorf("ogg: codec %q has no Ogg mapping here", t.Codec)
	}
	if s.rate <= 0 {
		s.rate = 48000
	}
	w.streams = append(w.streams, s)
	return len(w.streams), nil
}

func commentHeader(magic, vendor string, tags []string) []byte {
	b := []byte(magic)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(vendor)))
	b = append(b, vendor...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(tags)))
	for _, t := range tags {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(t)))
		b = append(b, t...)
	}
	if magic == "\x03vorbis" {
		b = append(b, 1)
	}
	return b
}

// start writes every stream's BOS page and then the other headers.
func (w *Writer) start() error {
	w.started = true
	for _, s := range w.streams {
		s.add(s.headers[0], 0)
		if err := w.flush(s, true, FlagBOS); err != nil {
			return err
		}
	}
	for _, s := range w.streams {
		for _, h := range s.headers[1:] {
			s.add(h, 0)
		}
		if err := w.flush(s, true, 0); err != nil {
			return err
		}
		s.nPkts = 0
	}
	return nil
}

func (s *wstream) add(p []byte, gran int64) {
	if len(s.ends) == 0 && len(s.segs) == 0 {
		s.pageGran = gran
	}
	n := len(p)
	for n >= 255 {
		s.segs = append(s.segs, 255)
		n -= 255
	}
	s.segs = append(s.segs, uint8(n))
	s.data = append(s.data, p...)
	s.ends = append(s.ends, pktEnd{seg: len(s.segs) - 1, gran: gran})
	s.nPkts++
}

// flush writes full pages of s; with all, it writes everything pending. A
// page that ends with a packet cut short waits for the next packet or Close:
// only on the last page, marked as the end, does its granule position say so.
func (w *Writer) flush(s *wstream, all bool, flags uint8) error {
	pageSize := w.pageSize()
	for len(s.segs) > 0 {
		full := len(s.segs) >= 255 || len(s.data) >= pageSize
		if !full && !all {
			return nil
		}
		nseg := len(s.segs)
		if nseg > 255 {
			nseg = 255
		}
		// Stop the page at the first packet end past PageSize so pages
		// stay near the target size.
		size := 0
		gran := int64(-1)
		ne := 0
		for i := 0; i < nseg; i++ {
			size += int(s.segs[i])
			if ne < len(s.ends) && s.ends[ne].seg == i {
				if gran = s.ends[ne].gran; gran == -1 {
					gran = -2 // -1 would say that no packet ends here
				}
				ne++
				if size >= pageSize {
					nseg = i + 1
					break
				}
			}
		}
		if nseg == len(s.segs) && s.short && !all {
			return nil
		}
		pg := &Page{Flags: flags, Granule: gran, Serial: s.serial, Sequence: s.seq, Segments: s.segs[:nseg], Data: s.data[:size]}
		if s.cont {
			pg.Flags |= FlagContinued
		}
		if !all || len(s.segs) > nseg {
			pg.Flags &^= FlagEOS
		}
		if err := w.pw.WritePage(pg); err != nil {
			return err
		}
		s.seq++
		s.cont = s.segs[nseg-1] == 255
		s.segs = append(s.segs[:0], s.segs[nseg:]...)
		s.data = append(s.data[:0], s.data[size:]...)
		s.ends = s.ends[ne:]
		for i := range s.ends {
			s.ends[i].seg -= nseg
		}
		if len(s.ends) > 0 {
			s.pageGran = s.ends[0].gran
		}
		flags &^= FlagBOS
	}
	return nil
}

// WritePacket adds a data packet.
func (w *Writer) WritePacket(p media.Packet) error {
	if w.closed {
		return errors.New("ogg: write after Close")
	}
	if p.Track < 1 || p.Track > len(w.streams) {
		return errors.New("ogg: unknown track")
	}
	if !w.started {
		if err := w.start(); err != nil {
			return err
		}
	}
	s := w.streams[p.Track-1]
	d := p.Duration
	if d == 0 && s.t.Codec == media.CodecOpus {
		d = OpusPacketSamples(p.Data)
		if d < 0 {
			return errors.New("ogg: malformed Opus packet")
		}
	}
	gran := p.PTS + d
	if s.t.Codec == media.CodecTheora {
		// granule = key frame number << shift | frames since it, with
		// frames numbered from 1 (Theora 3.2.1 and later), shift from
		// the identification header.
		shift := uint(0)
		if len(s.headers[0]) >= 42 {
			shift = uint(binary.BigEndian.Uint16(s.headers[0][40:])>>5) & 31
		}
		key := p.Key
		if len(p.Data) == 0 {
			key = false // a dropped frame repeats the previous one
		} else if p.Data[0]&0x80 == 0 {
			key = p.Data[0]&0x40 == 0 // the frame header says
		}
		if key {
			s.keyFrame = p.PTS + 1
		}
		since := p.PTS + 1 - s.keyFrame
		if since < 0 || since >= 1<<shift {
			return fmt.Errorf("ogg: Theora frame %d is %d frames after its key frame; the granule shift %d allows %d",
				p.PTS, since, shift, int64(1)<<shift-1)
		}
		gran = s.keyFrame<<shift | since
	}
	if gran < s.lastGran {
		gran = s.lastGran
	}
	s.lastGran = gran
	// Keep the leading partial page when its time span grows too long.
	if len(s.ends) > 0 && float64(gran-s.pageGran) > w.pageDuration()*float64(s.rate) {
		if err := w.flush(s, true, 0); err != nil {
			return err
		}
	}
	s.add(p.Data, gran)
	full := int64(0)
	switch {
	case s.t.Codec == media.CodecOpus:
		full = OpusPacketSamples(p.Data)
	case s.t.Codec == media.CodecFLAC:
		full = pktdur.FLAC(p.Data, 0)
	case s.vorbis != nil:
		full = s.vorbis.Next(p.Data)
	}
	s.short = p.Duration > 0 && p.Duration < full
	return w.flush(s, false, 0)
}

// Close writes the remaining pages, marking the end of every stream.
func (w *Writer) Close() error {
	if w.closed {
		return nil
	}
	if !w.started {
		if err := w.start(); err != nil {
			return err
		}
	}
	w.closed = true
	for _, s := range w.streams {
		if len(s.segs) == 0 {
			// Empty EOS page.
			if s.lastGran == noGran {
				s.lastGran = 0
			}
			if err := w.pw.WritePage(&Page{Flags: FlagEOS, Granule: s.lastGran, Serial: s.serial, Sequence: s.seq}); err != nil {
				return err
			}
			s.seq++
			continue
		}
		if err := w.flush(s, true, FlagEOS); err != nil {
			return err
		}
	}
	return nil
}
