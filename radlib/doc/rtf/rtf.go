package rtf

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// ErrFormat reports input that is not RTF.
var ErrFormat = errors.New("rtf: not an RTF document")

// ErrTooLarge reports input larger than Options.MaxSize.
var ErrTooLarge = errors.New("rtf: document too large")

// Options configure reading.
type Options struct {
	// MaxSize limits the input size, in bytes; 0 means 256 MiB. A
	// negative value or math.MaxInt64 means no limit, for trusted input
	// only: Read holds the whole input in memory, so an endless or huge
	// stream can then use up memory.
	MaxSize int64
	// NoImages skips pictures.
	NoImages bool
}

// ReadFile reads an RTF file; see Read.
func ReadFile(name string, opt *Options) (*docx.Document, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Read(f, opt)
}

// Read reads an RTF document into the doc/docx document model, so it can
// be turned into text (Document.Text), Markdown (Document.Markdown) or a
// Word file (Document.Write). It reads paragraphs with character
// formatting, headings (from heading styles and outline levels), lists,
// tables with merged cells, hyperlinks, PNG, JPEG, EMF and WMF pictures,
// footnotes and endnotes, document information, and text in any of the
// Windows and East Asian code pages RTF uses, as well as \u Unicode
// escapes.
// Headers, footers, comments, hidden text and drawing objects are left
// out.
func Read(r io.Reader, opt *Options) (*docx.Document, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	o.MaxSize = maxSize(&o)
	data, err := io.ReadAll(io.LimitReader(r, o.MaxSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > o.MaxSize {
		return nil, ErrTooLarge
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	data = bytes.TrimLeft(data, " \t\r\n")
	if !bytes.HasPrefix(data, []byte(`{\rtf`)) {
		return nil, ErrFormat
	}
	p := newParser(data, o)
	p.run()
	return p.finish(), nil
}

// charProps is character formatting.
type charProps struct {
	bold, italic, underline, strike, sup, sub, hidden bool
	font, color                                       int
}

// paraProps is paragraph formatting.
type paraProps struct {
	style, ls, ilvl, outline int
	pn, pnStart              int // Word 95 list (\pn): 0 none, 1 bulleted, 2 numbered
	align                    string
	intbl                    bool
}

type destKind int

const (
	dText destKind = iota
	dSkip
	dFontTable
	dFont
	dColorTable
	dStyleSheet
	dStyle
	dInfo
	dInfoText // title, author, subject, ...
	dInfoTime // creatim, revtim
	dPict
	dFldInst
	dFldRslt
	dField
	dListTable
	dList
	dListLevel
	dListOverrideTable
	dListOverride
	dFootnote
	dShape      // \shp: a drawing object, read only for its picture
	dShapeName  // \sn: a shape property's name
	dShapeValue // \sv: a shape property's value
	dPn         // \pn: a Word 95 (and WordPad) list paragraph
)

type state struct {
	dest     destKind
	cp       charProps
	pp       paraProps
	uc       int
	infoKey  string
	link     string // inside a field result: the field's link
	fieldIdx int    // index into p.fields for dField/dFldInst/dFldRslt
}

type font struct {
	name string
	enc  charset
}

// charset decodes text in a legacy code page.
type charset interface{ DecodeString([]byte) string }

// dosTable is a DOS code page that the WHATWG encodings in
// text/textenc leave out: the characters of bytes 0x80 to 0xFF.
type dosTable [128]rune

// DecodeString decodes b, one character per byte.
func (t *dosTable) DecodeString(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		if c < 0x80 {
			r[i] = rune(c)
		} else {
			r[i] = t[c-0x80]
		}
	}
	return string(r)
}

type styleDef struct {
	name    string
	outline int // 1-based heading level, 0 for none
}

type listLevel struct {
	ordered bool
	start   int
}

type field struct {
	inst strings.Builder
	link string
}

// builder collects blocks for the body or a note.
type builder struct {
	blocks []docx.Block
	runs   []docx.Run
	table  *docx.Table
	row    *docx.TableRow
	cell   []docx.Block
}

// maxDepth limits group nesting; deeper groups share their parent's
// state.
const maxDepth = 1000

type parser struct {
	data []byte
	pos  int
	opt  Options
	deep int // groups opened past maxDepth

	stack []state
	st    state

	ansi   charset
	fonts  map[int]*font
	deff   int
	colors []string
	styles map[int]*styleDef

	lists     map[int][9]listLevel // \listid -> levels
	overrides map[int]int          // \ls -> \listid
	curList   struct {
		id     int
		levels [9]listLevel
		n      int
	}
	curOverride struct{ ls, listID int }

	fields []*field

	doc  *docx.Document
	body *builder
	out  *builder // where text goes now (body or a note)
	// note bodies being read, with their run in the body
	noteStack []*noteCtx
	foot, end int

	// pending bytes in a legacy code page, decoded together
	pend    []byte
	pendEnc charset
	skipN   int // fallback characters still to skip after \u
	// first half of a UTF-16 surrogate pair written as \u
	highSurrogate rune

	curFont  struct{ id, charset, cpg int }
	curStyle struct {
		id      int
		para    bool
		done    bool
		outline int
	}
	curColor struct {
		r, g, b int
		set     bool
	}
	paperW, paperH, margL int
	shapeProp             string // name of the shape property being read
	shape                 [4]int // the shape's left, top, right, bottom in twips
	pn                    struct{ kind, start int }

	// current picture
	pict struct {
		kind         string
		w, h, sx, sy int
		goalW, goalH int
		binary       bool
		out          *builder // where the picture goes
		link         string
		data         bytes.Buffer
	}

	// row definition
	cellDefs []cellDef
	nextDef  cellDef
	header   bool // \trhdr in the current row definition

	info struct {
		yr, mo, dy, hr, min int
		text                strings.Builder
	}
}

type cellDef struct{ hmrg, vmrg, hfirst, vfirst bool }

type noteCtx struct {
	b       *builder
	endnote bool
}

func newParser(data []byte, o Options) *parser {
	p := &parser{data: data, opt: o, fonts: map[int]*font{}, styles: map[int]*styleDef{},
		lists: map[int][9]listLevel{}, overrides: map[int]int{}, doc: &docx.Document{}}
	p.ansi = textenc.Lookup("windows-1252")
	p.body = &builder{}
	p.out = p.body
	p.st.uc = 1
	p.st.cp.font = -1
	return p
}

func (p *parser) run() {
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		switch c {
		case '{':
			p.pos++
			p.flushBytes()
			if len(p.stack) >= maxDepth {
				// Too deep: keep counting groups but stop saving state.
				p.deep++
				continue
			}
			p.stack = append(p.stack, p.st)
			p.skipN = 0
			p.openGroup()
		case '}':
			p.pos++
			if p.deep > 0 {
				p.deep--
				continue
			}
			p.endGroup()
			if len(p.stack) == 0 {
				return
			}
		case '\\':
			p.control()
		case '\r', '\n':
			p.pos++
		default:
			p.pos++
			if p.skipN > 0 {
				p.skipN--
				continue
			}
			p.byteText(c)
		}
	}
	for len(p.stack) > 0 {
		p.endGroup()
	}
}

func (p *parser) endGroup() {
	p.flushBytes()
	p.skipN = 0
	if len(p.stack) == 0 {
		return
	}
	old := p.st
	p.st = p.stack[len(p.stack)-1]
	p.stack = p.stack[:len(p.stack)-1]
	if old.dest != p.st.dest {
		p.closeDest(old)
	}
}

// closeDest finishes a destination when its group ends.
func (p *parser) closeDest(old state) {
	switch old.dest {
	case dFont:
		if p.st.dest == dFontTable {
			p.finishFont()
		}
	case dStyle:
		if p.st.dest == dStyleSheet {
			p.finishStyle()
		}
	case dInfoText:
		v := strings.TrimSpace(p.info.text.String())
		switch old.infoKey {
		case "title":
			p.doc.Title = v
		case "author":
			p.doc.Author = v
		case "subject":
			p.doc.Subject = v
		}
		p.info.text.Reset()
	case dInfoTime:
		if p.info.yr > 0 {
			t := time.Date(p.info.yr, time.Month(max(p.info.mo, 1)), max(p.info.dy, 1), p.info.hr, p.info.min, 0, 0, time.UTC)
			if old.infoKey == "creatim" {
				p.doc.Created = t
			} else if old.infoKey == "revtim" {
				p.doc.Modified = t
			}
		}
		p.info.yr, p.info.mo, p.info.dy, p.info.hr, p.info.min = 0, 0, 0, 0, 0
	case dPict:
		if p.st.dest != dPict {
			p.finishPict()
		}
	case dPn:
		if p.st.dest != dPn {
			p.st.pp.pn, p.st.pp.pnStart = p.pn.kind, p.pn.start
		}
	case dShapeName:
		p.shapeProp = strings.TrimSpace(p.info.text.String())
		p.info.text.Reset()
	case dFldInst:
		if f := p.field(old.fieldIdx); f != nil {
			f.link = hyperlink(f.inst.String())
		}
	case dListLevel:
		if p.st.dest == dList && p.curList.n < 9 {
			p.curList.n++
		}
	case dList:
		if p.st.dest == dListTable {
			p.lists[p.curList.id] = p.curList.levels
		}
	case dListOverride:
		if p.st.dest == dListOverrideTable {
			p.overrides[p.curOverride.ls] = p.curOverride.listID
		}
	case dFootnote:
		p.finishNote(old.pp)
	}
}

func (p *parser) field(i int) *field {
	if i > 0 && i <= len(p.fields) {
		return p.fields[i-1]
	}
	return nil
}

// control reads a control word or symbol at p.pos (a backslash).
func (p *parser) control() {
	p.pos++
	if p.pos >= len(p.data) {
		return
	}
	c := p.data[p.pos]
	if !isLetter(c) {
		p.pos++
		switch c {
		case '\'':
			if p.pos+2 <= len(p.data) {
				var b [1]byte
				if _, err := hex.Decode(b[:], p.data[p.pos:p.pos+2]); err == nil {
					p.pos += 2
					if p.skipN > 0 {
						p.skipN--
						return
					}
					p.byteText(b[0])
					return
				}
			}
		case '\\', '{', '}':
			if p.skipN > 0 {
				p.skipN--
				return
			}
			p.byteText(c)
		case '~':
			p.text(" ")
		case '_':
			p.text("‑")
		case '-':
		case '*':
			p.starDest()
		case '\n', '\r':
			p.par(p.st.pp)
		case '\t':
			p.text("\t")
		}
		return
	}
	start := p.pos
	for p.pos < len(p.data) && isLetter(p.data[p.pos]) && p.pos-start < 32 {
		p.pos++
	}
	word := string(p.data[start:p.pos])
	param, has := 0, false
	if p.pos < len(p.data) && (p.data[p.pos] == '-' || isDigit(p.data[p.pos])) {
		ns := p.pos
		p.pos++
		for p.pos < len(p.data) && isDigit(p.data[p.pos]) && p.pos-ns < 11 {
			p.pos++
		}
		if v, err := strconv.Atoi(string(p.data[ns:p.pos])); err == nil {
			param, has = v, true
		}
	}
	if p.pos < len(p.data) && p.data[p.pos] == ' ' {
		p.pos++
	}
	if word == "bin" && has && param > 0 {
		n := min(param, len(p.data)-p.pos)
		if p.st.dest == dPict {
			if !p.pict.binary {
				p.pict.data.Reset()
				p.pict.binary = true
			}
			p.pict.data.Write(p.data[p.pos : p.pos+n])
		}
		p.pos += n
		return
	}
	if word != "u" && word != "uc" {
		p.flushBytes()
		p.skipN = 0
	}
	p.word(word, param, has)
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isDigit(c byte) bool  { return c >= '0' && c <= '9' }

// starDest handles \* : an ignorable destination, skipped unless it is
// one this reader knows.
func (p *parser) starDest() {
	q := p.pos
	for q < len(p.data) && (p.data[q] == ' ' || p.data[q] == '\r' || p.data[q] == '\n') {
		q++
	}
	if q < len(p.data) && p.data[q] == '\\' {
		e := q + 1
		for e < len(p.data) && isLetter(p.data[e]) {
			e++
		}
		switch string(p.data[q+1 : e]) {
		case "fldinst", "shppict", "listtable", "listoverridetable", "cs", "ds", "ts", "footnote", "shpinst", "pn":
			return // read the destination normally
		}
	}
	p.st.dest = dSkip
}

// text adds decoded text in the current destination.
func (p *parser) text(s string) {
	p.flushBytes()
	p.addText(s)
}

func (p *parser) addText(s string) {
	if p.highSurrogate != 0 {
		// A high surrogate not followed by a low one.
		p.highSurrogate = 0
		p.addText("\uFFFD")
	}
	switch p.st.dest {
	case dText, dFldRslt, dFootnote:
		if p.st.cp.hidden {
			return
		}
		r := p.runFor()
		r.Text = s
		p.out.runs = append(p.out.runs, r)
	case dFont, dFontTable, dStyle, dInfoText, dShapeName:
		p.info.text.WriteString(s)
	case dFldInst:
		if f := p.field(p.st.fieldIdx); f != nil && f.inst.Len() < 4096 {
			f.inst.WriteString(s)
		}
	case dPict:
		for i := 0; i < len(s); i++ {
			c := s[i]
			if isHex(c) {
				p.pict.data.WriteByte(c)
			}
		}
	}
}

func isHex(c byte) bool { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

// byteText adds a byte of text in the current code page.
func (p *parser) byteText(b byte) {
	if p.st.dest == dPict {
		if isHex(b) {
			p.pict.data.WriteByte(b)
		}
		return
	}
	switch p.st.dest {
	case dSkip, dField, dInfo, dShape, dShapeValue, dPn, dStyleSheet, dListTable, dList, dListLevel,
		dListOverrideTable, dListOverride:
		return
	case dColorTable:
		if b == ';' {
			p.endColor()
		}
		return
	case dFont, dFontTable, dStyle:
		if b == ';' {
			p.flushBytes()
			if p.st.dest == dStyle {
				p.finishStyle()
			} else {
				p.finishFont()
			}
			return
		}
	}
	enc := p.encoding()
	if enc != p.pendEnc {
		p.flushBytes()
		p.pendEnc = enc
	}
	p.pend = append(p.pend, b)
}

func (p *parser) encoding() charset {
	if p.st.dest == dText || p.st.dest == dFldRslt || p.st.dest == dFootnote || p.st.dest == dFldInst {
		if f := p.fonts[p.fontID()]; f != nil && f.enc != nil {
			return f.enc
		}
	}
	return p.ansi
}

func (p *parser) flushBytes() {
	if len(p.pend) == 0 {
		return
	}
	s := p.pendEnc.DecodeString(p.pend)
	p.pend = p.pend[:0]
	p.addText(s)
}

func (p *parser) runFor() docx.Run {
	cp := p.st.cp
	r := docx.Run{Bold: cp.bold, Italic: cp.italic, Underline: cp.underline, Strike: cp.strike,
		Superscript: cp.sup, Subscript: cp.sub, Link: p.st.link}
	if f := p.fonts[p.fontID()]; f != nil && isCodeFont(f.name) {
		r.Code = true
	}
	if cp.color > 0 && cp.color < len(p.colors) {
		r.Color = p.colors[cp.color]
	}
	return r
}

// maxFontNameScan is how much of a font name isCodeFont examines. It is
// called for every run (or style), and the name can come from one style
// or table entry shared by all of them, so examining all of a long name
// makes reading quadratic (#385). Real font names are far shorter.
const maxFontNameScan = 256

func isCodeFont(f string) bool {
	if len(f) > maxFontNameScan {
		f = f[:maxFontNameScan]
	}
	l := strings.ToLower(f)
	for _, m := range []string{"courier", "consolas", "menlo", "monaco", "lucida console", "lucida sans typewriter", "inconsolata", "mono", "code", "andale"} {
		if strings.Contains(l, m) {
			return true
		}
	}
	return false
}

func (p *parser) unicode(n int) {
	if n < 0 {
		n += 65536
	}
	p.flushBytes()
	r := rune(n)
	// Join UTF-16 surrogate pairs written as two \u escapes.
	if utf16.IsSurrogate(r) {
		if r < 0xDC00 {
			p.flushBytes()
			if p.highSurrogate != 0 {
				p.highSurrogate = 0
				p.addText("\uFFFD")
			}
			p.highSurrogate = r
			p.skipN = p.st.uc
			return
		}
		if p.highSurrogate != 0 {
			r = utf16.DecodeRune(p.highSurrogate, r)
			p.highSurrogate = 0
		} else {
			r = 0xFFFD
		}
	}
	p.text(string(r))
	p.skipN = p.st.uc
}

func hyperlink(instr string) string {
	f := strings.Fields(strings.ReplaceAll(instr, "\"", " \" "))
	if len(f) == 0 || !strings.EqualFold(f[0], "HYPERLINK") {
		return ""
	}
	// Re-split respecting quotes.
	var args []string
	// Drop the first word from instr itself: an index found in an
	// upper-cased copy need not be a valid offset in instr (#384).
	// f[0] is the first run of non-space bytes of instr, cut at a quote.
	s := strings.TrimSpace(strings.TrimLeftFunc(instr, unicode.IsSpace)[len(f[0]):])
	for s != "" {
		s = strings.TrimSpace(s)
		if s == "" {
			break
		}
		if s[0] == '"' {
			e := strings.IndexByte(s[1:], '"')
			if e < 0 {
				args = append(args, s[1:])
				break
			}
			args = append(args, s[1:1+e])
			s = s[e+2:]
			continue
		}
		e := strings.IndexAny(s, " \t")
		if e < 0 {
			args = append(args, s)
			break
		}
		args = append(args, s[:e])
		s = s[e:]
	}
	url, anchor := "", ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == `\l` && i+1 < len(args):
			anchor = args[i+1]
			i++
		case strings.HasPrefix(args[i], `\`):
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], `\`) && (args[i] == `\o` || args[i] == `\t`) {
				i++
			}
		case url == "":
			url = args[i]
		}
	}
	switch {
	case url == "" && anchor != "":
		return "#" + anchor
	case anchor != "":
		return url + "#" + anchor
	}
	return url
}

// maxSize returns the input limit in effect: math.MaxInt64-1 for no
// limit, so that Read can add one to it.
func maxSize(o *Options) int64 {
	switch {
	case o.MaxSize == 0:
		return 256 << 20
	case o.MaxSize < 0, o.MaxSize == math.MaxInt64: // MaxInt64: MaxSize+1 would wrap
		return math.MaxInt64 - 1 // no limit
	}
	return o.MaxSize
}
