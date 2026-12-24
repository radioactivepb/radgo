package docx

import (
	"bytes"
	"fmt"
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
	// Break is how the section starts: "" on a new page, or
	// "continuous", "evenPage", "oddPage" or "nextColumn" (Word's
	// section break types). Write ignores other values.
	Break string
}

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
	// Document.Margins on every side (or 1 inch).
	Margins PageMargins
	// Header and Footer are the distances of the header from the top
	// edge and of the footer from the bottom edge. Zero, when writing,
	// means 35.4 points (0.49 inch, Word's default).
	Header, Footer float64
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
	if t := sp.child("type"); t != nil && sectionBreaks[t.attr("val")] {
		s.Break = t.attr("val")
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
	}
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

// sectionBreaks are the section break types Section.Break takes.
var sectionBreaks = map[string]bool{"continuous": true, "evenPage": true, "oddPage": true, "nextColumn": true}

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
	// All header and footer parts share one node budget, so many
	// large parts cannot multiply what one part may use.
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
	m := s.Page.Margins
	if m == (PageMargins{}) {
		m = PageMargins{Top: dw.margin, Right: dw.margin, Bottom: dw.margin, Left: dw.margin}
	}
	m = m.valid()
	hd, ft := twips(s.Page.Header), twips(s.Page.Footer)
	if hd <= 0 {
		hd = 708
	}
	if ft <= 0 {
		ft = 708
	}
	// The break type follows the references, before pgSz.
	if sectionBreaks[s.Break] {
		b.WriteString(`<w:type w:val="` + s.Break + `"/>`)
	}
	fmt.Fprintf(b, `<w:pgSz w:w="%d" w:h="%d"%s/><w:pgMar w:top="%d" w:right="%d" w:bottom="%d" w:left="%d" w:header="%d" w:footer="%d" w:gutter="%d"/>`,
		twips(size.Width), twips(size.Height), orient,
		twips(m.Top), twips(m.Right), twips(m.Bottom), twips(m.Left), hd, ft, twips(m.Gutter))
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
