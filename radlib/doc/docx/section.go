package docx

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// Section is a part of a document with its own page setup, headers and
// footers. A document's last section is Document.Section; each earlier
// one is the SectionEnd of the paragraph that ends it.
//
// Experimental: new in 0.3.
type Section struct {
	Page   PageSetup
	Header HeaderFooter
	Footer HeaderFooter
	// Break is how the section starts; Write takes a value without a
	// constant as BreakNextPage.
	Break SectionBreak
	// Columns lays the section's text out in columns; the zero value is
	// one column.
	//
	// Experimental: new in 0.6.
	Columns Columns
	// Borders draws lines around the section's pages; the zero value
	// draws none.
	//
	// Experimental: new in 0.6.
	Borders PageBorders
}

// SectionBreak is how a section starts, by its Word name.
type SectionBreak string

// Section breaks.
const (
	BreakNextPage   SectionBreak = ""           // on a new page
	BreakContinuous SectionBreak = "continuous" // on the same page
	BreakEvenPage   SectionBreak = "evenPage"   // on the next even page
	BreakOddPage    SectionBreak = "oddPage"    // on the next odd page
	BreakNextColumn SectionBreak = "nextColumn" // in the next column
)

// Columns is a section's text columns. In a section with columns Write sizes
// tables, and text boxes of zero Width, to a column, the narrowest one when
// they are unequal, and shrinks only pictures wider than the widest column.
//
// Experimental: new in 0.6.
type Columns struct {
	// Count is the number of equal columns, at most 45; 0 and 1 mean one.
	// It is not used when Widths is set.
	Count int
	// Space is the gap between equal columns in points; 0 means 36
	// (Word's default). It is not used when NoSpace is set.
	Space float64
	// NoSpace puts equal columns against each other, with no gap.
	NoSpace bool
	// Line draws a line between the columns.
	Line bool
	// Widths, when it holds two columns or more, gives unequal columns
	// from left to right (at most 45).
	Widths []Column
}

// Column is one of a section's unequal columns.
//
// Experimental: new in 0.6.
type Column struct {
	Width float64 // in points
	Space float64 // the gap after it, in points; not used on the last
}

// PageBorders are the lines around a section's pages.
//
// Experimental: new in 0.6.
type PageBorders struct {
	Top, Left, Bottom, Right Border
	// FromPage measures each Border.Space from the page's edge (Word's
	// default when it adds borders); otherwise from the text.
	FromPage bool
	// Pages says which pages of the section have the borders.
	Pages BorderPages
}

// BorderPages says which pages of a section have its page borders: ""
// all, "first" or "notFirst".
//
// Experimental: new in 0.6.
type BorderPages string

// Pages with borders.
//
// Experimental: new in 0.6.
const (
	PagesAll      BorderPages = ""         // every page
	PagesFirst    BorderPages = "first"    // the first only
	PagesNotFirst BorderPages = "notFirst" // all but the first
)

// Border is one line of a page border.
//
// Experimental: new in 0.6.
type Border struct {
	// Style is the kind of line; BorderNone means no line. Write leaves
	// out a line with a value that has no constant (the picture borders
	// are not supported).
	Style BorderStyle
	// Width is the line's width in points, 0.25 to 12; 0 means 0.5.
	Width float64
	// Color is RRGGBB hex, "" for automatic.
	Color string
	// Space is the distance from the page's edge or the text (see
	// PageBorders.FromPage) in points, 0 to 31.
	Space float64
}

// BorderStyle is a page border's kind of line, by its Word name in
// ST_Border: "single", "double", "dotted", "dashed", "wave" and so on.
//
// Experimental: new in 0.6.
type BorderStyle string

// Line styles.
//
// Experimental: new in 0.6.
const (
	BorderNone                   BorderStyle = ""                       // no line
	BorderSingle                 BorderStyle = "single"                 // one line
	BorderThick                  BorderStyle = "thick"                  // one thick line
	BorderDouble                 BorderStyle = "double"                 // two lines
	BorderDotted                 BorderStyle = "dotted"                 // dots
	BorderDashed                 BorderStyle = "dashed"                 // dashes
	BorderDotDash                BorderStyle = "dotDash"                // dots and dashes
	BorderDotDotDash             BorderStyle = "dotDotDash"             // two dots and a dash
	BorderTriple                 BorderStyle = "triple"                 // three lines
	BorderThinThickSmallGap      BorderStyle = "thinThickSmallGap"      // a thin and a thick line, small gap
	BorderThickThinSmallGap      BorderStyle = "thickThinSmallGap"      // a thick and a thin line, small gap
	BorderThinThickThinSmallGap  BorderStyle = "thinThickThinSmallGap"  // a thick line between thin ones, small gaps
	BorderThinThickMediumGap     BorderStyle = "thinThickMediumGap"     // a thin and a thick line, medium gap
	BorderThickThinMediumGap     BorderStyle = "thickThinMediumGap"     // a thick and a thin line, medium gap
	BorderThinThickThinMediumGap BorderStyle = "thinThickThinMediumGap" // a thick line between thin ones, medium gaps
	BorderThinThickLargeGap      BorderStyle = "thinThickLargeGap"      // a thin and a thick line, large gap
	BorderThickThinLargeGap      BorderStyle = "thickThinLargeGap"      // a thick and a thin line, large gap
	BorderThinThickThinLargeGap  BorderStyle = "thinThickThinLargeGap"  // a thick line between thin ones, large gaps
	BorderWave                   BorderStyle = "wave"                   // a wavy line
	BorderDoubleWave             BorderStyle = "doubleWave"             // two wavy lines
	BorderDashSmallGap           BorderStyle = "dashSmallGap"           // dashes with small gaps
	BorderDashDotStroked         BorderStyle = "dashDotStroked"         // a line of slanted strokes
	BorderThreeDEmboss           BorderStyle = "threeDEmboss"           // raised in relief
	BorderThreeDEngrave          BorderStyle = "threeDEngrave"          // cut in relief
	BorderOutset                 BorderStyle = "outset"                 // raised
	BorderInset                  BorderStyle = "inset"                  // sunken
)

// HeaderFooter holds the three kinds of header (or footer) a section can
// show. Read resolves Word's inheritance (a section without its own
// header of a kind uses the previous section's), so each section carries
// the blocks in effect; sections that share a header share its blocks,
// which must not be modified.
//
// Word has no comments, footnotes or endnotes in headers and footers:
// Write leaves the comment markers and note references of runs there out,
// and writes the text around them. The comments and notes themselves stay
// in the document.
//
// Default is shown on every page that First or Even does not cover; nil
// means none. First, when not nil, is the first page's (the section has a
// distinct first page; empty means a blank one). Even, when not nil, is
// the even pages' (the document uses different odd and even headers; odd
// pages show Default).
//
// Experimental: new in 0.3.
type HeaderFooter struct {
	Default, First, Even []Block
}

// PageSetup is a section's page. Lengths are in points.
//
// Experimental: new in 0.3.
type PageSetup struct {
	// Size is the page as it appears: wider than tall when Landscape.
	// Zero, when writing, means Document.PageSize (or Letter).
	Size PageSize
	// Landscape marks a page turned sideways.
	Landscape bool
	// Margins are the page margins. All zero, when writing, means
	// Document.Margins on every side (or 1 inch), except in a section
	// read from a file that has all of them 0, which keeps them.
	Margins PageMargins
	// Header and Footer are the distances of the header from the top
	// edge and of the footer from the bottom edge. Zero, when writing,
	// means 35.4 points (0.49 inch, Word's default), except in a section
	// read from a file that has 0, which keeps it.
	Header, Footer float64

	// The file read had 0 for these, so a zero above is not the default.
	zeroMargins, zeroHeader, zeroFooter bool
}

// margins returns the margins to write, def on every side where none are
// given.
func (p *PageSetup) margins(def float64) PageMargins {
	if p.Margins == (PageMargins{}) && !p.zeroMargins {
		return PageMargins{Top: def, Right: def, Bottom: def, Left: def}
	}
	return p.Margins.valid()
}

// PageMargins are a page's four margins and its gutter (extra binding
// space on the inside edge), in points. Top and Bottom can be negative:
// Word then keeps the text there even under a taller header or footer.
// Negative Right, Left and Gutter are written as 0.
//
// Experimental: new in 0.3.
type PageMargins struct {
	Top, Right, Bottom, Left, Gutter float64
}

// FieldNames returns the field keywords Read keeps in Run.Field: page and
// section numbers, dates and document properties, which are what headers
// and footers hold.
//
// Experimental: new in 0.3.
func FieldNames() []string { return slices.Clone(fieldNames) }

var fieldNames = []string{
	"PAGE", "NUMPAGES", "SECTION", "SECTIONPAGES", "DATE", "TIME",
	"CREATEDATE", "SAVEDATE", "PRINTDATE", "FILENAME", "AUTHOR", "TITLE",
	"SUBJECT", "NUMWORDS",
}

// fieldInstr returns a field instruction, trimmed, when its keyword is
// one of FieldNames, else "". An instruction over maxFieldInstr bytes
// gives its keyword alone.
func fieldInstr(instr string) string {
	k := fieldKeyword(instr)
	if k == "" {
		return ""
	}
	if instr = strings.TrimSpace(instr); len(instr) > maxFieldInstr {
		return k
	}
	return instr
}

// fieldKeyword returns the keyword of a field instruction, upper-cased,
// when it is one of FieldNames, else "".
func fieldKeyword(instr string) string {
	instr = strings.TrimLeft(instr, " \t\r\n")
	end := strings.IndexAny(instr, " \t\r\n\\")
	if end < 0 {
		end = len(instr)
	}
	k := strings.ToUpper(instr[:end])
	for _, n := range fieldNames {
		if k == n {
			return n
		}
	}
	return ""
}

// FieldKeyword returns the keyword of the run's field instruction,
// upper-cased ("PAGE" for `PAGE \* roman`), or "" when the run is not a
// field of FieldNames.
//
// Experimental: new in 0.3.
func (r Run) FieldKeyword() string { return fieldKeyword(r.Field) }

// maxHdrFtrRefs bounds the header and footer references read from one
// section: three kinds each.
const maxHdrFtrRefs = 6

// maxHdrFtrNodes is the XML nodes all header and footer parts of a
// document may hold together (as one part may).
const maxHdrFtrNodes = 4 << 20

// sectRefs are a section's own header and footer part references by kind
// (0 default, 1 first, 2 even), and its title-page flag.
type sectRefs struct {
	header, footer [3]string
	titlePg        bool
}

func hfKind(typ string) int {
	switch typ {
	case "first":
		return 1
	case "even":
		return 2
	}
	return 0
}

// section reads a sectPr element of a part with the given relationships.
func (rd *reader) section(sp *elem, rels map[string]opc.Rel) *Section {
	s := &Section{}
	// "nextPage" is not kept: it is the zero value.
	if t := sp.child("type"); t != nil && sectionBreaks[SectionBreak(t.attr("val"))] {
		s.Break = SectionBreak(t.attr("val"))
	}
	if sz := sp.child("pgSz"); sz != nil {
		w := twipAttr(sz, "w")
		h := twipAttr(sz, "h")
		s.Page.Size = PageSize{w, h}
		s.Page.Landscape = sz.attr("orient") == "landscape"
	}
	if m := sp.child("pgMar"); m != nil {
		s.Page.Margins = PageMargins{
			Top: signedTwipAttr(m, "top"), Right: twipAttr(m, "right"),
			Bottom: signedTwipAttr(m, "bottom"), Left: twipAttr(m, "left"),
			Gutter: twipAttr(m, "gutter"),
		}
		s.Page.Header = twipAttr(m, "header")
		s.Page.Footer = twipAttr(m, "footer")
		zero := func(name string) bool {
			v, err := strconv.ParseFloat(m.attr(name), 64)
			return err == nil && v == 0
		}
		s.Page.zeroHeader, s.Page.zeroFooter = zero("header"), zero("footer")
		s.Page.zeroMargins = zero("top") && zero("right") && zero("bottom") && zero("left") &&
			s.Page.Margins == (PageMargins{}) // a gutter counts too
	}
	s.Borders = readBorders(sp.child("pgBorders"))
	s.Columns = readColumns(sp.child("cols"))
	var refs sectRefs
	n := 0
	for _, k := range sp.kids {
		if k.name != "headerReference" && k.name != "footerReference" {
			continue
		}
		if n++; n > maxHdrFtrRefs {
			break
		}
		rel, ok := rels[k.attrNS("relationships", "id")]
		if !ok || rel.External {
			continue
		}
		if k.name == "headerReference" {
			refs.header[hfKind(k.attr("type"))] = rel.Target
		} else {
			refs.footer[hfKind(k.attr("type"))] = rel.Target
		}
	}
	if v, ok := on(sp.child("titlePg")); ok && v {
		refs.titlePg = true
	}
	rd.sections = append(rd.sections, s)
	rd.secRefs = append(rd.secRefs, refs)
	return s
}

// twipAttr reads a twips attribute as points; negative and odd values
// read as 0.
func twipAttr(e *elem, name string) float64 {
	v, err := strconv.ParseFloat(e.attr(name), 64)
	if err != nil || v < 0 || v > 1e7 {
		return 0
	}
	return v / 20
}

// signedTwipAttr is twipAttr keeping the sign: Word's top and bottom
// margins are negative for a margin the header does not push down.
func signedTwipAttr(e *elem, name string) float64 {
	v, err := strconv.ParseFloat(e.attr(name), 64)
	if err != nil || v < -1e7 || v > 1e7 {
		return 0
	}
	return v / 20
}

// sectionBreaks are the section breaks a file names: all but the default.
var sectionBreaks = map[SectionBreak]bool{BreakContinuous: true, BreakEvenPage: true, BreakOddPage: true, BreakNextColumn: true}

// resolveSections fills each section's headers and footers in document
// order, applying Word's inheritance between sections.
func (rd *reader) resolveSections(evenOdd bool) {
	var hdr, ftr [3]string
	for i, s := range rd.sections {
		r := rd.secRefs[i]
		for k := 0; k < 3; k++ {
			if r.header[k] != "" {
				hdr[k] = r.header[k]
			}
			if r.footer[k] != "" {
				ftr[k] = r.footer[k]
			}
		}
		s.Header = rd.hdrFtr(hdr, r.titlePg, evenOdd)
		s.Footer = rd.hdrFtr(ftr, r.titlePg, evenOdd)
	}
}

func (rd *reader) hdrFtr(parts [3]string, titlePg, evenOdd bool) HeaderFooter {
	var hf HeaderFooter
	hf.Default = rd.hdrFtrPart(parts[0])
	if titlePg {
		hf.First = rd.hdrFtrPart(parts[1])
		if hf.First == nil {
			hf.First = []Block{}
		}
	}
	if evenOdd {
		hf.Even = rd.hdrFtrPart(parts[2])
		if hf.Even == nil {
			hf.Even = []Block{}
		}
	}
	return hf
}

// hdrFtrPart reads a header or footer part once; later calls share its
// blocks. A part that cannot be read gives nil.
func (rd *reader) hdrFtrPart(part string) []Block {
	if part == "" {
		return nil
	}
	key := strings.ToLower(opc.Clean(part))
	if b, ok := rd.hdrFtrCache[key]; ok {
		return b
	}
	if rd.hdrFtrCache == nil {
		rd.hdrFtrCache = map[string][]Block{}
		rd.hfNodes = maxHdrFtrNodes
	}
	rd.hdrFtrCache[key] = nil
	// All header and footer parts share one budget of XML bytes and one
	// of nodes, so many large parts cannot multiply what one part may use.
	size := rd.pkg.Inflation(part) + rd.pkg.RelsInflation(part)
	if size > rd.hfBytes || size < 0 {
		return nil
	}
	rd.hfBytes -= size
	root, err := rd.treeBudget(part, &rd.hfNodes)
	if err != nil {
		return nil
	}
	var top *elem
	for _, k := range root.kids {
		if k.name == "hdr" || k.name == "ftr" {
			top = k
		}
	}
	if top == nil {
		return nil
	}
	rels, _ := rd.pkg.Rels(part)
	relMap := map[string]opc.Rel{}
	for _, r := range rels {
		relMap[r.ID] = r
	}
	blocks := rd.blocks(top, relMap)
	if blocks == nil {
		blocks = []Block{}
	}
	rd.hdrFtrCache[key] = blocks
	return blocks
}

// readEvenOdd reports the settings part's evenAndOddHeaders flag.
func (rd *reader) readEvenOdd(part string) bool {
	root, err := rd.tree(part)
	if err != nil {
		return false
	}
	v, ok := on(root.path("settings", "evenAndOddHeaders"))
	return ok && v
}

// Writing.

const (
	ctHeader = "application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"
	ctFooter = "application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"
)

// hfPart is a header or footer part to write.
type hfPart struct {
	name, ct string
	data     []byte
}

// hfKey identifies a header or footer's blocks, so sections that share
// them (as Read returns them) share one part.
type hfKey struct {
	first *Block
	n     int
	ftr   bool
}

func hfKeyOf(blocks []Block, ftr bool) hfKey {
	key := hfKey{n: len(blocks), ftr: ftr}
	if len(blocks) > 0 {
		key.first = &blocks[0]
	}
	return key
}

// hfWidths returns, for each header and footer part, the narrowest text
// width of the sections that use it. A page that its margins cover does
// not count.
func (dw *docWriter) hfWidths(last *Section) map[hfKey]float64 {
	ws := map[hfKey]float64{}
	add := func(s *Section) {
		w := dw.sectionTextWidth(s)
		if w <= 0 {
			return
		}
		for f, hf := range [2]HeaderFooter{s.Header, s.Footer} {
			for _, blocks := range [3][]Block{hf.Default, hf.First, hf.Even} {
				k := hfKeyOf(blocks, f == 1)
				if old, ok := ws[k]; !ok || w < old {
					ws[k] = w
				}
			}
		}
	}
	for _, bl := range dw.doc.Blocks {
		if p, ok := bl.(*Paragraph); ok && p.SectionEnd != nil {
			add(p.SectionEnd)
		}
	}
	if last != nil {
		add(last)
	}
	return ws
}

// sectPr writes a section's properties. The page falls back to the
// writer's defaults where the section leaves it zero.
func (dw *docWriter) sectPr(b *bytes.Buffer, s *Section) {
	b.WriteString("<w:sectPr>")
	titlePg := s.Header.First != nil || s.Footer.First != nil
	for f, hf := range [2]HeaderFooter{s.Header, s.Footer} {
		ftr := f == 1
		parts := [3][]Block{hf.Default, hf.First, hf.Even}
		// Word inherits a missing reference from the section before,
		// and titlePg and evenAndOddHeaders are shared by headers and
		// footers (and evenAndOddHeaders by all sections): write what
		// the model means. A nil First or Even shows Default; a nil
		// Default shows nothing.
		if titlePg && parts[1] == nil {
			parts[1] = parts[0]
		}
		if dw.evenOdd && parts[2] == nil {
			parts[2] = parts[0]
		}
		for k, blocks := range parts {
			if blocks == nil && dw.hfWritten[f][k] {
				blocks = []Block{}
			}
			if blocks == nil {
				continue
			}
			dw.hfWritten[f][k] = true
			tag := "header"
			if ftr {
				tag = "footer"
			}
			fmt.Fprintf(b, `<w:%sReference w:type="%s" r:id="%s"/>`, tag, [3]string{"default", "first", "even"}[k], dw.hfRef(blocks, ftr))
		}
	}
	size := s.Page.Size
	if size.Width <= 0 || size.Height <= 0 {
		size = dw.page
		if s.Page.Landscape && size.Height > size.Width {
			size.Width, size.Height = size.Height, size.Width
		}
	}
	orient := ""
	if s.Page.Landscape {
		orient = ` w:orient="landscape"`
	}
	m := s.Page.margins(dw.margin)
	hd, ft := twips(s.Page.Header), twips(s.Page.Footer)
	if hd < 0 || hd == 0 && !s.Page.zeroHeader {
		hd = 708
	}
	if ft < 0 || ft == 0 && !s.Page.zeroFooter {
		ft = 708
	}
	// The break type follows the references, before pgSz.
	if sectionBreaks[s.Break] {
		b.WriteString(`<w:type w:val="` + string(s.Break) + `"/>`)
	}
	fmt.Fprintf(b, `<w:pgSz w:w="%d" w:h="%d"%s/><w:pgMar w:top="%d" w:right="%d" w:bottom="%d" w:left="%d" w:header="%d" w:footer="%d" w:gutter="%d"/>`,
		twips(size.Width), twips(size.Height), orient,
		twips(m.Top), twips(m.Right), twips(m.Bottom), twips(m.Left), hd, ft, twips(m.Gutter))
	writeBorders(b, s.Borders)
	writeColumns(b, s.Columns)
	if titlePg {
		b.WriteString("<w:titlePg/>")
	}
	b.WriteString("</w:sectPr>")
}

// valid returns m with negative right, left and gutter margins, which
// the file format does not have, as 0.
func (m PageMargins) valid() PageMargins {
	m.Right, m.Left, m.Gutter = max(m.Right, 0), max(m.Left, 0), max(m.Gutter, 0)
	return m
}

// hfRef returns the relationship ID, from the main part, of the part
// holding blocks, writing the part the first time, with its tables and
// images fitted to the narrowest text area of the sections that share it.
func (dw *docWriter) hfRef(blocks []Block, ftr bool) string {
	key := hfKeyOf(blocks, ftr)
	if id, ok := dw.hfIDs[key]; ok {
		return id
	}
	if dw.hfIDs == nil {
		dw.hfIDs = map[hfKey]string{}
	}
	kind, ct := "header", ctHeader
	if ftr {
		kind, ct = "footer", ctFooter
	}
	name := fmt.Sprintf("word/%s%d.xml", kind, len(dw.hfParts)+1)
	tag := "hdr"
	if ftr {
		tag = "ftr"
	}
	var b bytes.Buffer
	b.WriteString(xmlHead + `<w:` + tag + ` ` + nsDecl + `>`)
	saved, savedMarks, savedW := dw.part, dw.noMarks, dw.textW
	dw.part, dw.noMarks = name, true
	if width := dw.hfWidth[key]; width > 0 {
		dw.textW = width
	}
	dw.blocks(&b, blocks)
	dw.part, dw.noMarks, dw.textW = saved, savedMarks, savedW
	if len(blocks) == 0 {
		b.WriteString("<w:p/>")
	} else if _, ok := blocks[len(blocks)-1].(*Table); ok {
		b.WriteString("<w:p/>") // a header must end with a paragraph
	}
	b.WriteString(`</w:` + tag + `>`)
	dw.hfParts = append(dw.hfParts, hfPart{name, ct, b.Bytes()})
	id := dw.pkg.AddRel("word/document.xml", relBase+kind, name, false)
	dw.hfIDs[key] = id
	return id
}

// lastSection returns the section to write at the end of the body. When
// PageSize or Margins is set and differs from the section's page (Read
// makes them equal), it wins, so code written for 0.2 that changes them
// on a document it read still changes the page.
func (d *Document) lastSection() *Section {
	s := d.Section
	if s == nil {
		return nil
	}
	size := d.PageSize.Width > 0 && d.PageSize.Height > 0 && d.PageSize != s.Page.Size
	margin := d.Margins > 0 && d.Margins != s.Page.Margins.Left
	if !size && !margin {
		return s
	}
	c := *s
	if size {
		c.Page.Size = d.PageSize
		c.Page.Landscape = d.PageSize.Width > d.PageSize.Height
	}
	if margin {
		m := d.Margins
		c.Page.Margins = PageMargins{Top: m, Right: m, Bottom: m, Left: m, Gutter: c.Page.Margins.Gutter}
	}
	return &c
}

// usesEvenOdd reports whether any section has even-page headers or
// footers.
func (d *Document) usesEvenOdd() bool {
	even := func(s *Section) bool {
		return s != nil && (s.Header.Even != nil || s.Footer.Even != nil)
	}
	if even(d.Section) {
		return true
	}
	for _, bl := range d.Blocks {
		if p, ok := bl.(*Paragraph); ok && even(p.SectionEnd) {
			return true
		}
	}
	return false
}

// maxColumns is the most columns Word takes in a section.
const maxColumns = 45

// borderStyles are the line styles of ST_Border; the others are pictures.
var borderStyles = map[BorderStyle]bool{
	BorderSingle:                 true,
	BorderThick:                  true,
	BorderDouble:                 true,
	BorderDotted:                 true,
	BorderDashed:                 true,
	BorderDotDash:                true,
	BorderDotDotDash:             true,
	BorderTriple:                 true,
	BorderThinThickSmallGap:      true,
	BorderThickThinSmallGap:      true,
	BorderThinThickThinSmallGap:  true,
	BorderThinThickMediumGap:     true,
	BorderThickThinMediumGap:     true,
	BorderThinThickThinMediumGap: true,
	BorderThinThickLargeGap:      true,
	BorderThickThinLargeGap:      true,
	BorderThinThickThinLargeGap:  true,
	BorderWave:                   true,
	BorderDoubleWave:             true,
	BorderDashSmallGap:           true,
	BorderDashDotStroked:         true,
	BorderThreeDEmboss:           true,
	BorderThreeDEngrave:          true,
	BorderOutset:                 true,
	BorderInset:                  true,
}

// clampPt returns v within lo and hi; NaN gives lo.
func clampPt(v, lo, hi float64) float64 {
	if !(v > lo) {
		return lo
	}
	return min(v, hi)
}

// columnList returns the unequal columns to write, nil when the columns
// are equal.
func (c Columns) columnList() []Column {
	if len(c.Widths) < 2 {
		return nil
	}
	return c.Widths[:min(len(c.Widths), maxColumns)]
}

// spacing is the gap between equal columns.
func (c Columns) spacing() float64 {
	switch {
	case c.NoSpace:
		return 0
	case c.Space == 0:
		return 36
	}
	return clampPt(c.Space, 0, 1584)
}

// width is the narrowest column's width in a text area textW wide: what has
// no width of its own, as a table, would else run over the next column.
func (c Columns) width(textW float64) float64 {
	if list := c.columnList(); list != nil {
		w := textW
		for _, col := range list {
			if col.Width > 0 {
				w = min(w, col.Width)
			}
		}
		return w
	}
	n := min(c.Count, maxColumns)
	if n < 2 {
		return textW
	}
	if w := (textW - float64(n-1)*c.spacing()) / float64(n); w > 0 {
		return w
	}
	return textW / float64(n)
}

// widest is the widest column's width, the limit for a picture: shrinking
// one that fits its column is worse than one overflowing a narrower column.
func (c Columns) widest(textW float64) float64 {
	w := 0.0
	for _, col := range c.columnList() {
		if col.Width > w {
			w = col.Width
		}
	}
	if w > 0 {
		return min(w, textW)
	}
	return c.width(textW)
}

// multi reports more than one column.
func (c Columns) multi() bool { return c.Count > 1 || len(c.Widths) > 1 }

func writeColumns(b *bytes.Buffer, c Columns) {
	if !c.multi() {
		return
	}
	sep := ""
	if c.Line {
		sep = ` w:sep="1"`
	}
	if list := c.columnList(); list != nil {
		fmt.Fprintf(b, `<w:cols w:num="%d"%s w:equalWidth="0">`, len(list), sep)
		for i, col := range list {
			fmt.Fprintf(b, `<w:col w:w="%d"`, twips(clampPt(col.Width, 1, 1584)))
			if i < len(list)-1 {
				fmt.Fprintf(b, ` w:space="%d"`, twips(clampPt(col.Space, 0, 1584)))
			}
			b.WriteString("/>")
		}
		b.WriteString("</w:cols>")
		return
	}
	if c.Count < 2 {
		return
	}
	fmt.Fprintf(b, `<w:cols w:num="%d" w:space="%d"%s/>`, min(c.Count, maxColumns), twips(c.spacing()), sep)
}

func readColumns(e *elem) Columns {
	var c Columns
	if e == nil {
		return c
	}
	line := xmlTrue(e.attr("sep"))
	if v := e.attr("equalWidth"); v != "" && !xmlTrue(v) {
		for _, k := range e.kids {
			if k.name == "col" && len(c.Widths) < maxColumns {
				c.Widths = append(c.Widths, Column{Width: twipAttr(k, "w"), Space: twipAttr(k, "space")})
			}
		}
		if len(c.Widths) < 2 {
			return Columns{}
		}
		c.Line = line
		return c
	}
	n, err := strconv.Atoi(e.attr("num"))
	if err != nil || n < 2 {
		return c
	}
	c.Count, c.Line = min(n, maxColumns), line
	c.Space = 36
	if v := e.attr("space"); v != "" {
		c.Space = twipAttr(e, "space")
		c.NoSpace = c.Space == 0
	}
	return c
}

func writeBorders(b *bytes.Buffer, p PageBorders) {
	var lines strings.Builder
	for i, br := range [4]Border{p.Top, p.Left, p.Bottom, p.Right} {
		if !borderStyles[br.Style] {
			continue
		}
		width := br.Width
		if width == 0 {
			width = 0.5
		}
		color := "auto"
		if c := strings.TrimPrefix(br.Color, "#"); len(c) == 6 && isHex(c) {
			color = strings.ToUpper(c)
		}
		fmt.Fprintf(&lines, `<w:%s w:val="%s" w:sz="%d" w:space="%d" w:color="%s"/>`,
			[4]string{"top", "left", "bottom", "right"}[i], br.Style,
			int(math.Round(clampPt(width, 0.25, 12)*8)), int(math.Round(clampPt(br.Space, 0, 31))), color)
	}
	if lines.Len() == 0 {
		return
	}
	b.WriteString("<w:pgBorders")
	switch p.Pages {
	case PagesFirst:
		b.WriteString(` w:display="firstPage"`)
	case PagesNotFirst:
		b.WriteString(` w:display="notFirstPage"`)
	}
	if p.FromPage {
		b.WriteString(` w:offsetFrom="page"`)
	}
	b.WriteString(">" + lines.String() + "</w:pgBorders>")
}

func readBorders(e *elem) PageBorders {
	var p PageBorders
	if e == nil {
		return p
	}
	line := func(name string) Border {
		k := e.child(name)
		if k == nil || !borderStyles[BorderStyle(k.attr("val"))] {
			return Border{}
		}
		br := Border{Style: BorderStyle(k.attr("val"))}
		if v, err := strconv.ParseFloat(k.attr("sz"), 64); err == nil && v > 0 {
			br.Width = clampPt(v/8, 0.25, 12)
		}
		if v, err := strconv.ParseFloat(k.attr("space"), 64); err == nil && v > 0 {
			br.Space = clampPt(v, 0, 31)
		}
		if c := k.attr("color"); len(c) == 6 && isHex(c) {
			br.Color = c
		}
		return br
	}
	p.Top, p.Left, p.Bottom, p.Right = line("top"), line("left"), line("bottom"), line("right")
	if p.Top == (Border{}) && p.Left == (Border{}) && p.Bottom == (Border{}) && p.Right == (Border{}) {
		return PageBorders{}
	}
	p.FromPage = e.attr("offsetFrom") == "page"
	switch e.attr("display") {
	case "firstPage":
		p.Pages = PagesFirst
	case "notFirstPage":
		p.Pages = PagesNotFirst
	}
	return p
}
