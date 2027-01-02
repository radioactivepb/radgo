package subtitle

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// unknownDuration is how long a cue stays when its packet does not say.
const unknownDuration = 5 * time.Second

// maxPacket bounds the data of one packet and maxHeader that of a track's
// setup.
const (
	maxPacket = 1 << 20
	maxHeader = 16 << 20
)

type trackKind uint8

const (
	trackSRT  trackKind = iota + 1 // plain text with SRT's tags (Matroska)
	trackTX3G                      // MP4 timed text
	trackWebVTT
	trackASS
	trackTTML
)

// Decoder turns the packets of one subtitle track into cues.
type Decoder struct {
	kind      trackKind
	timescale int64
	script    *assScript // trackASS

	// trackTX3G, from the sample entry.
	style Style
	align Align
	// trackWebVTT: the block is the text alone, as S_TEXT/WEBVTT stores it.
	textOnly bool

	runsLeft int
}

// NewDecoder returns a Decoder for a subtitle track: codec "text" (Matroska's
// plain text and MP4's timed text), "webvtt", "ass" or "stpp" (TTML in MP4). For other codecs,
// pictures among them, the error matches media.ErrUnsupported.
func NewDecoder(t media.Track) (*Decoder, error) {
	d := &Decoder{timescale: t.Timescale, runsLeft: maxRuns}
	if t.Timescale <= 0 {
		return nil, fmt.Errorf("%w: track without a time base", ErrFormat)
	}
	if len(t.CodecPrivate) > maxHeader {
		return nil, fmt.Errorf("%w: track setup of %d bytes", ErrTooLarge, len(t.CodecPrivate))
	}
	switch t.Codec {
	case media.CodecText:
		d.kind = trackSRT
		// MP4 gives the sample entry, whose samples start with the
		// length of their text.
		if p := t.CodecPrivate; len(p) >= 8 {
			switch string(p[4:8]) {
			case "tx3g":
				d.kind = trackTX3G
				d.tx3gEntry(p)
			case "text": // QuickTime's older entry, laid out otherwise
				d.kind = trackTX3G
			}
		}
	case media.CodecWebVTT:
		d.kind = trackWebVTT
		d.textOnly = strings.HasPrefix(string(t.CodecPrivate[:min(len(t.CodecPrivate), 16)]), "WEBVTT")
	case media.CodecASS, "S_TEXT/ASS", "S_TEXT/SSA", "S_ASS", "S_SSA":
		d.kind = trackASS
		p := &parser{maxCues: -1}
		d.script = p.ass(decodeText(t.CodecPrivate, textenc.UTF8))
		d.script.eventFormat = nil // the blocks have their own order
	case media.CodecTTML:
		d.kind = trackTTML
	default:
		return nil, fmt.Errorf("subtitle: codec %q: %w", t.Codec, media.ErrUnsupported)
	}
	return d, nil
}

// Decode returns the cues of a packet of the Decoder's track, with their
// times. A packet can hold none (MP4 marks the pauses with empty ones) or,
// for WebVTT, several. The cues of a stretch of video are those of the
// packets of that stretch; one that began before the place of a seek is not
// seen until its packet is.
func (d *Decoder) Decode(p media.Packet) ([]Cue, error) {
	if len(p.Data) > maxPacket {
		return nil, fmt.Errorf("%w: packet of %d bytes", ErrTooLarge, len(p.Data))
	}
	start := media.ToDuration(p.PTS, d.timescale)
	end := start + unknownDuration
	if p.Duration > 0 {
		end = media.ToDuration(p.PTS+p.Duration, d.timescale)
	}
	d.runsLeft = maxRuns
	c := Cue{Start: start, End: end, Align: Bottom}
	switch d.kind {
	case trackSRT:
		s := decodeText(trimNUL(p.Data), textenc.UTF8)
		srtText(&c, s, Style{}, &d.runsLeft)
	case trackTX3G:
		if err := d.tx3g(&c, p.Data); err != nil {
			return nil, err
		}
	case trackASS:
		if !d.assBlock(&c, p.Data) {
			return nil, fmt.Errorf("%w: ASS block", ErrFormat)
		}
	case trackWebVTT:
		return d.webvtt(c, p.Data)
	case trackTTML:
		return d.ttml(c, p)
	}
	if c.Text == "" && !c.drawn() || c.End <= c.Start {
		return nil, nil
	}
	return []Cue{c}, nil
}

// ttml reads a sample that is a document, whose times are those of the track:
// what is of them in the time of the sample counts.
func (d *Decoder) ttml(c Cue, p media.Packet) ([]Cue, error) {
	text := decodeText(trimNUL(p.Data), textenc.UTF8)
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	r := &parser{maxCues: DefaultMaxCues, runsLeft: maxRuns}
	if _, err := r.ttml(text); err != nil {
		return nil, err
	}
	out := r.cues[:0]
	for _, x := range r.cues {
		x.Start = max(x.Start, c.Start)
		if p.Duration > 0 {
			x.End = min(x.End, c.End)
		}
		if x.Start < x.End {
			out = append(out, x)
		}
	}
	slices.SortStableFunc(out, func(a, b Cue) int { return cmp.Compare(a.Start, b.Start) })
	return out, nil
}

func trimNUL(b []byte) []byte {
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	return b
}

// assBlock reads a Matroska block of an ASS track: ReadOrder, Layer, Style,
// Name, MarginL, MarginR, MarginV, Effect, Text.
func (d *Decoder) assBlock(c *Cue, data []byte) bool {
	parts := strings.SplitN(decodeText(trimNUL(data), textenc.UTF8), ",", 9)
	if len(parts) != 9 {
		return false
	}
	var f assEvent
	for i, name := range []string{"layer", "style", "name", "marginl", "marginr", "marginv", "effect", "text"} {
		f.set(name, parts[i+1])
	}
	f.text = strings.TrimRight(f.text, "\n")
	d.script.cue(c, f, &d.runsLeft)
	c.ASS.ReadOrder = number(parts[0])
	// The strings are parts of the block, which can have much more: blanks,
	// for one. Don't hold on to that.
	e := c.ASS
	if kept := len(e.Style) + len(e.Name) + len(e.Effect) + len(e.Text); len(data) > 2*kept+256 {
		e.Style, e.Name, e.Effect = strings.Clone(e.Style), strings.Clone(e.Name), strings.Clone(e.Effect)
		e.Text, c.Text = strings.Clone(e.Text), strings.Clone(c.Text)
		for i := range c.Runs {
			c.Runs[i].Text = strings.Clone(c.Runs[i].Text)
		}
	}
	return true
}

// tx3gEntry reads the defaults of an MP4 timed text track from its sample
// entry: the box header, 8 bytes, the display flags (4), the justification
// (2), the background colour (4), the text box (8) and a style record (12).
func (d *Decoder) tx3gEntry(p []byte) {
	d.align = Bottom
	// The box's 8 bytes and the sample entry's 8.
	if len(p) < 16+4+2+4+8+12 {
		return
	}
	b := p[16:]
	column, row := 1, 0
	switch int8(b[4]) {
	case 0:
		column = 0
	case -1:
		column = 2
	}
	switch int8(b[5]) {
	case 0:
		row = 2
	case 1:
		row = 1
	}
	d.align = Align(row*3 + column + 1)
	d.style = tx3gStyle(b[18:30])
}

// tx3gStyle reads a style record: first and past-last character (2 each),
// font (2), face (1), size (1) and colour (4).
func tx3gStyle(r []byte) Style {
	s := Style{
		Bold:      r[6]&1 != 0,
		Italic:    r[6]&2 != 0,
		Underline: r[6]&4 != 0,
	}
	// White, the usual default, is left to the program.
	if col := r[8:12]; col[0] != 255 || col[1] != 255 || col[2] != 255 || col[3] != 255 {
		s.Color = nrgba(col[0], col[1], col[2], col[3])
	}
	return s
}

// tx3g reads a sample of MP4 timed text: the length of the text, the text,
// and boxes, of which styl gives the styles.
func (d *Decoder) tx3g(c *Cue, data []byte) error {
	if len(data) < 2 {
		if len(data) == 0 {
			return nil
		}
		return fmt.Errorf("%w: timed text sample", ErrFormat)
	}
	n := int(binary.BigEndian.Uint16(data))
	if n > len(data)-2 {
		return fmt.Errorf("%w: timed text sample", ErrFormat)
	}
	text, boxes := data[2:2+n], data[2+n:]
	s, _ := textenc.Decode(text, textenc.UTF8)
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if d.align != 0 {
		c.Align = d.align
	}

	// The style of each character: records index characters, not bytes.
	var records []byte
	for len(boxes) >= 8 {
		size := int(binary.BigEndian.Uint32(boxes))
		if size < 8 || size > len(boxes) {
			break
		}
		if string(boxes[4:8]) == "styl" && size >= 10 {
			body := boxes[8:size]
			count := min(int(binary.BigEndian.Uint16(body)), (len(body)-2)/12)
			records = body[2 : 2+count*12]
		}
		boxes = boxes[size:]
	}
	var b builder
	char, from, style, at := 0, 0, d.style, d.style
	for i := range s {
		at = d.style
		for len(records) >= 12 && char >= int(binary.BigEndian.Uint16(records[2:])) {
			records = records[12:]
		}
		if len(records) >= 12 && char >= int(binary.BigEndian.Uint16(records)) {
			at = tx3gStyle(records)
		}
		if at != style {
			b.add(strings.ReplaceAll(s[from:i], "\r", ""), style)
			from, style = i, at
		}
		char++
	}
	b.add(strings.ReplaceAll(s[from:], "\r", ""), style)
	b.finish(c, &d.runsLeft)
	return nil
}

// webvtt reads a packet of a WebVTT track, in one of three forms: MP4's
// boxes (one vttc per cue, vtte for none), Matroska's older D_WEBVTT (name,
// settings and text, each on lines of their own) and S_TEXT/WEBVTT (text).
func (d *Decoder) webvtt(c Cue, data []byte) ([]Cue, error) {
	if len(data) >= 8 {
		switch string(data[4:8]) {
		case "vttc", "vtte", "vtta":
			return d.vttBoxes(c, data)
		}
	}
	s := decodeText(trimNUL(data), textenc.UTF8)
	if !d.textOnly {
		_, rest, ok := strings.Cut(s, "\n")
		settings, payload, ok2 := strings.Cut(rest, "\n")
		if ok && ok2 {
			vttSettings(&c, settings)
			s = payload
		}
	}
	vttText(&c, s, &d.runsLeft)
	if c.Text == "" || c.End <= c.Start {
		return nil, nil
	}
	return []Cue{c}, nil
}

func (d *Decoder) vttBoxes(base Cue, data []byte) ([]Cue, error) {
	var cues []Cue
	box := func(b []byte) (name string, body, rest []byte, ok bool) {
		if len(b) < 8 {
			return "", nil, nil, false
		}
		size := int(binary.BigEndian.Uint32(b))
		if size < 8 || size > len(b) {
			return "", nil, nil, false
		}
		return string(b[4:8]), b[8:size], b[size:], true
	}
	for len(data) > 0 {
		name, body, rest, ok := box(data)
		if !ok {
			return nil, fmt.Errorf("%w: WebVTT sample", ErrFormat)
		}
		data = rest
		if name != "vttc" {
			continue
		}
		c := base
		settings, payload := "", ""
		for len(body) > 0 {
			name, inner, rest, ok := box(body)
			if !ok {
				return nil, fmt.Errorf("%w: WebVTT sample", ErrFormat)
			}
			body = rest
			switch name {
			case "sttg":
				settings = string(inner)
			case "payl":
				payload = decodeText(trimNUL(inner), textenc.UTF8)
			}
		}
		vttSettings(&c, settings)
		vttText(&c, payload, &d.runsLeft)
		if c.Text != "" && c.End > c.Start {
			cues = append(cues, c)
		}
	}
	return cues, nil
}
