// Package mpegvideo divides a stream of MPEG-1 or MPEG-2 video, as PES
// packets carry it, into its pictures and gives each its time.
package mpegvideo

import (
	"bytes"
	"slices"

	"git.radon.win/radon/radgo/radlib/media"
)

// Picture is one frame: both fields, if they are coded apart, with the
// headers that come before them.
type Picture struct {
	Data     []byte
	PTS, DTS int64 // in units of 90 kHz
	Pos      int64 // where the piece that it begins in lies
	Key      bool  // it needs no other picture

	ref     bool // an I or P picture, shown after the B pictures that follow
	stamped bool
	length  int64 // how long a picture is shown
}

type stamp struct {
	at       int // of the piece in buf
	pts, dts int64
}

type mark struct {
	at  int
	pos int64
}

// Splitter cuts the stream. Pictures come in the order in which they are
// decoded. The zero value is ready.
type Splitter struct {
	// MaxPicture bounds the bytes of one picture; 0 is no bound.
	MaxPicture int
	// Next is the time of the next picture that has none; set it to where
	// the stream begins.
	Next int64

	buf     []byte
	scan    int // where the search for start codes goes on
	started bool
	count   int // pictures in buf
	fields  bool
	at      int // of the picture's start code in buf
	stamps  []stamp
	marks   []mark

	frame     int64 // a frame's time in units of 90 kHz; 0 is not yet known
	wholeSeq  bool  // progressive_sequence
	aspect    int   // aspect_ratio_information
	held      []Picture
	track     Info
	heldBytes int
}

// Info is what the sequence headers of a stream say.
type Info struct {
	Width, Height int
	// DisplayWidth is the width to show the picture at, or 0 when the
	// samples are square.
	DisplayWidth int
	FrameRate    float64
	MPEG2        bool
}

// Info returns what has been seen so far.
func (s *Splitter) Info() Info {
	i := s.track
	i.DisplayWidth = display(i, s.aspect)
	return i
}

// Apply fills in a track from what has been seen.
func (i Info) Apply(t *media.Track) {
	if t.Width == 0 && i.Width > 0 {
		t.Width, t.Height, t.FrameRate = i.Width, i.Height, i.FrameRate
		if i.DisplayWidth > 0 && i.DisplayWidth != i.Width {
			t.DisplayWidth, t.DisplayHeight = i.DisplayWidth, i.Height
		}
	}
}

// Reset forgets what is half there, as after a jump in the stream.
func (s *Splitter) Reset() {
	s.buf, s.scan, s.started, s.count, s.fields = s.buf[:0], 0, false, 0, false
	s.stamps, s.marks, s.held, s.heldBytes = s.stamps[:0], s.marks[:0], s.held[:0], 0
}

// Clone returns a copy that shares nothing that changes.
func (s *Splitter) Clone() *Splitter {
	c := *s
	c.buf = bytes.Clone(s.buf)
	c.stamps, c.marks, c.held = slices.Clone(s.stamps), slices.Clone(s.marks), slices.Clone(s.held)
	return &c
}

// Push takes the next piece, which lies at pos. When timed, pts and dts are
// the times of the first picture that begins in it. It returns false when a
// picture passed MaxPicture; what was gathered is dropped.
func (s *Splitter) Push(data []byte, pos, pts, dts int64, timed bool, emit func(Picture)) bool {
	if len(s.marks) >= 1<<12 { // many small pieces of one large picture
		s.marks = slices.Delete(s.marks, 1, len(s.marks)/2)
	}
	s.marks = append(s.marks, mark{len(s.buf), pos})
	if timed {
		if len(s.stamps) >= 64 {
			s.stamps = slices.Delete(s.stamps, 0, 32)
		}
		s.stamps = append(s.stamps, stamp{len(s.buf), pts, dts})
	}
	s.buf = append(s.buf, data...)
	head := 0 // where the next picture begins in buf
	for {
		i := bytes.Index(s.buf[s.scan:], []byte{0, 0, 1})
		if i < 0 {
			s.scan = max(s.scan, len(s.buf)-2)
			break
		}
		i += s.scan
		// What has to be there to read the header at i.
		need := 4
		if i+3 < len(s.buf) {
			switch s.buf[i+3] {
			case 0x00:
				need = 6
			case 0xb3:
				need = 8
			case 0xb5:
				need = 9
			}
		}
		if i+need > len(s.buf) {
			s.scan = i
			break
		}
		s.scan = i + 3
		c := s.buf[i+3]
		if !s.started {
			if c != 0xb3 && c != 0xb8 && c != 0x00 {
				continue
			}
			s.started, head = true, i
		}
		switch {
		case c == 0x00:
			if s.count > 0 && !s.fields {
				s.cut(head, i, emit)
				head = i
			}
			if s.count == 0 {
				s.at = i
			}
			s.count, s.fields = s.count+1, false
		case c == 0xb3 || c == 0xb8:
			if s.count > 0 && !s.fields {
				s.cut(head, i, emit)
				head = i
			}
			if c == 0xb3 {
				s.sequence(s.buf[i+4:])
			}
		case c == 0xb5 && s.buf[i+4]>>4 == 1:
			s.track.MPEG2 = true
			s.wholeSeq = s.buf[i+5]&0x08 != 0
		case c == 0xb5 && s.buf[i+4]>>4 == 8:
			// A structure other than 3 is one field of a frame.
			if s.buf[i+6]&3 != 3 && s.count == 1 {
				s.fields = true
			}
		}
	}
	// Drop what has been emitted, and what came before the first picture.
	if !s.started {
		head = s.scan
	}
	s.drop(head)
	if s.MaxPicture > 0 && len(s.buf) > s.MaxPicture {
		s.Reset()
		return false
	}
	return true
}

func (s *Splitter) drop(n int) {
	if n <= 0 {
		return
	}
	s.buf = s.buf[:copy(s.buf, s.buf[n:])]
	s.scan, s.at = max(s.scan-n, 0), max(s.at-n, 0)
	for len(s.marks) > 1 && s.marks[1].at <= n {
		s.marks = slices.Delete(s.marks, 0, 1)
	}
	for i := range s.marks {
		s.marks[i].at = max(s.marks[i].at-n, 0)
	}
	for i := range s.stamps {
		s.stamps[i].at -= n
	}
}

// sequence reads a sequence header, from after its start code.
func (s *Splitter) sequence(b []byte) {
	w, h := int(b[0])<<4|int(b[1])>>4, int(b[1]&15)<<8|int(b[2])
	rates := [...][2]int64{{24000, 1001}, {24, 1}, {25, 1}, {30000, 1001}, {30, 1}, {50, 1}, {60000, 1001}, {60, 1}}
	if r := int(b[3]&15) - 1; r >= 0 && r < len(rates) {
		s.frame = (90000*rates[r][1] + rates[r][0]/2) / rates[r][0]
		s.track.FrameRate = float64(rates[r][0]) / float64(rates[r][1])
	}
	s.track.Width, s.track.Height = w, h
	s.aspect = int(b[3] >> 4)
}

// display returns the width to show a picture at, from the aspect code.
func display(i Info, code int) int {
	if i.MPEG2 { // the shape of the whole picture
		shapes := map[int][2]int{2: {4, 3}, 3: {16, 9}, 4: {221, 100}}
		if a, ok := shapes[code]; ok {
			return (i.Height*a[0] + a[1]/2) / a[1]
		}
		return 0
	}
	// MPEG-1: the height of a sample for its width.
	pel := [...]int{2: 6735, 7031, 7615, 8055, 8437, 8935, 9157, 9815, 10255, 10695, 10950, 11575, 12015}
	if code >= 2 && code < len(pel) {
		return (i.Width*10000 + pel[code]/2) / pel[code]
	}
	return 0
}

// cut makes a picture of buf[from:to].
func (s *Splitter) cut(from, to int, emit func(Picture)) {
	data := s.buf[from:to]
	p := Picture{Data: bytes.Clone(data), length: s.frame}
	if p.length == 0 {
		p.length = 3003
	}
	for _, m := range s.marks {
		if m.at > from {
			break
		}
		p.Pos = m.pos
	}
	// The stamp of the last piece that begins at or before the picture's
	// start code.
	n := 0
	for n < len(s.stamps) && s.stamps[n].at <= s.at {
		n++
	}
	if n > 0 {
		p.PTS, p.DTS, p.stamped = s.stamps[n-1].pts, s.stamps[n-1].dts, true
		s.stamps = slices.Delete(s.stamps, 0, n)
	}
	at := s.at - from
	kind := 0
	if at+5 < len(data) {
		kind = int(data[at+5] >> 3 & 7)
	}
	p.Key, p.ref = kind == 1, kind == 1 || kind == 2
	// A picture that repeats a field is shown longer.
	if i := bytes.Index(data[at:], []byte{0, 0, 1, 0xb5}); i >= 0 {
		if e := data[at+i:]; len(e) > 8 && e[4]>>4 == 8 && e[7]&0x02 != 0 {
			switch {
			case !s.wholeSeq:
				p.length += p.length / 2
			case e[7]&0x80 != 0:
				p.length *= 3
			default:
				p.length *= 2
			}
		}
	}
	s.count, s.fields = 0, false
	s.time(p, emit)
}

// time gives a picture without stamps the time after the one before, and
// shows a reference picture when the next one is decoded.
func (s *Splitter) time(p Picture, emit func(Picture)) {
	if !p.stamped {
		p.DTS = s.Next
		p.PTS = p.DTS
	}
	s.Next = p.DTS + p.length
	if p.ref || len(s.held) >= 32 || s.heldBytes > 8<<20 {
		s.release(p.DTS, emit)
	}
	if p.ref && !p.stamped || len(s.held) > 0 {
		s.held = append(s.held, p)
		s.heldBytes += len(p.Data)
		return
	}
	emit(p)
}

// release emits the pictures that wait; next is when the reference picture
// after the first of them is decoded.
func (s *Splitter) release(next int64, emit func(Picture)) {
	if len(s.held) > 0 && !s.held[0].stamped {
		s.held[0].PTS = next
	}
	for _, p := range s.held {
		emit(p)
	}
	s.held, s.heldBytes = s.held[:0], 0
}

// Flush emits what is left at the end of the stream.
func (s *Splitter) Flush(emit func(Picture)) {
	if s.count > 0 {
		s.cut(0, len(s.buf), emit)
	}
	s.release(s.Next, emit)
	next := s.Next
	s.Reset()
	s.Next = next
}
