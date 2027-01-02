// Package subtitle reads subtitles and gives them as timed cues: SubRip
// (.srt), WebVTT (.vtt), Advanced SubStation (.ass, .ssa) and TTML (.ttml,
// .dfxp), as files and as tracks of video files, and the captions and teletext
// of television. It draws nothing: a program shows the cues that are
// due over its picture.
//
// Parse reads a subtitle file:
//
//	s, err := subtitle.Parse(f)
//	if err != nil {
//		return err
//	}
//	for _, c := range s.At(position) {
//		draw(c)
//	}
//
// A Decoder turns the packets of a subtitle track, as a container reader
// such as media/demux gives them, into cues:
//
//	d, err := subtitle.NewDecoder(track)
//	...
//	cues, err := d.Decode(packet)
//
// The text of a cue is plain: the markup of the file is in Cue.Runs. What is
// read of the styling is bold, italic, underline, strike-out, colours, font,
// size, alignment and position. An ASS script can say much more: it can move,
// turn and blur text, time it to a song and draw shapes. Package subtitle/ass
// draws all of that, from Cue.ASS.
//
// Subtitles of Blu-ray discs (PGS), DVDs (VobSub) and DVB television are
// pictures, not text. A PictureDecoder turns their tracks' packets into Screens, SUPReader reads
// .sup files and OpenVobSub a pair of .idx and .sub files:
//
//	d, err := subtitle.NewPictureDecoder(track)
//	...
//	screens, err := d.Decode(packet)
//	for _, s := range screens {
//		for _, p := range s.Pictures {
//			draw(p.Image, p.X, p.Y, s.Width, s.Height)
//		}
//	}
//
// Find lists the subtitle files that lie beside a video, by their names, and
// Sidecar.Load reads one:
//
//	list, err := subtitle.Find(os.DirFS(dir), "Film.mkv")
//	...
//	for _, s := range list {
//		subs, err := s.Load(os.DirFS(dir), nil)
//		// each has a Script, or Pictures to read at any place
//	}
//
// Of DVB subtitles (ETSI EN 300 743), those made of character codes and the
// alternative color tables of ultra high definition are left out.
//
// Of TTML the text profile of IMSC 1 and EBU-TT-D are read, which streaming
// services and European broadcasters use. Pictures, animations, vertical text,
// padding and line heights are left out, and ruby leaves only its base. Text
// without a region goes to the bottom, as players do and the standard doesn't.
// TTML is a Recommendation of the W3C, whose members license what their patents
// have on it free of charge.
//
// Television has two more kinds of text. Closed captions, CEA-608 and
// CEA-708, are inside the pictures of North American broadcasts and DVDs
// (MPEG-2, H.264, H.265) or in caption tracks of MP4 files; a CaptionDecoder
// reads them. Teletext subtitles (ETSI EN 300 706), as European broadcasts
// have them, are tracks of transport streams; a TeletextDecoder reads them.
// Both give a TextScreen each time the words on the screen change:
//
//	d, err := subtitle.NewTeletextDecoder(track)
//	...
//	screens, err := d.Decode(packet)
//	for _, s := range screens {
//		show(s.Start, s.Cues) // until the next one
//	}
//
// Arabic teletext sends shaped letters; they are given as plain letters, in
// the order of reading, for the renderer to shape. The block graphics of
// teletext are not shown, captions carried the older SCTE 20 way are not read, and AVI files do not
// say when a picture is shown, so their captions can come out of order.
//
// Teletext is from the 1970s, CEA-608 from the 1980s and CEA-708 from the
// 1990s, all longer ago than a patent lasts, and a search in January 2027
// found no licence that is asked for reading them.
//
// Files are hostile input: ReadOptions bounds what one may take.
//
// # Status
//
// Experimental: new in 1.3.
package subtitle

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"image/color"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// Format is a subtitle file format.
type Format uint8

// The formats. SSA, the older form of ASS, is read as ASS.
const (
	FormatUnknown Format = iota
	SRT
	WebVTT
	ASS
	// SUP and IDX are files of picture subtitles, those of Blu-ray discs
	// and the pairs of .idx and .sub files of DVDs. Parse does not read
	// them; Sidecar.Load does.
	SUP
	IDX
	// TTML is the W3C's Timed Text Markup Language, in XML.
	//
	// Experimental: new in 1.5.
	TTML
)

// String returns the format's name.
func (f Format) String() string {
	switch f {
	case SRT:
		return "SRT"
	case WebVTT:
		return "WebVTT"
	case ASS:
		return "ASS"
	case SUP:
		return "SUP"
	case IDX:
		return "IDX"
	case TTML:
		return "TTML"
	}
	return "unknown"
}

// Align says which point of a block of text is placed, as the keys of a
// number pad are laid out: 1 to 3 along the bottom, 4 to 6 in the middle and
// 7 to 9 at the top. Readers always set it; 2, the bottom middle, is where
// subtitles go when a file says nothing.
type Align uint8

// The alignments.
const (
	BottomLeft Align = iota + 1
	Bottom
	BottomRight
	Left
	Center
	Right
	TopLeft
	Top
	TopRight
)

// Point is a place on the picture: X from 0 at the left edge to 1 at the
// right, Y from 0 at the top to 1 at the bottom.
type Point struct{ X, Y float64 }

// Style is how a piece of text looks. A field that is zero leaves it to the
// program. A colour that a file makes wholly transparent has A 0 and R, G
// and B of 255, so that it differs from one that is not set.
type Style struct {
	Bold, Italic, Underline, Strike bool

	Color   color.NRGBA // of the letters
	Outline color.NRGBA // of the line around them
	Back    color.NRGBA // of the box or shadow behind them

	Font string  // family name
	Size float64 // height of a line of the font, as a fraction of the picture's height
}

// Run is a piece of a cue's text that has one style.
type Run struct {
	Text string
	Style
}

// Cue is a text and when to show it.
type Cue struct {
	// Start and End are times from the start of the video: the cue is on
	// screen from Start up to, not including, End.
	Start, End time.Duration

	// Text is the text without markup, its lines separated by "\n". It is
	// empty where an ASS script only draws shapes.
	Text string
	// Runs is Text cut into pieces of one style each. It is nil when none
	// of the text has a style.
	Runs []Run

	Align Align
	// Position is where the point that Align names goes. It is nil when
	// the file gives none: then Align and the margins place the text.
	Position *Point
	// MarginLeft, MarginRight and MarginVertical are the distances to keep
	// from the edges, as fractions of the picture's width or height; 0
	// leaves them to the program.
	MarginLeft, MarginRight, MarginVertical float64
	// Layer orders cues that are on screen together: higher ones are
	// drawn over lower ones.
	Layer int

	// ASS is the line of the script that the cue comes from, for package
	// subtitle/ass, which draws what the fields above can't say. It is nil
	// for other formats.
	//
	// Experimental: new in 1.5.
	ASS *ASSEvent
}

// drawn is whether the cue has shapes, which are drawn in place of text: a tag
// \p with a number other than 0.
func (c *Cue) drawn() bool {
	if c.ASS == nil {
		return false
	}
	for s := c.ASS.Text; ; {
		_, after, ok := strings.Cut(s, `\p`)
		if !ok {
			return false
		}
		if d := strings.TrimLeft(after, " \t(+0"); d != "" && d[0] >= '1' && d[0] <= '9' {
			return true
		}
		s = after
	}
}

// Script is a subtitle file.
type Script struct {
	Format Format
	// Title is what the file calls itself, if it does.
	Title string
	// Cues are the cues ordered by Start; cues that start together are in
	// the order of the file. Do not change them after the first call of At.
	Cues []Cue

	once   sync.Once
	maxEnd []time.Duration // maxEnd[i] is the latest End of Cues[:i+1]
}

// At returns the cues that are on screen at t, lower layers first.
func (s *Script) At(t time.Duration) []Cue {
	s.once.Do(func() {
		s.maxEnd = make([]time.Duration, len(s.Cues))
		var m time.Duration
		for i, c := range s.Cues {
			m = max(m, c.End)
			s.maxEnd[i] = m
		}
	})
	n := sort.Search(len(s.maxEnd), func(i int) bool { return s.Cues[i].Start > t })
	var out []Cue
	for i := n - 1; i >= 0 && s.maxEnd[i] > t; i-- {
		if s.Cues[i].End > t {
			out = append(out, s.Cues[i])
		}
	}
	slices.Reverse(out)
	slices.SortStableFunc(out, func(a, b Cue) int { return cmp.Compare(a.Layer, b.Layer) })
	return out
}

// Errors the package returns, possibly wrapped.
var (
	// ErrFormat is for input that is not a subtitle file, and for a
	// damaged packet.
	ErrFormat = errors.New("subtitle: malformed subtitles")
	// ErrTooLarge is for input over the limits of ReadOptions. It matches
	// media.ErrTooLarge.
	ErrTooLarge = errs.Kind("subtitle: too large", media.ErrTooLarge)
)

// Limits used when the matching field of ReadOptions is zero.
const (
	DefaultMaxBytes = 32 << 20
	DefaultMaxCues  = 1 << 19
)

// maxRuns bounds the styled pieces of one file, and maxCueRuns those of one
// cue: past them text stays, without its style.
const (
	maxRuns    = 1 << 20
	maxCueRuns = 1 << 10
)

// ReadOptions changes how Parse reads. A nil *ReadOptions means the
// defaults.
type ReadOptions struct {
	// Encoding is the text encoding of a file without a byte order mark.
	// When it is nil a file that is valid UTF-8 is read as such, and for
	// others the legacy encoding is guessed (media players meet many).
	Encoding *textenc.Encoding
	// MaxBytes and MaxCues bound the file and its cues; zero means the
	// default, a negative value no limit, for trusted input only.
	MaxBytes int64
	MaxCues  int
}

// Parse reads a subtitle file and finds out which format it is.
func Parse(r io.Reader) (*Script, error) { return ParseOptions(r, nil) }

// ParseOptions is Parse with options.
func ParseOptions(r io.Reader, opt *ReadOptions) (*Script, error) {
	var o ReadOptions
	if opt != nil {
		o = *opt
	}
	if o.MaxBytes == 0 {
		o.MaxBytes = DefaultMaxBytes
	}
	if o.MaxCues == 0 {
		o.MaxCues = DefaultMaxCues
	}
	if o.MaxBytes > 0 {
		r = io.LimitReader(r, o.MaxBytes+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if o.MaxBytes > 0 && int64(len(data)) > o.MaxBytes {
		return nil, fmt.Errorf("%w: over %d bytes", ErrTooLarge, o.MaxBytes)
	}
	text := decodeText(data, o.Encoding)
	p := &parser{maxCues: o.MaxCues, runsLeft: maxRuns}
	s := &Script{Format: sniff(text)}
	switch s.Format {
	case SRT:
		p.srt(text)
	case WebVTT:
		p.vtt(text)
	case ASS:
		h := p.ass(text)
		s.Title = h.title
	case TTML:
		if s.Title, err = p.ttml(text); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%w: not an SRT, WebVTT, ASS or TTML file", ErrFormat)
	}
	if p.err != nil {
		return nil, p.err
	}
	slices.SortStableFunc(p.cues, func(a, b Cue) int { return cmp.Compare(a.Start, b.Start) })
	s.Cues = p.cues
	return s, nil
}

// decodeText returns data as UTF-8 with "\n" at the ends of its lines.
func decodeText(data []byte, enc *textenc.Encoding) string {
	var text string
	if e, n := textenc.BOMSniff(data); e != nil {
		if e == textenc.UTF8 {
			text = strings.ToValidUTF8(string(data[n:]), "\uFFFD")
		} else {
			text = e.DecodeString(data[n:])
		}
	} else if enc != nil {
		text = enc.DecodeString(data)
	} else if utf8.Valid(data) && bytes.IndexByte(data, 0) < 0 {
		text = string(data)
	} else {
		d := textenc.Detect(data, nil)
		switch {
		case d.Encoding != nil && d.Encoding != textenc.UTF8:
			text = d.Encoding.DecodeString(data)
		default:
			text = strings.ToValidUTF8(string(data), "\uFFFD")
		}
	}
	if strings.IndexByte(text, '\r') >= 0 {
		text = strings.ReplaceAll(text, "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
	}
	return text
}

// sniff tells the format of a file from its start.
func sniff(text string) Format {
	t := strings.TrimLeft(text, " \t\n\uFEFF")
	if rest, ok := strings.CutPrefix(t, "WEBVTT"); ok {
		if rest == "" || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\n' {
			return WebVTT
		}
	}
	if strings.HasPrefix(t, "<") && ttmlRoot(t) {
		return TTML
	}
	// A script starts with a section, after comments at most; SRT has its
	// first timing line near the start.
	for n := 0; t != "" && n < 100; n++ {
		var line string
		line, t, _ = strings.Cut(t, "\n")
		line = strings.TrimSpace(line)
		switch {
		case strings.EqualFold(line, "[Script Info]"), strings.EqualFold(line, "[V4+ Styles]"),
			strings.EqualFold(line, "[V4 Styles]"), strings.EqualFold(line, "[Events]"):
			return ASS
		}
		if _, _, _, ok := timing(line); ok {
			return SRT
		}
	}
	return FormatUnknown
}

// ttmlRoot reports whether the first element of an XML file is TTML's.
func ttmlRoot(t string) bool {
	for range 100 {
		end := ">"
		switch {
		case strings.HasPrefix(t, "<!--"):
			end = "-->"
		case strings.HasPrefix(t, "<?"), strings.HasPrefix(t, "<!"):
		case strings.HasPrefix(t, "<"):
			name := t[1:]
			if n := strings.IndexAny(name, " \t\n>/"); n >= 0 {
				name = name[:n]
			}
			return name == "tt" || strings.HasSuffix(name, ":tt")
		default:
			return false
		}
		_, rest, ok := strings.Cut(t, end)
		if !ok {
			return false
		}
		t = strings.TrimLeft(rest, " \t\n")
	}
	return false
}

// parser collects the cues of a file.
type parser struct {
	cues     []Cue
	maxCues  int // negative: no limit
	runsLeft int
	err      error
}

// add appends a cue that has something to show and a time on screen. It reports false
// when the file has more cues than it may.
func (p *parser) add(c Cue) bool {
	if c.Text == "" && !c.drawn() || c.End <= c.Start {
		return true
	}
	if p.maxCues >= 0 && len(p.cues) >= p.maxCues {
		p.err = fmt.Errorf("%w: over %d cues", ErrTooLarge, p.maxCues)
		return false
	}
	p.cues = append(p.cues, c)
	return true
}

// clock parses "[hours:]minutes:seconds[.fraction]", the fraction after a
// point or a comma.
func clock(s string) (time.Duration, bool) {
	var parts [3]int64
	n, digits := 0, 0
	i := 0
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			if digits++; digits > 6 {
				return 0, false
			}
			parts[n] = parts[n]*10 + int64(c-'0')
			continue
		case c == ':' && n < 2 && digits > 0:
			n, digits = n+1, 0
			continue
		}
		break
	}
	if n < 1 || digits == 0 {
		return 0, false
	}
	h, m, sec := int64(0), parts[0], parts[1]
	if n == 2 {
		h, m, sec = parts[0], parts[1], parts[2]
	}
	d := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(sec)*time.Second
	if i < len(s) {
		if s[i] != '.' && s[i] != ',' {
			return 0, false
		}
		unit := time.Second
		for i++; i < len(s); i++ {
			c := s[i]
			if c < '0' || c > '9' {
				return 0, false
			}
			unit /= 10
			d += time.Duration(c-'0') * unit
		}
	}
	return d, true
}

// timing parses "start --> end settings".
func timing(line string) (start, end time.Duration, settings string, ok bool) {
	a, b, found := strings.Cut(line, "-->")
	if !found {
		return 0, 0, "", false
	}
	start, ok = clock(strings.TrimSpace(a))
	if !ok {
		return 0, 0, "", false
	}
	b = strings.TrimLeft(b, " \t")
	if i := strings.IndexAny(b, " \t"); i >= 0 {
		b, settings = b[:i], strings.TrimSpace(b[i:])
	}
	end, ok = clock(b)
	return start, end, settings, ok
}
