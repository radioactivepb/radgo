package subtitle

// Where closed captions are: in the user data of MPEG-2 pictures, in the SEI
// messages of H.264 and H.265 pictures (ATSC A/53 Part 4, SCTE 128), in the
// headers of a DVD's groups of pictures, and in the caption tracks of MP4 and
// QuickTime files.

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// CaptionChannel names one of the captions that a picture track carries: CC1
// to CC4 of CEA-608, or a service of CEA-708, which CaptionService makes.
// Most broadcasts in North America have CC1 and service 1 with the same
// words.
//
// Experimental: new in 1.5.
type CaptionChannel uint8

// The channels of CEA-608.
//
// Experimental: new in 1.5.
const (
	CC1 CaptionChannel = iota + 1
	CC2
	CC3
	CC4
)

// CaptionService returns the channel of a CEA-708 service, 1 to 63.
//
// Experimental: new in 1.5.
func CaptionService(n int) CaptionChannel { return CC4 + CaptionChannel(min(max(n, 1), 63)) }

// String returns "CC1" to "CC4" or "Service 1" and so on.
func (c CaptionChannel) String() string {
	switch {
	case c == 0:
		return "none"
	case c <= CC4:
		return "CC" + strconv.Itoa(int(c))
	}
	return "Service " + strconv.Itoa(int(c-CC4))
}

const (
	// maxTriples bounds the caption bytes that are read of one packet.
	maxTriples = 2048
	// maxWaiting bounds the byte pairs that wait for those of pictures
	// shown before them.
	maxWaiting = 512
	// reorder is more than a picture is ever decoded before it is shown:
	// 16 pictures at 24 a second. Matroska does not say when pictures are
	// decoded, so this is what the captions of a picture wait for.
	reorder = 700 * time.Millisecond
	// maxSEI is the longest SEI unit that is searched.
	maxSEI = 64 << 10
	// A pause this long after characters means that no space will come to
	// say that a word is over.
	wordPause = 500 * time.Millisecond
	// fieldTime is how long the bytes of one field are apart where they
	// come in a bunch, as on a DVD.
	frameTime = 1001 * time.Second / 30000
)

// triple is one caption byte pair: kind 0 and 1 are CEA-608's two fields, 3
// begins a DTVCC packet of CEA-708 and 2 goes on with it.
type triple struct {
	at     time.Duration
	kind   byte
	b1, b2 byte
}

// captionSource says how the packets of a track carry captions.
type captionSource uint8

const (
	fromMPEG captionSource = iota + 1
	fromAVC
	fromHEVC
	from608 // an MP4 c608 track
	from708 // an MP4 c708 track
)

// CaptionDecoder reads closed captions, CEA-608 and CEA-708, from the packets
// of a picture track or of a caption track.
//
//	d, err := subtitle.NewCaptionDecoder(video)
//	...
//	for _, p := range packets { // of the video, in the file's order
//		screens, err := d.Decode(p)
//		for _, s := range screens {
//			if s.Channel == subtitle.CC1 {
//				show(s.Start, s.Cues)
//			}
//		}
//	}
//	screens := d.Flush()
//
// Captions that are typed on the screen word by word (roll-up and paint-on)
// give a TextScreen for every word.
//
// Experimental: new in 1.5.
type CaptionDecoder struct {
	source     captionSource
	timescale  int64
	lengthSize int // of the NAL units of H.264 and H.265
	wide       bool

	waiting []triple // by time
	last    time.Duration
	latest  time.Duration // the latest time that a packet was shown
	begun   bool

	fields   [2]field608
	dtv      dtvcc
	services [64]*service708

	shown    map[CaptionChannel][]Cue
	seen     []CaptionChannel
	unescape []byte
}

// NewCaptionDecoder returns a CaptionDecoder for a track of video in codec
// "mpeg1", "mpeg2", "h264" or "h265", or for a caption track of codec
// "eia_608" or "eia_708". For other codecs the error matches
// media.ErrUnsupported.
//
// A video track may have no captions; then Decode never gives a TextScreen.
//
// Experimental: new in 1.5.
func NewCaptionDecoder(t media.Track) (*CaptionDecoder, error) {
	if t.Timescale <= 0 {
		return nil, fmt.Errorf("%w: track without a time base", ErrFormat)
	}
	d := &CaptionDecoder{timescale: t.Timescale, wide: true}
	switch t.Codec {
	case media.CodecMPEG1, media.CodecMPEG2:
		d.source = fromMPEG
	case media.CodecH264:
		d.source, d.lengthSize = fromAVC, lengthSize(t.CodecPrivate, 4)
	case media.CodecH265:
		d.source, d.lengthSize = fromHEVC, lengthSize(t.CodecPrivate, 21)
	case media.CodecCEA608:
		d.source = from608
	case media.CodecCEA708:
		d.source = from708
	default:
		return nil, fmt.Errorf("subtitle: captions in codec %q: %w", t.Codec, media.ErrUnsupported)
	}
	w, h := t.DisplayWidth, t.DisplayHeight
	if w == 0 || h == 0 {
		w, h = t.Width, t.Height
	}
	if w > 0 && h > 0 {
		d.wide = int64(w)*2 > int64(h)*3
	}
	d.Reset()
	return d, nil
}

// lengthSize reads how many bytes the lengths of NAL units have from an avcC
// or hvcC record, where it is at.
func lengthSize(record []byte, at int) int {
	if len(record) > at && record[0] == 1 {
		return int(record[at]&3) + 1
	}
	return 4
}

// Reset forgets what was taken from earlier packets. Call it after a seek.
func (d *CaptionDecoder) Reset() {
	d.waiting, d.begun = d.waiting[:0], false
	d.fields = [2]field608{}
	for i := range d.fields {
		for k := range d.fields[i].chans {
			d.fields[i].chans[k].pen = pen608(0, 0)
		}
	}
	d.dtv = dtvcc{}
	d.services = [64]*service708{}
	d.shown = map[CaptionChannel][]Cue{}
}

// Channels returns the channels that have shown something, in the order in
// which they first did.
func (d *CaptionDecoder) Channels() []CaptionChannel { return d.seen }

// Decode takes the next packet of the track, in the order of the file, and
// returns the screens that are now complete. Pictures come in the order in
// which they are decoded and their captions belong to the order in which they
// are shown, so a screen comes with a packet that is shown most of a second
// after the one that made it; Flush gives those that still wait. A packet far
// from the one before is taken for a seek.
//
// Experimental: new in 1.5.
func (d *CaptionDecoder) Decode(p media.Packet) ([]TextScreen, error) {
	pts, dts := media.ToDuration(p.PTS, d.timescale), media.ToDuration(p.DTS, d.timescale)
	video := d.source == fromMPEG || d.source == fromAVC || d.source == fromHEVC
	// A caption track may have nothing to say for a long time, a picture
	// track may not.
	if d.begun && (dts < d.last-time.Second || video && dts > d.last+5*time.Second) {
		d.Reset()
	}
	if !d.begun {
		d.latest = pts
	}
	d.begun, d.last, d.latest = true, dts, max(d.latest, pts)

	var triples []triple
	var err error
	switch d.source {
	case fromMPEG:
		triples = mpegCaptions(triples, p.Data, pts)
	case fromAVC, fromHEVC:
		triples = d.seiCaptions(triples, p.Data, pts)
	case from608:
		triples, err = track608(triples, p.Data, pts)
	case from708:
		triples, err = track708(triples, p.Data, pts)
	}
	for _, t := range triples {
		// Behind those of the same time, which keeps their order.
		i := len(d.waiting)
		if i > 0 && d.waiting[i-1].at > t.at {
			i = sort.Search(i, func(i int) bool { return d.waiting[i].at > t.at })
		}
		d.waiting = slices.Insert(d.waiting, i, t)
	}
	// What is this far behind can have nothing come in front of it any
	// more. A caption track's samples are in order.
	until := d.latest - reorder
	if !video {
		until = pts + time.Hour
	}
	out := d.run(nil, until)
	// A word that no space ends is told after a pause, which the pictures
	// without captions make too.
	if video {
		out = d.settle(out, until)
	} else {
		out = d.settle(out, pts)
	}
	return out, err
}

// Flush returns the screens of what still waits, at the end of the track.
//
// Experimental: new in 1.5.
func (d *CaptionDecoder) Flush() []TextScreen {
	const end = time.Duration(1<<63 - 1)
	out := d.run(nil, end)
	return d.settle(out, end)
}

// run decodes the byte pairs that are due up to a time.
func (d *CaptionDecoder) run(out []TextScreen, until time.Duration) []TextScreen {
	n := 0
	for ; n < len(d.waiting); n++ {
		t := d.waiting[n]
		// A channel gives one screen for a time, after the last pair of
		// it: packets could ask for one at every pair, and a screen of
		// CEA-708 takes far longer to make than the pair that asks.
		if n == 0 || t.at != d.waiting[n-1].at {
			if n > 0 {
				out = d.emit(out, d.waiting[n-1].at)
			}
			if t.at > until && len(d.waiting)-n <= maxWaiting {
				break
			}
			out = d.settle(out, t.at)
		}
		switch t.kind {
		case 0, 1:
			d.fields[t.kind].push(t.b1, t.b2, t.at)
		case 3:
			d.dtv.start(t.b1, t.b2)
		case 2:
			d.dtv.add(t.b1, t.b2)
		}
		if t.kind >= 2 {
			d.service(t.at)
		}
		d.words()
	}
	if n > 0 && n == len(d.waiting) {
		out = d.emit(out, d.waiting[n-1].at)
	}
	d.waiting = d.waiting[:copy(d.waiting, d.waiting[n:])]
	return out
}

// service runs the DTVCC packet under way, if it is complete.
func (d *CaptionDecoder) service(at time.Duration) {
	d.dtv.done(func(n int, block []byte) {
		s := d.services[n]
		if s == nil {
			s = &service708{}
			d.services[n] = s
		}
		s.run(block, at)
	})
}

// words marks the channels in which a space has ended a word, which is told
// with the screen of this time even if more characters follow in it.
func (d *CaptionDecoder) words() {
	for f := range d.fields {
		for k := range d.fields[f].chans {
			c := &d.fields[f].chans[k]
			c.now = c.now || c.pending && c.space
		}
	}
	for _, s := range d.services {
		if s != nil {
			s.now = s.now || s.pending && s.space
		}
	}
}

// emit gives the screens of the channels whose changes are to be told.
func (d *CaptionDecoder) emit(out []TextScreen, at time.Duration) []TextScreen {
	for f := range d.fields {
		for k := range d.fields[f].chans {
			c := &d.fields[f].chans[k]
			if !c.now {
				continue
			}
			c.now, c.pending = false, false
			out = d.add(out, CC1+CaptionChannel(f*2+k), at, c.cues(at))
		}
	}
	for n, s := range d.services {
		if s == nil || !s.now {
			continue
		}
		s.now, s.pending = false, false
		out = d.add(out, CaptionService(n), at, s.cues(at, d.wide))
	}
	return out
}

// settle gives the screens whose last word has not been told, when nothing was
// added to it for a while before now.
func (d *CaptionDecoder) settle(out []TextScreen, now time.Duration) []TextScreen {
	for f := range d.fields {
		for k := range d.fields[f].chans {
			c := &d.fields[f].chans[k]
			if c.pending && now-c.wrote >= wordPause {
				c.pending = false
				out = d.add(out, CC1+CaptionChannel(f*2+k), c.wrote, c.cues(c.wrote))
			}
		}
	}
	for n, s := range d.services {
		if s != nil && s.pending && now-s.wrote >= wordPause {
			s.pending = false
			out = d.add(out, CaptionService(n), s.wrote, s.cues(s.wrote, d.wide))
		}
	}
	return out
}

// add appends a screen of a channel, if it looks unlike the one before.
func (d *CaptionDecoder) add(out []TextScreen, ch CaptionChannel, at time.Duration, cues []Cue) []TextScreen {
	if sameCues(d.shown[ch], cues) {
		return out
	}
	d.shown[ch] = cues
	if len(cues) > 0 && !slices.Contains(d.seen, ch) {
		d.seen = append(d.seen, ch)
	}
	if len(out) >= maxScreens {
		out = out[:copy(out, out[1:])]
	}
	return append(out, TextScreen{Channel: ch, Start: at, Cues: cues})
}

// ccData appends the pairs of a cc_data structure: the count, a byte of
// reserved bits, then 3 bytes for each pair.
func ccData(dst []triple, b []byte, at time.Duration) []triple {
	if len(b) < 2 || b[0]&0x40 == 0 { // process_cc_data_flag
		return dst
	}
	n := int(b[0] & 0x1f)
	return ccPairs(dst, b[2:], n, at)
}

func ccPairs(dst []triple, b []byte, n int, at time.Duration) []triple {
	for ; n > 0 && len(b) >= 3 && len(dst) < maxTriples; n, b = n-1, b[3:] {
		if b[0]&0x04 == 0 { // not valid
			continue
		}
		kind := b[0] & 3
		if kind < 2 && b[1]&0x7f == 0 && b[2]&0x7f == 0 {
			continue // padding
		}
		dst = append(dst, triple{at, kind, b[1], b[2]})
	}
	return dst
}

var (
	startCode = []byte{0, 0, 1}
	// The two ways that user data names itself: ATSC's and a DVD's.
	atscMark = []byte("GA94\x03")
	dvdMark  = []byte{'C', 'C', 0x01, 0xf8}
)

// mpegCaptions reads the user data of an MPEG picture.
func mpegCaptions(dst []triple, b []byte, pts time.Duration) []triple {
	reference := time.Duration(-1) // the picture's place in its group
	var dvd []byte
	for {
		i := bytes.Index(b, startCode)
		if i < 0 || i+4 > len(b) {
			break
		}
		code := b[i+3]
		b = b[i+4:]
		switch {
		case code == 0x00 && len(b) >= 2 && reference < 0:
			reference = time.Duration(binary.BigEndian.Uint16(b) >> 6)
		case code == 0xb2:
			if u, ok := bytes.CutPrefix(b, atscMark); ok {
				dst = ccData(dst, u, pts)
			} else if u, ok := bytes.CutPrefix(b, dvdMark); ok {
				dvd = u
			}
		}
	}
	// A DVD's come before the header of the group's first picture.
	if dvd != nil {
		dst = dvdCaptions(dst, dvd, pts-max(reference, 0)*frameTime)
	}
	return dst
}

// dvdCaptions reads the captions of a DVD, which come in the header of a group
// of pictures for all of its frames: they begin where the group is first
// shown.
func dvdCaptions(dst []triple, b []byte, start time.Duration) []triple {
	if len(b) == 0 {
		return dst
	}
	var n [2]int
	for b = b[1:]; len(b) >= 3 && b[0] >= 0xfe && len(dst) < maxTriples; b = b[3:] {
		field := 0xff - b[0]
		if b[1]&0x7f != 0 || b[2]&0x7f != 0 {
			dst = append(dst, triple{start + time.Duration(n[field])*frameTime, field, b[1], b[2]})
		}
		n[field]++
	}
	return dst
}

// seiCaptions reads the SEI messages of an H.264 or H.265 picture.
func (d *CaptionDecoder) seiCaptions(dst []triple, data []byte, pts time.Duration) []triple {
	unit := func(n []byte) {
		head := 0
		if d.source == fromAVC && len(n) > 1 && n[0]&0x1f == 6 {
			head = 1
		} else if d.source == fromHEVC && len(n) > 2 && (n[0]>>1&0x3f == 39 || n[0]>>1&0x3f == 40) {
			head = 2
		} else {
			return
		}
		d.unescape = unescapeNAL(d.unescape[:0], n[head:min(len(n), maxSEI)])
		dst = seiMessages(dst, d.unescape, pts)
	}
	if len(data) >= 4 && data[0] == 0 && data[1] == 0 && (data[2] == 1 || data[2] == 0 && data[3] == 1) {
		// With start codes, as AVI files have them.
		for i := bytes.Index(data, startCode); i >= 0; {
			data = data[i+3:]
			i = bytes.Index(data, startCode)
			if i < 0 {
				unit(data)
			} else {
				unit(data[:i])
			}
		}
		return dst
	}
	for len(data) >= d.lengthSize {
		var size uint32
		for _, c := range data[:d.lengthSize] {
			size = size<<8 | uint32(c)
		}
		data = data[d.lengthSize:]
		if uint64(size) > uint64(len(data)) {
			break
		}
		unit(data[:size])
		data = data[size:]
	}
	return dst
}

// unescapeNAL appends a NAL unit without the bytes that keep start codes out
// of it.
func unescapeNAL(dst, n []byte) []byte {
	zeros := 0
	for _, c := range n {
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		dst = append(dst, c)
	}
	return dst
}

// seiMessages looks for registered user data among the messages of a unit.
func seiMessages(dst []triple, b []byte, pts time.Duration) []triple {
	number := func() (v int, ok bool) {
		for len(b) > 0 {
			c := b[0]
			b = b[1:]
			v += int(c)
			if c != 0xff {
				return v, true
			}
		}
		return 0, false
	}
	// A unit ends with a byte that says so.
	for len(b) > 1 {
		kind, ok := number()
		size, ok2 := number()
		if !ok || !ok2 || size > len(b) {
			break
		}
		if kind == 4 {
			// Country (United States), provider (ATSC).
			if u, ok := bytes.CutPrefix(b[:size], []byte{0xb5, 0x00, 0x31}); ok {
				if u, ok = bytes.CutPrefix(u, atscMark); ok {
					dst = ccData(dst, u, pts)
				}
			}
		}
		b = b[size:]
	}
	return dst
}

// boxes calls fn with the MP4 boxes of a sample.
func boxes(b []byte, fn func(name string, body []byte)) error {
	for len(b) > 0 {
		if len(b) < 8 {
			return fmt.Errorf("%w: caption sample", ErrFormat)
		}
		n := binary.BigEndian.Uint32(b)
		if n < 8 || uint64(n) > uint64(len(b)) {
			return fmt.Errorf("%w: caption sample", ErrFormat)
		}
		fn(string(b[4:8]), b[8:n])
		b = b[n:]
	}
	return nil
}

// track608 reads a sample of a c608 track: the byte pairs of the first field
// in a cdat box, those of the second in a cdt2 box, one pair for each frame.
func track608(dst []triple, b []byte, pts time.Duration) ([]triple, error) {
	err := boxes(b, func(name string, body []byte) {
		var kind byte
		switch name {
		case "cdat":
		case "cdt2":
			kind = 1
		default:
			return
		}
		for i := 0; i+1 < len(body) && len(dst) < maxTriples; i += 2 {
			if body[i]&0x7f != 0 || body[i+1]&0x7f != 0 {
				dst = append(dst, triple{pts + time.Duration(i/2)*frameTime, kind, body[i], body[i+1]})
			}
		}
	})
	slices.SortStableFunc(dst, func(a, b triple) int { return cmp.Compare(a.at, b.at) })
	return dst, err
}

// track708 reads a sample of a c708 track: caption distribution packets
// (SMPTE ST 334-2) in ccdp boxes.
func track708(dst []triple, b []byte, pts time.Duration) ([]triple, error) {
	err := boxes(b, func(name string, body []byte) {
		if name != "ccdp" || len(body) < 7 || body[0] != 0x96 || body[1] != 0x69 {
			return
		}
		flags := body[4]
		body = body[7:]
		if flags&0x80 != 0 && len(body) >= 5 && body[0] == 0x71 { // time code
			body = body[5:]
		}
		if flags&0x40 != 0 && len(body) >= 2 && body[0] == 0x72 {
			dst = ccPairs(dst, body[2:], int(body[1]&0x1f), pts)
		}
	})
	return dst, err
}
