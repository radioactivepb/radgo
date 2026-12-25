package odf

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // image sizes for pictures without one
	_ "image/jpeg"
	_ "image/png"
	"io"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/doc/internal/pagehook"
)

// maxWriteDepth bounds the nesting of tables, notes and text boxes
// WriteText follows; deeper content is left out.
const maxWriteDepth = 32

// WriteText writes d as an OpenDocument text file (.odt): paragraphs
// with their styles, headings and alignment; run formatting (bold,
// italic, underline, strike, superscript, subscript, font, colour,
// highlight, code); lists with their nesting, numbering and start
// values; tables with header rows and merged cells; links; images;
// footnotes and endnotes; page size and margins; headers and footers;
// comments, as annotations; and the document properties. Page-number
// and page-count fields become ODF fields; other fields are written as
// their text. A page break starts a new paragraph on a new page.
//
// The page, headers and footers are those of the last section
// (Document.Section); earlier sections are not written. Left out, as
// ReadText does not read them: table styles, columns and page borders
// (docx.Section). Comments that no run
// marks are left out, but for replies, which go with their thread's
// first comment when a run marks that one. A reply (docx.Comment.Parent) and a resolved comment
// (Done) are written as LibreOffice writes them, in its extension
// attributes; a reply to a reply answers the thread's first comment, as
// in Word. ODF comments hold paragraphs and lists only, so
// headings in one are written as paragraphs and a table's cells as
// paragraphs in turn, and headers and footers hold no comments or
// notes. Text-box content is written as ordinary paragraphs after the
// paragraph that anchors it. A paragraph style that is not a heading is
// written as a named style of that name, with no formatting of its own.
//
// A picture whose name an earlier one has is given a number after it, as
// LibreOffice can drop one of two pictures with one name.
//
// Images whose size is 0 are shown at their pixel size at 96 dpi;
// those that are not PNG, JPEG or GIF and have no size are 1 inch
// square.
func WriteText(w io.Writer, d *docx.Document) error {
	tw, body, err := writeTextParts(d, false)
	if err != nil {
		return err
	}
	master := tw.master()

	var c strings.Builder
	c.WriteString(xmlHeader)
	c.WriteString(`<office:document-content ` + xmlns + ` office:version="1.3">`)
	c.WriteString(tw.fontDecls())
	c.WriteString(`<office:automatic-styles>`)
	c.WriteString(tw.auto.String())
	tw.listStyleXML(&c)
	c.WriteString(`</office:automatic-styles><office:body><office:text>`)
	c.WriteString(body)
	c.WriteString(`</office:text></office:body></office:document-content>`)

	var st strings.Builder
	st.WriteString(xmlHeader)
	st.WriteString(`<office:document-styles ` + xmlns + ` office:version="1.3">`)
	st.WriteString(tw.fontDecls())
	st.WriteString(tw.commonStyles())
	st.WriteString(`<office:automatic-styles>` + master.auto + `</office:automatic-styles>`)
	st.WriteString(master.pages)
	st.WriteString(`</office:document-styles>`)

	parts := []part{
		{"content.xml", "text/xml", []byte(c.String())},
		{"styles.xml", "text/xml", []byte(st.String())},
		{"meta.xml", "text/xml", tw.meta()},
	}
	parts = append(parts, tw.pictures...)
	return writePackage(w, "application/vnd.oasis.opendocument.text", parts)
}

// writeTextParts writes d's body and returns the writer holding the
// styles it uses. flat is set for a single XML file, which holds images
// inside itself.
func writeTextParts(d *docx.Document, flat bool) (*odtWriter, string, error) {
	if d == nil {
		return nil, "", errors.New("odf: nil document")
	}
	tw := &odtWriter{
		doc:       d,
		flat:      flat,
		partState: partState{textStyles: map[string]string{}, paraStyles: map[string]string{}, listStyles: map[int]*listStyle{}},
		named:     map[string]string{},
		usedNames: map[string]bool{},
		fonts:     map[string]bool{},
		media:     map[[32]byte]string{},

		frameNames: map[string]int{},
	}
	tw.page()
	tw.scanComments(d.Blocks, 0)
	for _, notes := range []map[int][]docx.Block{d.Footnotes, d.Endnotes} {
		for _, blocks := range notes {
			tw.scanComments(blocks, 0)
		}
	}
	tw.threads()
	var body strings.Builder
	tw.blocks(&body, d.Blocks, 0)
	tw.closeList(&body)
	if tw.err != nil {
		return nil, "", tw.err
	}
	return tw, body.String(), nil
}

// masterParts are what styles.xml holds for the page: its automatic
// styles and the master page.
type masterParts struct{ auto, pages string }

// master writes the page layout and the master page with the headers and
// footers of the document's last section. Their automatic styles are
// apart from the body's, with names of their own.
func (tw *odtWriter) master() masterParts {
	var sec docx.Section
	if tw.doc.Section != nil {
		sec = *tw.doc.Section
	}
	body := tw.auto.String()
	bodyState := tw.partState
	tw.partState = partState{prefix: "M", textStyles: map[string]string{}, paraStyles: map[string]string{}, listStyles: map[int]*listStyle{}}
	tw.auto.Reset()
	tw.noMarks = true

	content := func(tag string, blocks []docx.Block) string {
		if blocks == nil {
			return ""
		}
		var b strings.Builder
		tw.listID, tw.items = 0, nil
		tw.blocks(&b, blocks, 0)
		tw.closeList(&b)
		if b.Len() == 0 {
			b.WriteString(`<text:p text:style-name="Standard"/>`)
		}
		return "<style:" + tag + ">" + b.String() + "</style:" + tag + ">"
	}
	side := func(tag string, hf docx.HeaderFooter) string {
		if hf.Default == nil && hf.First == nil && hf.Even == nil {
			return ""
		}
		def := hf.Default
		if def == nil {
			def = []docx.Block{}
		}
		return content(tag, def) + content(tag+"-left", hf.Even) + content(tag+"-first", hf.First)
	}
	header, footer := side("header", sec.Header), side("footer", sec.Footer)

	// In ODF the page's margin reaches to the header, and the header's
	// height and spacing to the text.
	top, bottom := tw.marginT, tw.marginB
	_, zeroHeader, zeroFooter := pagehook.Zeros(&sec.Page)
	distance := func(d, margin float64, zero bool) float64 {
		if !(d > 0) && !(zero && d == 0) {
			d = 35.4
		}
		if d >= margin {
			d = margin / 2
		}
		return d
	}
	var headerStyle, footerStyle string
	if header != "" {
		top = distance(sec.Page.Header, tw.marginT, zeroHeader)
		headerStyle = `<style:header-style><style:header-footer-properties fo:min-height="` + pt(tw.marginT-top) + `" fo:margin-bottom="0pt"/></style:header-style>`
	}
	if footer != "" {
		bottom = distance(sec.Page.Footer, tw.marginB, zeroFooter)
		footerStyle = `<style:footer-style><style:header-footer-properties fo:min-height="` + pt(tw.marginB-bottom) + `" fo:margin-top="0pt"/></style:footer-style>`
	}
	var auto strings.Builder
	auto.WriteString(tw.auto.String())
	tw.listStyleXML(&auto)
	fmt.Fprintf(&auto, `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="%s" fo:page-height="%s" style:print-orientation="%s" fo:margin-top="%s" fo:margin-right="%s" fo:margin-bottom="%s" fo:margin-left="%s"/>%s%s</style:page-layout>`,
		pt(tw.pageW), pt(tw.pageH), map[bool]string{false: "portrait", true: "landscape"}[tw.pageW > tw.pageH], pt(top), pt(tw.marginR), pt(bottom), pt(tw.marginL), headerStyle, footerStyle)

	tw.partState = bodyState
	tw.auto.Reset()
	tw.auto.WriteString(body)
	tw.noMarks = false
	return masterParts{auto.String(), `<office:master-styles><style:master-page style:name="Standard" style:page-layout-name="pm1">` +
		header + footer + `</style:master-page></office:master-styles>`}
}

// commonStyles returns the named styles used. It is called after all
// content has been written.
func (tw *odtWriter) commonStyles() string {
	var b strings.Builder
	b.WriteString(`<office:styles>`)
	b.WriteString(`<style:default-style style:family="paragraph"><style:paragraph-properties fo:margin-top="0pt" fo:margin-bottom="6pt"/><style:text-properties style:font-name="Liberation Serif" fo:font-size="12pt"/></style:default-style>`)
	b.WriteString(`<style:default-style style:family="table"><style:table-properties table:border-model="collapsing"/></style:default-style>`)
	b.WriteString(`<style:style style:name="Standard" style:family="paragraph" style:class="text"/>`)
	for lv := 1; lv <= 9; lv++ {
		if !tw.headings[lv] {
			continue
		}
		fmt.Fprintf(&b, `<style:style style:name="Heading_20_%d" style:display-name="Heading %d" style:family="paragraph" style:parent-style-name="Standard" style:next-style-name="Standard" style:default-outline-level="%d" style:class="text"><style:paragraph-properties fo:margin-top="12pt" fo:margin-bottom="6pt" fo:keep-with-next="always"/><style:text-properties fo:font-size="%s" fo:font-weight="bold"/></style:style>`, lv, lv, lv, headingFont[lv])
	}
	for _, display := range tw.namedOrder {
		n := tw.named[display]
		fmt.Fprintf(&b, `<style:style style:name="%s"`, esc(n))
		if n != display {
			fmt.Fprintf(&b, ` style:display-name="%s"`, esc(display))
		}
		b.WriteString(` style:family="paragraph" style:parent-style-name="Standard" style:class="text"/>`)
	}
	b.WriteString(`</office:styles>`)
	return b.String()
}

type odtWriter struct {
	doc *docx.Document

	pageW, pageH                       float64
	marginT, marginR, marginB, marginL float64
	textW                              float64

	auto strings.Builder // the automatic styles of the part being written
	partState
	named      map[string]string // display name -> style name, for styles.xml
	usedNames  map[string]bool   // the style names in named
	namedOrder []string
	headings   [10]bool // Heading_20_N styles used
	fonts      map[string]bool
	tables     int
	frames     int
	frameNames map[string]int      // names taken, with the last number added to each
	media      map[[32]byte]string // image data hash -> part name
	pictures   []part
	images     map[dataKey]*imageData
	notes      int                // notes written, for their IDs
	noteRefs   map[[2]int]noteRef // by class (0 footnote) and docx ID
	footnotes  int
	endnotes   int

	// flat is set for a single XML file; inline counts the bytes of
	// base64 pictures written into it, and err is why writing cannot go
	// on.
	flat   bool
	inline int
	err    error

	// noMarks is set where there are no comments or notes (headers and
	// footers, comments), and inComment in a comment. ended lists the
	// comments with an end marker, marked those with a start marker,
	// state what was written of each. rootOf and replies are the threads
	// whose first comment is marked.
	noMarks, inComment bool
	ended, marked      map[int]bool
	rootOf             map[int]int
	replies            map[int][]int
	state              map[int]uint8
}

// partState is what belongs to one part's automatic styles: the styles
// of the body and those of headers and footers are apart.
type partState struct {
	prefix     string            // before the names of automatic styles
	textStyles map[string]string // text properties -> T name
	paraStyles map[string]string // parent + properties -> P name
	cells      bool              // the table cell style is written

	// List state: the open top-level list and its depth.
	listID     int
	items      []string // closing tags of the open list items, outermost first
	listStyles map[int]*listStyle
	listOrder  []int
	listSeen   map[int]bool // list IDs that had a list element before
}

// The parts of a comment written.
const (
	annStarted = 1 << iota
	annEnded
)

// scanComments notes which comments have a start and an end marker.
func (tw *odtWriter) scanComments(blocks []docx.Block, depth int) {
	if depth > maxWriteDepth || len(tw.doc.Comments) == 0 {
		return
	}
	for _, blk := range blocks {
		switch x := blk.(type) {
		case *docx.Paragraph:
			if x == nil {
				continue
			}
			for _, r := range x.Runs {
				if r.TextBox != nil {
					tw.scanComments(r.TextBox.Blocks, depth+1)
				}
				if r.CommentStart != 0 {
					if tw.marked == nil {
						tw.marked = map[int]bool{}
					}
					tw.marked[r.CommentStart] = true
				}
				if r.CommentEnd != 0 {
					if tw.ended == nil {
						tw.ended = map[int]bool{}
					}
					tw.ended[r.CommentEnd] = true
				}
			}
		case *docx.Table:
			if x == nil {
				continue
			}
			for _, row := range x.Rows {
				for _, c := range row.Cells {
					tw.scanComments(c.Blocks, depth+1)
				}
			}
		}
	}
}

// threads finds the replies to the marked comments. A Parent that names
// no comment, or leads round in a circle, is ignored.
func (tw *odtWriter) threads() {
	c := tw.doc.Comments
	// roots holds the first comment of each comment's thread, 0 while
	// it is being followed.
	roots := map[int]int{}
	for _, id := range slices.Sorted(maps.Keys(c)) {
		var path []int
		cur, root := id, 0
		for {
			if r, seen := roots[cur]; seen {
				root = r
				break
			}
			roots[cur] = 0
			path = append(path, cur)
			x := c[cur]
			if x == nil || x.Parent == 0 || c[x.Parent] == nil {
				root = cur
				break
			}
			cur = x.Parent
		}
		for _, p := range path {
			roots[p] = root
			if root == 0 || root == p || !tw.marked[root] {
				continue
			}
			if tw.rootOf == nil {
				tw.rootOf, tw.replies = map[int]int{}, map[int][]int{}
			}
			tw.rootOf[p] = root
			tw.replies[root] = append(tw.replies[root], p)
		}
	}
	for _, r := range tw.replies {
		slices.Sort(r)
	}
}

// ranged reports whether a comment's annotation has an end: a reply
// without markers covers the text of the comment it answers.
func (tw *odtWriter) ranged(id int) bool {
	if root := tw.rootOf[id]; root != 0 && !tw.marked[id] {
		return tw.ended[root]
	}
	return tw.ended[id]
}

// commentStart writes the annotation of a comment whose range starts
// here; one without an end is a comment on a point. The replies to it
// that no run marks follow it.
func (tw *odtWriter) commentStart(b *strings.Builder, id, depth int) {
	c := tw.doc.Comments[id]
	if id == 0 || c == nil || tw.noMarks || tw.state[id] != 0 || depth >= maxWriteDepth {
		return
	}
	if tw.state == nil {
		tw.state = map[int]uint8{}
	}
	tw.state[id] = annStarted
	b.WriteString(`<office:annotation`)
	if tw.ranged(id) || len(tw.replies[id]) > 0 {
		fmt.Fprintf(b, ` office:name="__Annotation__%d"`, id)
	}
	if root := tw.rootOf[id]; root != 0 {
		fmt.Fprintf(b, ` loext:parent-name="__Annotation__%d"`, root)
	}
	if c.Done {
		b.WriteString(` loext:resolved="true"`)
	}
	b.WriteString(">")
	if c.Author != "" {
		b.WriteString("<dc:creator>" + esc(c.Author) + "</dc:creator>")
	}
	if !c.Date.IsZero() {
		b.WriteString("<dc:date>" + c.Date.UTC().Format("2006-01-02T15:04:05") + "</dc:date>")
	}
	if c.Initials != "" {
		b.WriteString("<meta:creator-initials>" + esc(c.Initials) + "</meta:creator-initials>")
	}
	saveID, saveItems := tw.listID, tw.items
	tw.listID, tw.items = 0, nil
	tw.noMarks, tw.inComment = true, true
	var cb strings.Builder
	tw.blocks(&cb, c.Blocks, depth+1)
	tw.closeList(&cb)
	tw.noMarks, tw.inComment = false, false
	tw.listID, tw.items = saveID, saveItems
	b.WriteString(cb.String())
	b.WriteString(`</office:annotation>`)
	for _, re := range tw.replies[id] {
		if !tw.marked[re] {
			tw.commentStart(b, re, depth)
		}
	}
}

// commentEnd ends the range of a comment that started.
func (tw *odtWriter) commentEnd(b *strings.Builder, id int) {
	if id == 0 || tw.noMarks || tw.state[id] != annStarted || !tw.ranged(id) {
		return
	}
	tw.state[id] = annStarted | annEnded
	fmt.Fprintf(b, `<office:annotation-end office:name="__Annotation__%d"/>`, id)
	for _, re := range tw.replies[id] {
		if !tw.marked[re] {
			tw.commentEnd(b, re)
		}
	}
}

// noteRef is a note written: its ID and citation.
type noteRef struct{ name, citation string }

// listStyle is the list style written for one docx list ID.
type listStyle struct {
	name    string
	ordered [10]bool
	set     [10]bool
	// headings marks the levels that hold headings (Word's outline
	// numbering), whose numbers show the levels above: 1.2.3.
	headings [10]bool
	// count is the number Word shows on the last item of each level;
	// held marks levels where a list header (which LibreOffice counts)
	// stands in for a missing parent item since that level's last
	// item, so the next item there states its number.
	count [10]int
	held  [10]bool
}

func (tw *odtWriter) page() {
	d := tw.doc
	page := d.PageSize
	if page.Width <= 0 || page.Height <= 0 {
		page = docx.Letter
	}
	m := d.Margins
	if m <= 0 {
		m = 72
	}
	tw.pageW, tw.pageH = page.Width, page.Height
	tw.marginT, tw.marginR, tw.marginB, tw.marginL = m, m, m, m
	// The last section's page, unless PageSize or Margins were set by hand
	// or changed since the document was read, as Document.Write does.
	if s := d.Section; s != nil {
		sizeWins, marginWins := pagehook.Wins(d)
		if !sizeWins {
			if s.Page.Size.Width > 0 && s.Page.Size.Height > 0 {
				tw.pageW, tw.pageH = s.Page.Size.Width, s.Page.Size.Height
			} else if s.Page.Landscape && tw.pageH > tw.pageW {
				tw.pageW, tw.pageH = tw.pageH, tw.pageW
			}
		}
		zero, _, _ := pagehook.Zeros(&s.Page)
		if mg := s.Page.Margins; (mg != (docx.PageMargins{}) || zero) && !marginWins {
			// ODF margins are not negative. Word's top and bottom are
			// negative for a margin of that size the header does not
			// push down.
			tw.marginT, tw.marginR, tw.marginB, tw.marginL = math.Abs(mg.Top), max(mg.Right, 0), math.Abs(mg.Bottom), max(mg.Left+mg.Gutter, 0)
		}
	}
	tw.textW = max(tw.pageW-tw.marginL-tw.marginR, 36)
}

func pt(v float64) string { return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) + "pt" }

func (tw *odtWriter) meta() []byte {
	return metaXML(tw.metaValues())
}

func (tw *odtWriter) metaValues() (title, subject, author, created, modified string) {
	d := tw.doc
	ts := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format("2006-01-02T15:04:05Z")
	}
	return d.Title, d.Subject, d.Author, ts(d.Created), ts(d.Modified)
}

// styleName makes an ODF style name from a display name, encoding the
// characters a name cannot hold as _xx_ (hex), as LibreOffice does.
func styleName(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsLetter(r) || r == '_' || (i > 0 && (unicode.IsDigit(r) || r == '-' || r == '.')) {
			b.WriteRune(r)
			continue
		}
		fmt.Fprintf(&b, "_%x_", r)
	}
	return b.String()
}

// namedStyle returns the style name for a paragraph style, defining it
// in styles.xml.
func (tw *odtWriter) namedStyle(display string) string {
	if n, ok := tw.named[display]; ok {
		return n
	}
	base := styleName(display)
	// Standard, the heading styles and the automatic paragraph styles
	// (P1, P2, ...) are WriteText's own names: a style named like one
	// of them gets a prefix.
	if base == "Standard" || strings.HasPrefix(base, "Heading_20_") || autoName(base) {
		base = "S_" + base
	}
	// Names must stay unique after encoding.
	n := base
	for i := 2; tw.usedNames[n]; i++ {
		n = base + "_" + strconv.Itoa(i)
	}
	tw.usedNames[n] = true
	tw.named[display] = n
	tw.namedOrder = append(tw.namedOrder, display)
	return n
}

// autoName reports a name of the form WriteText gives automatic
// paragraph styles.
func autoName(n string) bool {
	n = strings.TrimPrefix(n, "M")
	if len(n) < 2 || n[0] != 'P' {
		return false
	}
	for _, r := range n[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// headingFont is the size of each heading level.
var headingFont = [10]string{"", "20pt", "16pt", "14pt", "13pt", "12pt", "12pt", "11pt", "11pt", "11pt"}

func (tw *odtWriter) fontDecls() string {
	fonts := []string{"Liberation Serif"}
	for f := range tw.fonts {
		if f != "Liberation Serif" {
			fonts = append(fonts, f)
		}
	}
	sort.Strings(fonts[1:])
	var b strings.Builder
	b.WriteString(`<office:font-face-decls>`)
	for _, f := range fonts {
		// The family is a CSS font name, quoted.
		q, fam := "&apos;", f
		if strings.Contains(f, "'") {
			q, fam = "&quot;", strings.ReplaceAll(f, `"`, "")
		}
		fmt.Fprintf(&b, `<style:font-face style:name="%s" svg:font-family="%s%s%s"/>`, esc(f), q, esc(fam), q)
	}
	b.WriteString(`</office:font-face-decls>`)
	return b.String()
}

func (tw *odtWriter) blocks(b *strings.Builder, blocks []docx.Block, depth int) {
	for _, blk := range blocks {
		switch x := blk.(type) {
		case *docx.Paragraph:
			if x == nil {
				continue
			}
			tw.paragraph(b, x, depth)
		case *docx.Table:
			if x == nil || depth >= maxWriteDepth {
				continue
			}
			if tw.inComment {
				// A comment holds no tables: the cells follow each other.
				for _, row := range x.Rows {
					for _, c := range row.Cells {
						tw.blocks(b, c.Blocks, depth+1)
					}
				}
				continue
			}
			tw.closeList(b)
			tw.table(b, x, depth+1)
		}
	}
}

// paraStyle returns the automatic paragraph style for a parent style
// with alignment or a page break before, or the parent itself.
func (tw *odtWriter) paraStyle(parent, align string, breakBefore bool) string {
	var props string
	switch align {
	case "left":
		props = ` fo:text-align="start"`
	case "right":
		props = ` fo:text-align="end"`
	case "center":
		props = ` fo:text-align="center"`
	case "both":
		props = ` fo:text-align="justify"`
	}
	if breakBefore {
		props += ` fo:break-before="page"`
	}
	if props == "" {
		return parent
	}
	key := parent + "|" + props
	if n, ok := tw.paraStyles[key]; ok {
		return n
	}
	n := tw.prefix + "P" + strconv.Itoa(len(tw.paraStyles)+1)
	fmt.Fprintf(&tw.auto, `<style:style style:name="%s" style:family="paragraph" style:parent-style-name="%s"><style:paragraph-properties%s/></style:style>`, n, esc(parent), props)
	tw.paraStyles[key] = n
	return n
}

func (tw *odtWriter) paragraph(b *strings.Builder, p *docx.Paragraph, depth int) {
	parent := "Standard"
	heading := min(max(p.Heading, 0), 9)
	switch lv := headingStyleLevel(p.Style); {
	case p.Style == "Standard":
		// WriteText's own default style, as ReadText reports it.
	case lv > 0:
		// A heading style is WriteText's own. The paragraph is a
		// heading: of its own Heading level when set, else the style's.
		parent = "Heading_20_" + strconv.Itoa(lv)
		tw.headings[lv] = true
		if heading == 0 {
			heading = lv
		}
	case p.Style != "":
		parent = tw.namedStyle(p.Style)
	case heading > 0:
		parent = "Heading_20_" + strconv.Itoa(heading)
		tw.headings[heading] = true
	}
	if tw.inComment {
		heading = 0 // a comment holds no headings
	}
	// A heading can be a list item too (Word's numbered headings);
	// ReadText reads it as a heading without the list.
	if p.List != nil {
		tw.listItem(b, p.List, heading > 0)
	} else {
		tw.closeList(b)
	}
	// A page break run splits the paragraph: the rest starts on a new
	// page.
	runs := p.Runs
	var boxes []*docx.TextBox
	breakBefore := false
	for {
		cut := len(runs)
		for i, r := range runs {
			if r.PageBreak {
				cut = i
				break
			}
		}
		style := tw.paraStyle(parent, p.Align, breakBefore)
		tag := "text:p"
		if heading > 0 {
			tag = "text:h"
		}
		b.WriteString("<" + tag + ` text:style-name="` + esc(style) + `"`)
		if heading > 0 {
			fmt.Fprintf(b, ` text:outline-level="%d"`, heading)
		}
		b.WriteString(">")
		// Runs are written relative to the heading styles' bold.
		boxes = append(boxes, tw.runs(b, runs[:cut], strings.HasPrefix(parent, "Heading_20_"), depth)...)
		b.WriteString("</" + tag + ">")
		if cut == len(runs) {
			break
		}
		runs, breakBefore = runs[cut+1:], true
		if p.List != nil {
			// The rest is a paragraph after the list.
			tw.closeList(b)
		}
	}
	if depth < maxWriteDepth {
		for _, tb := range boxes {
			tw.blocks(b, tb.Blocks, depth+1)
		}
	}
}

// headingStyleLevel returns N for a heading style name ("Heading N",
// "HeadingN", any case), else 0.
func headingStyleLevel(style string) int {
	s := strings.ToLower(strings.ReplaceAll(style, " ", ""))
	if len(s) == 8 && strings.HasPrefix(s, "heading") && s[7] >= '1' && s[7] <= '9' {
		return int(s[7] - '0')
	}
	return 0
}

// textStyle returns the automatic text style for a run's formatting
// (relative to a heading's bold), or "" for none.
func (tw *odtWriter) textStyle(r docx.Run, heading bool) string {
	var p strings.Builder
	if r.Bold != heading {
		if r.Bold {
			p.WriteString(` fo:font-weight="bold"`)
		} else {
			p.WriteString(` fo:font-weight="normal"`)
		}
	}
	if r.Italic {
		p.WriteString(` fo:font-style="italic"`)
	}
	if r.Underline {
		p.WriteString(` style:text-underline-style="solid" style:text-underline-width="auto" style:text-underline-color="font-color"`)
	}
	if r.Strike {
		p.WriteString(` style:text-line-through-style="solid"`)
	}
	switch {
	case r.Superscript:
		p.WriteString(` style:text-position="super 58%"`)
	case r.Subscript:
		p.WriteString(` style:text-position="sub 58%"`)
	}
	font := r.Font
	if font == "" && r.Code {
		font = "Liberation Mono"
	}
	if font != "" {
		tw.fonts[font] = true
		p.WriteString(` style:font-name="` + esc(font) + `"`)
	}
	if c := r.Color; isHex6(c) {
		p.WriteString(` fo:color="#` + strings.ToLower(c) + `"`)
	}
	if h, ok := highlightHex[strings.ToLower(r.Highlight)]; ok {
		p.WriteString(` fo:background-color="#` + h + `"`)
	}
	props := p.String()
	if props == "" {
		return ""
	}
	if n, ok := tw.textStyles[props]; ok {
		return n
	}
	n := tw.prefix + "T" + strconv.Itoa(len(tw.textStyles)+1)
	fmt.Fprintf(&tw.auto, `<style:style style:name="%s" style:family="text"><style:text-properties%s/></style:style>`, n, props)
	tw.textStyles[props] = n
	return n
}

func isHex6(s string) bool {
	if len(s) != 6 {
		return false
	}
	_, err := strconv.ParseUint(s, 16, 32)
	return err == nil
}

// highlightHex maps Word's highlight colour names to RGB.
var highlightHex = map[string]string{
	"yellow": "ffff00", "green": "00ff00", "cyan": "00ffff", "magenta": "ff00ff", "blue": "0000ff", "red": "ff0000",
	"darkblue": "000080", "darkcyan": "008080", "darkgreen": "008000", "darkmagenta": "800080", "darkred": "800000",
	"darkyellow": "808000", "darkgray": "808080", "lightgray": "c0c0c0", "black": "000000", "white": "ffffff",
}

// runs writes a paragraph's runs and returns the text boxes anchored in
// them.
func (tw *odtWriter) runs(b *strings.Builder, runs []docx.Run, heading bool, depth int) []*docx.TextBox {
	var boxes []*docx.TextBox
	t := textWriter{b: b, space: true}
	link := ""
	for i := 0; i < len(runs); i++ {
		r := runs[i]
		if r.TextBox != nil {
			boxes = append(boxes, r.TextBox)
		}
		if r.Link != link {
			if link != "" {
				b.WriteString(`</text:a>`)
			}
			link = r.Link
			if link != "" {
				fmt.Fprintf(b, `<text:a xlink:type="simple" xlink:href="%s">`, esc(link))
			}
		}
		tw.commentStart(b, r.CommentStart, depth)
		end := r.CommentEnd
		// Markers absorbed into a field's text end after it.
		var ends []int
		style := tw.textStyle(r, heading)
		open := func() {
			if style != "" {
				b.WriteString(`<text:span text:style-name="` + style + `">`)
			}
		}
		closeSpan := func() {
			if style != "" {
				b.WriteString(`</text:span>`)
			}
		}
		switch {
		case r.Image != nil:
			open()
			tw.image(b, r.Image)
			closeSpan()
			t.space = false
		case (r.Footnote != 0 || r.Endnote != 0) && !tw.noMarks:
			tw.note(b, r, depth)
			t.space = false
		case r.Field != "":
			// One field: the neighbouring runs with the same Field.
			// It is shown in the first run's formatting.
			var tb strings.Builder
			tb.WriteString(r.Text)
			for i+1 < len(runs) && runs[i+1].Field == r.Field && runs[i+1].Link == r.Link && runs[i+1].Image == nil &&
				runs[i+1].Footnote == 0 && runs[i+1].Endnote == 0 {
				i++
				tw.commentStart(b, runs[i].CommentStart, depth)
				if runs[i].CommentEnd != 0 {
					ends = append(ends, runs[i].CommentEnd)
				}
				tb.WriteString(runs[i].Text)
				if runs[i].TextBox != nil {
					boxes = append(boxes, runs[i].TextBox)
				}
			}
			text := tb.String()
			open()
			// Page fields hold plain text only.
			plainField := func(tag, attrs string) {
				b.WriteString("<" + tag + attrs + ">" + esc(strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(text)) + "</" + tag + ">")
				if text != "" {
					t.space = strings.HasSuffix(text, " ")
				}
			}
			switch r.FieldKeyword() {
			case "PAGE":
				plainField("text:page-number", ` text:select-page="current"`)
			case "NUMPAGES":
				plainField("text:page-count", "")
			default:
				t.text(text)
			}
			closeSpan()
		case r.Text != "":
			open()
			t.text(r.Text)
			closeSpan()
		}
		tw.commentEnd(b, end)
		for _, id := range ends {
			tw.commentEnd(b, id)
		}
	}
	if link != "" {
		b.WriteString(`</text:a>`)
	}
	return boxes
}

func (tw *odtWriter) note(b *strings.Builder, r docx.Run, depth int) {
	class, id, notes, count := "footnote", r.Footnote, tw.doc.Footnotes, &tw.footnotes
	if r.Footnote == 0 {
		class, id, notes, count = "endnote", r.Endnote, tw.doc.Endnotes, &tw.endnotes
	}
	body, ok := notes[id]
	if !ok || depth >= maxWriteDepth {
		return
	}
	// A note is written once, at its first reference; later ones (and
	// a note that refers to itself) refer to it, as a model read from
	// a file can share a note between references.
	key := [2]int{0, id}
	if r.Footnote == 0 {
		key[0] = 1
	}
	if ref, ok := tw.noteRefs[key]; ok {
		fmt.Fprintf(b, `<text:note-ref text:note-class="%s" text:reference-format="text" text:ref-name="%s">%s</text:note-ref>`, class, ref.name, ref.citation)
		return
	}
	tw.notes++
	*count++
	if tw.noteRefs == nil {
		tw.noteRefs = map[[2]int]noteRef{}
	}
	tw.noteRefs[key] = noteRef{"ftn" + strconv.Itoa(tw.notes), strconv.Itoa(*count)}
	fmt.Fprintf(b, `<text:note text:id="ftn%d" text:note-class="%s"><text:note-citation>%d</text:note-citation><text:note-body>`, tw.notes, class, *count)
	// Note bodies are their own blocks: list state is saved around them.
	saveID, saveItems := tw.listID, tw.items
	tw.listID, tw.items = 0, nil
	var nb strings.Builder
	tw.blocks(&nb, body, depth+1)
	tw.closeList(&nb)
	tw.listID, tw.items = saveID, saveItems
	if nb.Len() == 0 {
		nb.WriteString(`<text:p text:style-name="Standard"/>`)
	}
	b.WriteString(nb.String())
	b.WriteString(`</text:note-body></text:note>`)
}

var imageExt = map[string]string{
	"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/bmp": "bmp",
	"image/tiff": "tif", "image/svg+xml": "svg", "image/webp": "webp",
}

// imageData is what image needs to know of picture data.
type imageData struct {
	cfg    image.Config
	format string
	err    error
	sum    [32]byte
}

// dataKey names picture data by its memory, as a reader shares it between
// the places that show one picture.
type dataKey struct {
	first *byte
	n     int
}

// imageInfo reads picture data once, however many runs show it.
func (tw *odtWriter) imageInfo(data []byte) *imageData {
	k := dataKey{&data[0], len(data)}
	if d := tw.images[k]; d != nil {
		return d
	}
	d := &imageData{sum: sha256.Sum256(data)}
	d.cfg, d.format, d.err = image.DecodeConfig(bytes.NewReader(data))
	if tw.images == nil {
		tw.images = map[dataKey]*imageData{}
	}
	tw.images[k] = d
	return d
}

func (tw *odtWriter) image(b *strings.Builder, img *docx.Image) {
	if len(img.Data) == 0 || tw.err != nil {
		return
	}
	ct := img.ContentType
	w, h := img.Width, img.Height
	info := tw.imageInfo(img.Data)
	cfg, format := info.cfg, info.format
	if info.err == nil {
		if ct == "" {
			ct = "image/" + format
		}
		if w <= 0 && h <= 0 {
			w, h = float64(cfg.Width)*0.75, float64(cfg.Height)*0.75
		} else if w <= 0 && cfg.Height > 0 {
			w = h * float64(cfg.Width) / float64(cfg.Height)
		} else if h <= 0 && cfg.Width > 0 {
			h = w * float64(cfg.Height) / float64(cfg.Width)
		}
	}
	bad := func(v float64) bool { return v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) || v > 1e5 }
	switch {
	case !bad(w) && bad(h):
		h = w // a picture of unknown shape: square
	case bad(w) && !bad(h):
		w = h
	case bad(w) && bad(h):
		w, h = 72, 72
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	sum := info.sum
	name, ok := tw.media[sum]
	if !ok && !tw.flat {
		ext, ok := imageExt[ct]
		if !ok {
			ext = "bin"
		}
		name = fmt.Sprintf("Pictures/image%d.%s", len(tw.media)+1, ext)
		tw.media[sum] = name
		tw.pictures = append(tw.pictures, part{name, ct, img.Data})
	}
	tw.frames++
	frameName := img.Name
	if frameName == "" {
		frameName = "Image" + strconv.Itoa(tw.frames)
	}
	frameName = tw.frameName(frameName)
	fmt.Fprintf(b, `<draw:frame draw:name="%s" text:anchor-type="as-char" svg:width="%s" svg:height="%s" draw:z-index="0">`, esc(frameName), pt(w), pt(h))
	if tw.flat {
		// Each use of a picture holds its own copy.
		if tw.inline += len(img.Data); tw.inline > maxInline {
			tw.err = fmt.Errorf("%w: more than %d bytes of pictures in a flat file", ErrTooLarge, maxInline)
			return
		}
		b.WriteString(`<draw:image draw:mime-type="` + esc(ct) + `"><office:binary-data>`)
		b.WriteString(base64.StdEncoding.EncodeToString(img.Data))
		b.WriteString(`</office:binary-data></draw:image>`)
	} else {
		fmt.Fprintf(b, `<draw:image xlink:href="%s" xlink:type="simple" xlink:show="embed" xlink:actuate="onLoad" draw:mime-type="%s"/>`, name, esc(ct))
	}
	if img.AltText != "" {
		b.WriteString(`<svg:desc>` + esc(img.AltText) + `</svg:desc>`)
	}
	b.WriteString(`</draw:frame>`)
}

// frameName returns name, or name with a number when an earlier picture
// has it: LibreOffice can drop a picture whose name another one has.
func (tw *odtWriter) frameName(name string) string {
	n := name
	if last, taken := tw.frameNames[name]; taken {
		for {
			last++
			n = name + " " + strconv.Itoa(last)
			if _, ok := tw.frameNames[n]; !ok {
				break
			}
		}
		tw.frameNames[name] = last
	}
	tw.frameNames[n] = 1
	return n
}

// listItem opens the list item for a paragraph, closing and opening
// list elements as its list and level need.
func (tw *odtWriter) listItem(b *strings.Builder, l *docx.List, heading bool) {
	level := min(max(l.Level, 0), 9)
	if len(tw.items) > 0 && tw.listID != l.ID {
		tw.closeList(b)
	}
	ls := tw.listStyles[l.ID]
	if ls == nil {
		ls = &listStyle{name: tw.prefix + "L" + strconv.Itoa(len(tw.listStyles)+1)}
		tw.listStyles[l.ID] = ls
		tw.listOrder = append(tw.listOrder, l.ID)
	}
	if heading {
		ls.headings[level] = true
	}
	// The first item of a level decides its numbering; its start value
	// goes on the item, which ReadText reads as that item's Start.
	item := `<text:list-item>`
	if !ls.set[level] {
		ls.set[level], ls.ordered[level] = true, l.Ordered
		if l.Ordered && l.Start > 1 {
			ls.count[level] = l.Start - 1
			ls.held[level] = true
		}
	}
	ls.count[level]++
	if ls.held[level] && l.Ordered {
		item = fmt.Sprintf(`<text:list-item text:start-value="%d">`, ls.count[level])
	}
	ls.held[level] = false
	// Word restarts the levels below an item.
	for i := level + 1; i < len(ls.count); i++ {
		ls.count[i], ls.held[i] = 0, false
	}
	for len(tw.items) > level+1 {
		tw.closeItem(b)
	}
	if len(tw.items) == level+1 {
		b.WriteString(tw.items[level])
		tw.items[level] = `</text:list-item>`
		b.WriteString(item)
		return
	}
	for len(tw.items) < level+1 {
		// Levels above the paragraph's that have no item open get a
		// list header, which has no number, so the parent level does
		// not count an item Word does not show.
		open, end := `<text:list-header>`, `</text:list-header>`
		if len(tw.items) < level {
			ls.held[len(tw.items)] = true
		}
		if len(tw.items) == level {
			open, end = item, `</text:list-item>`
		}
		if len(tw.items) == 0 {
			b.WriteString(`<text:list text:style-name="` + ls.name + `"`)
			if tw.listSeen[l.ID] {
				b.WriteString(` text:continue-numbering="true"`)
			}
			b.WriteString(`>` + open)
			if tw.listSeen == nil {
				tw.listSeen = map[int]bool{}
			}
			tw.listSeen[l.ID] = true
			tw.listID = l.ID
		} else {
			b.WriteString(`<text:list>` + open)
		}
		tw.items = append(tw.items, end)
	}
}

// closeItem closes the innermost open list item and its list.
func (tw *odtWriter) closeItem(b *strings.Builder) {
	n := len(tw.items) - 1
	b.WriteString(tw.items[n] + `</text:list>`)
	tw.items = tw.items[:n]
}

func (tw *odtWriter) closeList(b *strings.Builder) {
	for len(tw.items) > 0 {
		tw.closeItem(b)
	}
}

// outline reports whether a heading at level lv shows its parents'
// numbers too: the top level is numbered and no level above lv is
// bulleted. A level between them with no item counts from its start.
func (ls *listStyle) outline(lv int) bool {
	if !ls.set[0] || !ls.ordered[0] {
		return false
	}
	for i := 1; i < lv; i++ {
		if ls.set[i] && !ls.ordered[i] {
			return false
		}
	}
	return true
}

func (tw *odtWriter) listStyleXML(b *strings.Builder) {
	for _, id := range tw.listOrder {
		ls := tw.listStyles[id]
		fmt.Fprintf(b, `<text:list-style style:name="%s">`, ls.name)
		for lv := 0; lv < 10; lv++ {
			indent := fmt.Sprintf(`<style:list-level-properties text:list-level-position-and-space-mode="label-alignment"><style:list-level-label-alignment text:label-followed-by="listtab" fo:text-indent="-18pt" fo:margin-left="%s"/></style:list-level-properties>`, pt(float64(lv+1)*18))
			if ls.ordered[lv] || !ls.set[lv] && ls.outline(lv) {
				display := ""
				if ls.headings[lv] && lv > 0 && ls.outline(lv) {
					display = fmt.Sprintf(` text:display-levels="%d"`, lv+1)
				}
				fmt.Fprintf(b, `<text:list-level-style-number text:level="%d" style:num-suffix="." style:num-format="1"%s>%s</text:list-level-style-number>`, lv+1, display, indent)
			} else {
				bullet := []string{"•", "◦", "▪"}[lv%3]
				fmt.Fprintf(b, `<text:list-level-style-bullet text:level="%d" text:bullet-char="%s">%s</text:list-level-style-bullet>`, lv+1, bullet, indent)
			}
		}
		b.WriteString(`</text:list-style>`)
	}
}

// gridCell is a cell of a table row with its grid column.
type gridCell struct {
	col  int
	cell *docx.TableCell
}

func (tw *odtWriter) table(b *strings.Builder, t *docx.Table, depth int) {
	tw.tables++
	name := "Table" + strconv.Itoa(tw.tables)
	// Grid positions, and the rows each vertical merge spans.
	grid := make([][]gridCell, len(t.Rows))
	cols := 1
	for i, row := range t.Rows {
		col := 0
		for j := range row.Cells {
			c := &row.Cells[j]
			grid[i] = append(grid[i], gridCell{col, c})
			col += max(c.Span, 1)
		}
		cols = max(cols, col)
	}
	cols = min(cols, 1<<14)
	// below[i][col] is the number of rows under row i, column col,
	// that continue a vertical merge; one pass from the bottom.
	merged := make([]map[int]bool, len(t.Rows))
	for i := range grid {
		for _, g := range grid[i] {
			if g.cell.Merged {
				if merged[i] == nil {
					merged[i] = map[int]bool{}
				}
				merged[i][g.col] = true
			}
		}
	}
	below := make([]map[int]int, len(t.Rows))
	for i := len(t.Rows) - 2; i >= 0; i-- {
		for col := range merged[i+1] {
			if below[i] == nil {
				below[i] = map[int]int{}
			}
			below[i][col] = 1 + below[i+1][col]
		}
	}
	ts := tw.prefix + "Tbl" + strconv.Itoa(tw.tables)
	fmt.Fprintf(&tw.auto, `<style:style style:name="%s" style:family="table"><style:table-properties style:width="%s" table:align="margins"/></style:style>`, ts, pt(tw.textW))
	cellStyle := tw.prefix + "TblCell"
	if !tw.cells {
		tw.cells = true
		tw.auto.WriteString(`<style:style style:name="` + cellStyle + `" style:family="table-cell"><style:table-cell-properties fo:padding="2.8pt" fo:border="0.5pt solid #000000"/></style:style>`)
	}
	fmt.Fprintf(b, `<table:table table:name="%s" table:style-name="%s">`, name, ts)
	if cols > 1 {
		fmt.Fprintf(b, `<table:table-column table:number-columns-repeated="%d"/>`, cols)
	} else {
		b.WriteString(`<table:table-column/>`)
	}
	inHeader := false
	for i, row := range t.Rows {
		header := row.Header && (i == 0 || inHeader)
		if header && !inHeader {
			b.WriteString(`<table:table-header-rows>`)
			inHeader = true
		} else if !header && inHeader {
			b.WriteString(`</table:table-header-rows>`)
			inHeader = false
		}
		b.WriteString(`<table:table-row>`)
		end := 0
		for _, g := range grid[i] {
			if g.col >= cols {
				break
			}
			c := g.cell
			span := min(max(c.Span, 1), cols-g.col)
			end = g.col + span
			if c.Merged {
				for range span {
					b.WriteString(`<table:covered-table-cell/>`)
				}
				continue
			}
			rows := 1 + below[i][g.col]
			b.WriteString(`<table:table-cell table:style-name="` + cellStyle + `" office:value-type="string"`)
			if span > 1 {
				fmt.Fprintf(b, ` table:number-columns-spanned="%d"`, span)
			}
			if rows > 1 {
				fmt.Fprintf(b, ` table:number-rows-spanned="%d"`, rows)
			}
			b.WriteString(">")
			saveID, saveItems := tw.listID, tw.items
			tw.listID, tw.items = 0, nil
			var cb strings.Builder
			tw.blocks(&cb, c.Blocks, depth)
			tw.closeList(&cb)
			tw.listID, tw.items = saveID, saveItems
			b.WriteString(cb.String())
			b.WriteString(`</table:table-cell>`)
			for range span - 1 {
				b.WriteString(`<table:covered-table-cell/>`)
			}
		}
		// Short rows are filled so the grid is whole.
		if end < cols {
			fmt.Fprintf(b, `<table:table-cell table:style-name="%s" table:number-columns-repeated="%d"/>`, cellStyle, cols-end)
		}
		b.WriteString(`</table:table-row>`)
	}
	if inHeader {
		b.WriteString(`</table:table-header-rows>`)
	}
	if len(t.Rows) == 0 {
		b.WriteString(`<table:table-row><table:table-cell/></table:table-row>`)
	}
	b.WriteString(`</table:table>`)
}
