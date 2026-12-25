package docx

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif" // image sizes for Picture runs without one
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

const (
	relBase = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	ctMain  = "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"
	nsDecl  = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"`
	xmlHead = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
)

// Write writes the document as a DOCX file. Paragraph styles the
// document uses from this package's set (Title, Heading1-9, Quote,
// SourceCode, ListParagraph) are defined in the file; other style IDs
// fall back to Normal in Word. Headings get bookmarks named after their
// GitHub-style slugs, so links to "#slug" work.
func (d *Document) Write(w io.Writer) error {
	p := opc.NewWriter(w)
	dw := &docWriter{doc: d, pkg: p, nums: map[[2]int]int{}, bookmarks: map[string]bool{}}
	if d.PageSize.Width > 0 && d.PageSize.Height > 0 {
		dw.page = d.PageSize
	} else {
		dw.page = Letter
	}
	dw.margin = d.Margins
	if dw.margin <= 0 {
		dw.margin = 72
	}
	dw.textW = dw.page.Width - 2*dw.margin
	dw.evenOdd = d.usesEvenOdd()
	last := d.lastSection()
	if last != nil {
		// The last section's page sets the text width for tables and
		// images, as the page size did before sections.
		dw.textW = dw.sectionTextWidth(last)
	}
	dw.hfWidth = dw.hfWidths(last)
	p.AddRel("", opc.RelOfficeDocument, "word/document.xml", false)
	p.AddRel("", opc.RelCoreProps, "docProps/core.xml", false)
	p.AddRel("", opc.RelExtendedProps, "docProps/app.xml", false)

	// Notes first: their relationships and IDs are needed by the body.
	var foot, end bytes.Buffer
	if len(d.Footnotes) > 0 {
		dw.notes(&foot, "footnote", d.Footnotes, "word/footnotes.xml")
	}
	if len(d.Endnotes) > 0 {
		dw.notes(&end, "endnote", d.Endnotes, "word/endnotes.xml")
	}
	var comments, commentsEx bytes.Buffer
	if len(d.Comments) > 0 {
		dw.thread = d.commentThreads()
		dw.comments(&comments, &commentsEx)
	}
	var body bytes.Buffer
	body.WriteString(xmlHead + `<w:document ` + nsDecl + `><w:body>`)
	dw.part = "word/document.xml"
	dw.body(&body, d.Blocks, last)
	if last != nil {
		dw.sectPr(&body, last)
	} else {
		fmt.Fprintf(&body, `<w:sectPr><w:pgSz w:w="%d" w:h="%d"/><w:pgMar w:top="%d" w:right="%d" w:bottom="%d" w:left="%d" w:header="708" w:footer="708" w:gutter="0"/></w:sectPr>`,
			twips(dw.page.Width), twips(dw.page.Height), twips(dw.margin), twips(dw.margin), twips(dw.margin), twips(dw.margin))
	}
	body.WriteString(`</w:body></w:document>`)

	p.AddRel("word/document.xml", relBase+"styles", "word/styles.xml", false)
	p.AddRel("word/document.xml", relBase+"settings", "word/settings.xml", false)
	if len(dw.numList) > 0 {
		p.AddRel("word/document.xml", relBase+"numbering", "word/numbering.xml", false)
	}
	if foot.Len() > 0 {
		p.AddRel("word/document.xml", relBase+"footnotes", "word/footnotes.xml", false)
	}
	if end.Len() > 0 {
		p.AddRel("word/document.xml", relBase+"endnotes", "word/endnotes.xml", false)
	}
	if comments.Len() > 0 {
		p.AddRel("word/document.xml", relBase+"comments", "word/comments.xml", false)
	}
	if commentsEx.Len() > 0 {
		p.AddRel("word/document.xml", relCommentsEx, "word/commentsExtended.xml", false)
	}
	parts := []struct {
		name, ct string
		data     []byte
	}{
		{"word/document.xml", ctMain, body.Bytes()},
		{"word/styles.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml", []byte(stylesXML)},
		{"word/settings.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.settings+xml", dw.settings(foot.Len() > 0, end.Len() > 0, dw.evenOdd)},
	}
	if comments.Len() > 0 {
		parts = append(parts, struct {
			name, ct string
			data     []byte
		}{"word/comments.xml", ctComments, comments.Bytes()})
	}
	if commentsEx.Len() > 0 {
		parts = append(parts, struct {
			name, ct string
			data     []byte
		}{"word/commentsExtended.xml", ctCommentsEx, commentsEx.Bytes()})
	}
	for _, hf := range dw.hfParts {
		parts = append(parts, struct {
			name, ct string
			data     []byte
		}{hf.name, hf.ct, hf.data})
	}
	if len(dw.numList) > 0 {
		parts = append(parts, struct {
			name, ct string
			data     []byte
		}{"word/numbering.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.numbering+xml", dw.numbering()})
	}
	if foot.Len() > 0 {
		parts = append(parts, struct {
			name, ct string
			data     []byte
		}{"word/footnotes.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.footnotes+xml", foot.Bytes()})
	}
	if end.Len() > 0 {
		parts = append(parts, struct {
			name, ct string
			data     []byte
		}{"word/endnotes.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.endnotes+xml", end.Bytes()})
	}
	parts = append(parts, struct {
		name, ct string
		data     []byte
	}{"docProps/core.xml", "application/vnd.openxmlformats-package.core-properties+xml", dw.core()},
		struct {
			name, ct string
			data     []byte
		}{"docProps/app.xml", "application/vnd.openxmlformats-officedocument.extended-properties+xml",
			[]byte(xmlHead + `<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Application>radgo doc/docx</Application></Properties>`)})
	for _, pt := range parts {
		f, err := p.Create(pt.name, pt.ct)
		if err != nil {
			return err
		}
		if _, err := f.Write(pt.data); err != nil {
			return err
		}
	}
	for _, m := range dw.media {
		f, err := p.Create(m.name, m.ct)
		if err != nil {
			return err
		}
		if _, err := f.Write(m.data); err != nil {
			return err
		}
	}
	return p.Close()
}

type docWriter struct {
	doc       *Document
	pkg       *opc.Writer
	part      string // the part being written, for relationships
	page      PageSize
	margin    float64
	nums      map[[2]int]int // (list ID, ordered) to numId
	numList   [][2]int       // in numId order
	numStart  [][9]int       // per numId and level: the first number
	media     []media
	mediaIdx  map[mediaKey]*mediaUse
	drawingID int
	bookmarks map[string]bool
	bmID      int
	// textW is the width tables and images are sized to where they are
	// written. picW, when over 0, is the limit for pictures outside tables
	// and text boxes instead: a section's widest column.
	textW, picW float64
	// hfIDs and hfParts are the header and footer parts written so far.
	hfIDs   map[hfKey]string
	hfWidth map[hfKey]float64 // text width to fit each part to
	hfParts []hfPart
	// evenOdd is set when the document has even-page headers or
	// footers; hfWritten records, for headers and footers, the kinds a
	// section written so far referred to (Word inherits them).
	evenOdd   bool
	hfWritten [2][3]bool
	// tbDepth counts the text boxes being written around the content,
	// tblDepth the tables.
	tbDepth  int
	tblDepth int
	// flat is set while writing notes and comments, where Word has no
	// text boxes.
	flat bool
	// paraID, when not "", is the w14:paraId of the next paragraph.
	paraID string
	// thread is what Write knows about comment replies.
	thread commentThreads
	// noMarks is set while writing headers, footers and comments, where
	// Word has no comments or notes.
	noMarks bool
}

type media struct {
	name, ct string
	data     []byte
}

// A picture that many runs show has one part, and its size is read from the
// data once.
type mediaKey struct {
	data dataKey
	ct   string
}

type mediaUse struct {
	name  string
	w, h  float64 // the pixel size in points, 0 when unknown
	sized bool
}

// twips is pt in twentieths of a point, held to a number a file can
// carry: NaN is 0.
func twips(pt float64) int {
	if math.IsNaN(pt) {
		return 0
	}
	return int(math.Round(max(-maxTwips, min(pt*20, maxTwips))))
}

const maxTwips = 1 << 30

func esc(s string) string { return opc.Escape(s) }

// body writes the body's blocks. In a section with columns, tables and text
// boxes are sized to the narrowest column and pictures to the widest (which
// column a block lands in is not known); elsewhere to the last section's
// text width, as before columns.
func (dw *docWriter) body(b *bytes.Buffer, blocks []Block, last *Section) {
	full := dw.textW
	for len(blocks) > 0 {
		n, sec := len(blocks), last
		for i, bl := range blocks {
			if p, ok := bl.(*Paragraph); ok && p.SectionEnd != nil {
				n, sec = i+1, p.SectionEnd
				break
			}
		}
		if sec != nil && sec.Columns.multi() {
			w := dw.sectionTextWidth(sec)
			dw.textW, dw.picW = sec.Columns.width(w), sec.Columns.widest(w)
		}
		dw.blocks(b, blocks[:n])
		dw.textW, dw.picW = full, 0
		blocks = blocks[n:]
	}
}

// sectionTextWidth is the width between a section's margins.
func (dw *docWriter) sectionTextWidth(s *Section) float64 {
	page := dw.page
	if s.Page.Size.Width > 0 && s.Page.Size.Height > 0 {
		page = s.Page.Size
	} else if s.Page.Landscape && page.Height > page.Width {
		page.Width, page.Height = page.Height, page.Width
	}
	m := s.Page.margins(dw.margin)
	return page.Width - m.Left - m.Right - m.Gutter
}

func (dw *docWriter) blocks(b *bytes.Buffer, blocks []Block) {
	for _, bl := range blocks {
		switch x := bl.(type) {
		case *Paragraph:
			dw.paragraph(b, x)
			dw.textBoxes(b, x)
		case *Table:
			dw.table(b, x)
		}
	}
}

// textBoxes writes the content of a paragraph's text boxes as ordinary
// blocks after it where Word has no text boxes (inside another one, a note
// or a comment), so their text survives. Nesting past maxTextBoxDepth is
// not written, which also stops a TextBox that contains itself.
func (dw *docWriter) textBoxes(b *bytes.Buffer, p *Paragraph) {
	if dw.realBoxes() {
		return
	}
	for _, r := range p.Runs {
		if r.TextBox == nil || len(r.TextBox.Blocks) == 0 || dw.tbDepth >= maxTextBoxDepth {
			continue
		}
		dw.tbDepth++
		dw.blocks(b, r.TextBox.Blocks)
		dw.tbDepth--
		if _, ok := r.TextBox.Blocks[len(r.TextBox.Blocks)-1].(*Table); ok {
			b.WriteString("<w:p/>") // a cell must end with a paragraph
		}
	}
}

// slug returns GitHub's anchor for a heading's text.
func slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// bookmarkName makes a Word bookmark name from an anchor: letters,
// digits and underscores, starting with a letter, at most 40 characters.
func bookmarkName(anchor string) string {
	var b strings.Builder
	for _, r := range anchor {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := b.String()
	if s == "" || !unicode.IsLetter([]rune(s)[0]) {
		s = "h_" + s
	}
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40])
	}
	return s
}

func (dw *docWriter) paragraph(b *bytes.Buffer, p *Paragraph) {
	if dw.paraID != "" {
		b.WriteString(`<w:p w14:paraId="` + dw.paraID + `">`)
		dw.paraID = ""
	} else {
		b.WriteString("<w:p>")
	}
	style := p.Style
	if style == "" && p.Heading > 0 {
		style = "Heading" + strconv.Itoa(min(p.Heading, 9))
	}
	if style == "" && p.List != nil {
		style = "ListParagraph"
	}
	var ppr strings.Builder
	if style != "" {
		ppr.WriteString(`<w:pStyle w:val="` + esc(style) + `"/>`)
	}
	if p.List != nil {
		key := [2]int{p.List.ID, 0}
		if p.List.Ordered {
			key[1] = 1
		}
		id, ok := dw.nums[key]
		if !ok {
			dw.numList = append(dw.numList, key)
			dw.numStart = append(dw.numStart, [9]int{})
			id = len(dw.numList)
			dw.nums[key] = id
		}
		if lv := max(0, min(p.List.Level, 8)); dw.numStart[id-1][lv] == 0 {
			dw.numStart[id-1][lv] = max(p.List.Start, 1)
		}
		fmt.Fprintf(&ppr, `<w:numPr><w:ilvl w:val="%d"/><w:numId w:val="%d"/></w:numPr>`, max(0, min(p.List.Level, 8)), id)
	}
	switch p.Align {
	case "left", "center", "right", "both":
		ppr.WriteString(`<w:jc w:val="` + p.Align + `"/>`)
	}
	// A section ends only at a paragraph directly in the body (as Read
	// finds them); elsewhere SectionEnd is ignored, which also stops a
	// header holding a paragraph that ends a section with that header.
	if p.SectionEnd != nil && dw.part == "word/document.xml" && dw.tblDepth == 0 && dw.tbDepth == 0 {
		var sb bytes.Buffer
		dw.sectPr(&sb, p.SectionEnd)
		ppr.Write(sb.Bytes())
	}
	if ppr.Len() > 0 {
		b.WriteString("<w:pPr>" + ppr.String() + "</w:pPr>")
	}
	bm := ""
	if p.Heading > 0 {
		if s := bookmarkName(slug(p.PlainText())); !dw.bookmarks[s] && s != "h_" {
			dw.bookmarks[s] = true
			bm = s
			dw.bmID++
			fmt.Fprintf(b, `<w:bookmarkStart w:id="%d" w:name="%s"/>`, dw.bmID, esc(s))
		}
	}
	dw.runs(b, p.Runs)
	if bm != "" {
		fmt.Fprintf(b, `<w:bookmarkEnd w:id="%d"/>`, dw.bmID)
	}
	b.WriteString("</w:p>")
}

func (dw *docWriter) runs(b *bytes.Buffer, runs []Run) {
	for i := 0; i < len(runs); {
		r := runs[i]
		j := i + 1
		for j < len(runs) && runs[j].Link == r.Link {
			j++
		}
		if r.Link == "" {
			dw.seq(b, runs[i:j], false)
			i = j
			continue
		}
		// One hyperlink element for neighbouring runs with the same link.
		if strings.HasPrefix(r.Link, "#") {
			b.WriteString(`<w:hyperlink w:anchor="` + esc(bookmarkName(r.Link[1:])) + `">`)
		} else {
			id := dw.pkg.AddRel(dw.part, opc.RelHyperlink, r.Link, true)
			b.WriteString(`<w:hyperlink r:id="` + id + `">`)
		}
		dw.seq(b, runs[i:j], true)
		b.WriteString("</w:hyperlink>")
		i = j
	}
}

// seq writes runs; neighbouring runs with the same Field are one field
// whose result they are.
func (dw *docWriter) seq(b *bytes.Buffer, runs []Run, link bool) {
	for i := 0; i < len(runs); {
		r := runs[i]
		if r.Field == "" {
			dw.run(b, r, link)
			i++
			continue
		}
		j := i + 1
		for j < len(runs) && runs[j].Field == r.Field {
			j++
		}
		dw.field(b, runs[i:j], link)
		i = j
	}
}

func (dw *docWriter) rPr(r Run, link bool) string {
	var s strings.Builder
	switch {
	case r.Footnote != 0 || r.Endnote != 0:
		style := "FootnoteReference"
		if r.Endnote != 0 {
			style = "EndnoteReference"
		}
		s.WriteString(`<w:rStyle w:val="` + style + `"/>`)
	case link:
		s.WriteString(`<w:rStyle w:val="Hyperlink"/>`)
	case r.Code:
		// VerbatimChar is the inline code style pandoc and others use.
		s.WriteString(`<w:rStyle w:val="VerbatimChar"/>`)
	}
	font := r.Font
	if r.Code && font == "" && link {
		font = "Consolas"
	}
	if font != "" {
		f := esc(font)
		s.WriteString(`<w:rFonts w:ascii="` + f + `" w:hAnsi="` + f + `" w:cs="` + f + `"/>`)
	}
	if r.Bold {
		s.WriteString("<w:b/>")
	}
	if r.Italic {
		s.WriteString("<w:i/>")
	}
	if r.Strike {
		s.WriteString("<w:strike/>")
	}
	if c := strings.TrimPrefix(r.Color, "#"); len(c) == 6 && isHex(c) {
		s.WriteString(`<w:color w:val="` + strings.ToUpper(c) + `"/>`)
	}
	if r.Highlight != "" {
		s.WriteString(`<w:highlight w:val="` + esc(r.Highlight) + `"/>`)
	}
	if r.Underline {
		s.WriteString(`<w:u w:val="single"/>`)
	}
	switch {
	case r.Superscript:
		s.WriteString(`<w:vertAlign w:val="superscript"/>`)
	case r.Subscript:
		s.WriteString(`<w:vertAlign w:val="subscript"/>`)
	}
	if s.Len() == 0 {
		return ""
	}
	return "<w:rPr>" + s.String() + "</w:rPr>"
}

func isHex(s string) bool {
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

func (dw *docWriter) run(b *bytes.Buffer, r Run, link bool) {
	if dw.noMarks {
		r.CommentStart, r.CommentEnd, r.Footnote, r.Endnote = 0, 0, 0, 0
	}
	if r.CommentStart != 0 || r.CommentEnd != 0 {
		dw.commentMarks(b, Run{CommentStart: r.CommentStart})
		end := r.CommentEnd
		r.CommentStart, r.CommentEnd = 0, 0
		dw.run(b, r, link)
		dw.commentMarks(b, Run{CommentEnd: end})
		return
	}
	rpr := dw.rPr(r, link)
	if r.TextBox != nil && dw.realBoxes() {
		dw.textBox(b, r.TextBox, rpr)
	}
	switch {
	case r.PageBreak:
		b.WriteString(`<w:r><w:br w:type="page"/></w:r>`)
		return
	case r.Footnote != 0:
		fmt.Fprintf(b, `<w:r>%s<w:footnoteReference w:id="%d"/></w:r>`, rpr, r.Footnote)
		return
	case r.Endnote != 0:
		fmt.Fprintf(b, `<w:r>%s<w:endnoteReference w:id="%d"/></w:r>`, rpr, r.Endnote)
		return
	case r.Image != nil:
		dw.image(b, r.Image, rpr)
		return
	case r.Field != "":
		dw.field(b, []Run{r}, link)
		return
	}
	if r.Text == "" {
		return
	}
	b.WriteString("<w:r>" + rpr)
	start := 0
	flush := func(end int) {
		if end > start {
			b.WriteString(`<w:t xml:space="preserve">` + esc(r.Text[start:end]) + `</w:t>`)
		}
	}
	for i := 0; i < len(r.Text); i++ {
		switch r.Text[i] {
		case '\t':
			flush(i)
			b.WriteString("<w:tab/>")
			start = i + 1
		case '\n':
			flush(i)
			b.WriteString("<w:br/>")
			start = i + 1
		case '\r':
			flush(i)
			start = i + 1
		}
	}
	flush(len(r.Text))
	b.WriteString("</w:r>")
}

// field writes a field: its instruction (the runs' Field), then the
// runs' text as the cached result, each run with its own formatting.
func (dw *docWriter) field(b *bytes.Buffer, runs []Run, link bool) {
	rpr := dw.rPr(runs[0], link)
	fmt.Fprintf(b, `<w:r>%s<w:fldChar w:fldCharType="begin"/></w:r><w:r>%s<w:instrText xml:space="preserve"> %s </w:instrText></w:r><w:r>%s<w:fldChar w:fldCharType="separate"/></w:r>`,
		rpr, rpr, esc(runs[0].Field), rpr)
	for _, r := range runs {
		r.Field = ""
		dw.run(b, r, link)
	}
	fmt.Fprintf(b, `<w:r>%s<w:fldChar w:fldCharType="end"/></w:r>`, rpr)
}

var imageExt = map[string]string{
	"image/png": "png", "image/jpeg": "jpeg", "image/gif": "gif", "image/bmp": "bmp",
	"image/tiff": "tiff", "image/svg+xml": "svg", "image/x-emf": "emf", "image/x-wmf": "wmf", "image/webp": "webp",
}

func (dw *docWriter) image(b *bytes.Buffer, img *Image, rpr string) {
	if len(img.Data) == 0 {
		return
	}
	if dw.mediaIdx == nil {
		dw.mediaIdx = map[mediaKey]*mediaUse{}
	}
	ct := img.ContentType
	ext := imageExt[ct]
	if ext == "" {
		ext, ct = "png", "image/png"
	}
	key := mediaKey{keyOf(img.Data), ct}
	use := dw.mediaIdx[key]
	if use == nil {
		use = &mediaUse{name: fmt.Sprintf("word/media/image%d.%s", len(dw.media)+1, ext)}
		dw.media = append(dw.media, media{use.name, ct, img.Data})
		dw.mediaIdx[key] = use
	}
	id := dw.pkg.AddRel(dw.part, opc.RelImage, use.name, false)
	w, h := img.Width, img.Height
	if w <= 0 || h <= 0 {
		if !use.sized {
			use.sized = true
			if cfg, _, err := image.DecodeConfig(bytes.NewReader(img.Data)); err == nil {
				use.w, use.h = float64(cfg.Width)*0.75, float64(cfg.Height)*0.75 // 96 dpi
			}
		}
		if w, h = use.w, use.h; w <= 0 || h <= 0 {
			w, h = 144, 144
		}
	}
	maxW := dw.textW
	if dw.picW > 0 && dw.tbDepth == 0 && dw.tblDepth == 0 && dw.part == "word/document.xml" {
		maxW = dw.picW
	}
	if w > maxW && maxW > 0 {
		h, w = h*maxW/w, maxW
	}
	cx, cy := int64(w*emuPerPoint), int64(h*emuPerPoint)
	dw.drawingID++
	n := dw.drawingID
	alt := esc(img.AltText)
	title := esc(img.Name)
	if title == "" {
		title = fmt.Sprintf("Picture %d", n)
	}
	fmt.Fprintf(b, `<w:r>%s<w:drawing><wp:inline distT="0" distB="0" distL="0" distR="0"><wp:extent cx="%d" cy="%d"/><wp:docPr id="%d" name="%s" descr="%s"/>`+
		`<wp:cNvGraphicFramePr><a:graphicFrameLocks noChangeAspect="1"/></wp:cNvGraphicFramePr>`+
		`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:pic><pic:nvPicPr><pic:cNvPr id="%d" name="%s" descr="%s"/><pic:cNvPicPr/></pic:nvPicPr>`+
		`<pic:blipFill><a:blip r:embed="%s"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill>`+
		`<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="%d" cy="%d"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r>`,
		rpr, cx, cy, n, title, alt, n, title, alt, id, cx, cy)
}

func (dw *docWriter) table(b *bytes.Buffer, t *Table) {
	cols := 0
	for _, r := range t.Rows {
		n := 0
		for _, c := range r.Cells {
			n += max(c.Span, 1)
		}
		cols = max(cols, n)
	}
	if cols == 0 {
		return
	}
	style := t.Style
	if style == "" {
		style = "TableGrid"
	}
	colW := twips(dw.textW / float64(cols))
	fmt.Fprintf(b, `<w:tbl><w:tblPr><w:tblStyle w:val="%s"/><w:tblW w:w="0" w:type="auto"/><w:tblLook w:val="04A0" w:firstRow="1" w:lastRow="0" w:firstColumn="1" w:lastColumn="0" w:noHBand="0" w:noVBand="1"/></w:tblPr><w:tblGrid>`, esc(style))
	for i := 0; i < cols; i++ {
		fmt.Fprintf(b, `<w:gridCol w:w="%d"/>`, colW)
	}
	b.WriteString("</w:tblGrid>")
	// Grid positions, to find where vertical merges start.
	type pos struct{ row, col int }
	merged := map[pos]bool{}
	for ri, r := range t.Rows {
		col := 0
		for _, c := range r.Cells {
			if c.Merged {
				merged[pos{ri, col}] = true
			}
			col += max(c.Span, 1)
		}
	}
	for ri, r := range t.Rows {
		b.WriteString("<w:tr>")
		if r.Header {
			b.WriteString("<w:trPr><w:tblHeader/></w:trPr>")
		}
		col := 0
		for _, c := range r.Cells {
			span := max(c.Span, 1)
			fmt.Fprintf(b, `<w:tc><w:tcPr><w:tcW w:w="%d" w:type="dxa"/>`, colW*span)
			if span > 1 {
				fmt.Fprintf(b, `<w:gridSpan w:val="%d"/>`, span)
			}
			switch {
			case c.Merged:
				b.WriteString("<w:vMerge/>")
			case merged[pos{ri + 1, col}]:
				b.WriteString(`<w:vMerge w:val="restart"/>`)
			}
			b.WriteString("</w:tcPr>")
			if c.Merged || len(c.Blocks) == 0 {
				b.WriteString("<w:p/>")
			} else {
				dw.tblDepth++
				dw.blocks(b, c.Blocks)
				dw.tblDepth--
				if _, ok := c.Blocks[len(c.Blocks)-1].(*Table); ok {
					b.WriteString("<w:p/>") // a cell must end with a paragraph
				}
			}
			b.WriteString("</w:tc>")
			col += span
		}
		b.WriteString("</w:tr>")
	}
	b.WriteString("</w:tbl>")
}

func (dw *docWriter) notes(b *bytes.Buffer, kind string, notes map[int][]Block, part string) {
	b.WriteString(xmlHead + `<w:` + kind + `s ` + nsDecl + `>`)
	fmt.Fprintf(b, `<w:%s w:type="separator" w:id="-1"><w:p><w:pPr><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:separator/></w:r></w:p></w:%s>`, kind, kind)
	fmt.Fprintf(b, `<w:%s w:type="continuationSeparator" w:id="0"><w:p><w:pPr><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:continuationSeparator/></w:r></w:p></w:%s>`, kind, kind)
	dw.part, dw.flat = part, true
	defer func() { dw.flat = false }()
	cap := strings.ToUpper(kind[:1]) + kind[1:]
	for _, id := range sortedIDs(notes) {
		if id <= 0 {
			continue
		}
		fmt.Fprintf(b, `<w:%s w:id="%d">`, kind, id)
		blocks := notes[id]
		if len(blocks) == 0 {
			blocks = []Block{&Paragraph{}}
		}
		for i, bl := range blocks {
			p, ok := bl.(*Paragraph)
			if !ok {
				dw.blocks(b, []Block{bl})
				continue
			}
			q := *p
			if q.Style == "" {
				q.Style = cap + "Text"
			}
			if i == 0 {
				// The note's own number comes first.
				var nb bytes.Buffer
				dw.paragraph(&nb, &q)
				s := nb.String()
				mark := `<w:r><w:rPr><w:rStyle w:val="` + cap + `Reference"/></w:rPr><w:` + kind + `Ref/></w:r><w:r><w:t xml:space="preserve"> </w:t></w:r>`
				if k := strings.Index(s, "</w:pPr>"); k >= 0 {
					s = s[:k+8] + mark + s[k+8:]
				} else {
					s = "<w:p>" + mark + s[5:]
				}
				b.WriteString(s)
				dw.textBoxes(b, &q)
				continue
			}
			dw.blocks(b, []Block{&q})
		}
		fmt.Fprintf(b, `</w:%s>`, kind)
	}
	fmt.Fprintf(b, `</w:%ss>`, kind)
}

func (dw *docWriter) settings(foot, end, evenOdd bool) []byte {
	var b strings.Builder
	b.WriteString(xmlHead + `<w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:defaultTabStop w:val="720"/>`)
	if evenOdd {
		b.WriteString(`<w:evenAndOddHeaders/>`)
	}
	if foot {
		b.WriteString(`<w:footnotePr><w:footnote w:id="-1"/><w:footnote w:id="0"/></w:footnotePr>`)
	}
	if end {
		b.WriteString(`<w:endnotePr><w:endnote w:id="-1"/><w:endnote w:id="0"/></w:endnotePr>`)
	}
	b.WriteString(`<w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat></w:settings>`)
	return []byte(b.String())
}

func (dw *docWriter) numbering() []byte {
	var b strings.Builder
	b.WriteString(xmlHead + `<w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	bullets := []string{"•", "◦", "▪"}
	formats := []string{"decimal", "lowerLetter", "lowerRoman"}
	for a := 0; a < 2; a++ {
		fmt.Fprintf(&b, `<w:abstractNum w:abstractNumId="%d"><w:multiLevelType w:val="hybridMultilevel"/>`, a)
		for l := 0; l < 9; l++ {
			ind := 720 * (l + 1)
			if a == 0 {
				fmt.Fprintf(&b, `<w:lvl w:ilvl="%d"><w:start w:val="1"/><w:numFmt w:val="bullet"/><w:lvlText w:val="%s"/><w:lvlJc w:val="left"/><w:pPr><w:ind w:left="%d" w:hanging="360"/></w:pPr></w:lvl>`, l, bullets[l%3], ind)
			} else {
				fmt.Fprintf(&b, `<w:lvl w:ilvl="%d"><w:start w:val="1"/><w:numFmt w:val="%s"/><w:lvlText w:val="%%%d."/><w:lvlJc w:val="left"/><w:pPr><w:ind w:left="%d" w:hanging="360"/></w:pPr></w:lvl>`, l, formats[l%3], l+1, ind)
			}
		}
		b.WriteString("</w:abstractNum>")
	}
	for i, key := range dw.numList {
		fmt.Fprintf(&b, `<w:num w:numId="%d"><w:abstractNumId w:val="%d"/>`, i+1, key[1])
		if key[1] == 1 {
			for l := 0; l < 9; l++ {
				fmt.Fprintf(&b, `<w:lvlOverride w:ilvl="%d"><w:startOverride w:val="%d"/></w:lvlOverride>`, l, max(dw.numStart[i][l], 1))
			}
		}
		b.WriteString("</w:num>")
	}
	b.WriteString("</w:numbering>")
	return []byte(b.String())
}

func (dw *docWriter) core() []byte {
	d := dw.doc
	created, modified := d.Created, d.Modified
	if created.IsZero() {
		created = time.Now()
	}
	if modified.IsZero() {
		modified = created
	}
	var b strings.Builder
	b.WriteString(xmlHead + `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">`)
	if d.Title != "" {
		b.WriteString("<dc:title>" + esc(d.Title) + "</dc:title>")
	}
	if d.Subject != "" {
		b.WriteString("<dc:subject>" + esc(d.Subject) + "</dc:subject>")
	}
	if d.Author != "" {
		b.WriteString("<dc:creator>" + esc(d.Author) + "</dc:creator>")
	}
	fmt.Fprintf(&b, `<dcterms:created xsi:type="dcterms:W3CDTF">%s</dcterms:created><dcterms:modified xsi:type="dcterms:W3CDTF">%s</dcterms:modified></cp:coreProperties>`,
		created.UTC().Format("2006-01-02T15:04:05Z"), modified.UTC().Format("2006-01-02T15:04:05Z"))
	return []byte(b.String())
}

// stylesXML defines the styles Write uses.
var stylesXML = xmlHead + `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
	`<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:asciiTheme="minorHAnsi" w:eastAsiaTheme="minorEastAsia" w:hAnsiTheme="minorHAnsi" w:cstheme="minorBidi"/><w:sz w:val="22"/><w:szCs w:val="22"/><w:lang w:val="en-US"/></w:rPr></w:rPrDefault>` +
	`<w:pPrDefault><w:pPr><w:spacing w:after="160" w:line="259" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults>` +
	`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:qFormat/></w:style>` +
	`<w:style w:type="character" w:default="1" w:styleId="DefaultParagraphFont"><w:name w:val="Default Paragraph Font"/><w:uiPriority w:val="1"/><w:semiHidden/></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:spacing w:after="80" w:line="240" w:lineRule="auto"/><w:contextualSpacing/></w:pPr><w:rPr><w:rFonts w:asciiTheme="majorHAnsi" w:hAnsiTheme="majorHAnsi"/><w:kern w:val="28"/><w:sz w:val="56"/><w:szCs w:val="56"/></w:rPr></w:style>` +
	headingStyles() +
	`<w:style w:type="paragraph" w:styleId="Quote"><w:name w:val="Quote"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:pBdr><w:left w:val="single" w:sz="18" w:space="8" w:color="C8C8C8"/></w:pBdr><w:spacing w:before="160"/><w:ind w:left="720" w:right="720"/></w:pPr><w:rPr><w:color w:val="404040"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="SourceCode"><w:name w:val="Source Code"/><w:basedOn w:val="Normal"/><w:qFormat/><w:pPr><w:shd w:val="clear" w:color="auto" w:fill="F3F3F3"/><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr><w:rPr><w:rFonts w:ascii="Consolas" w:hAnsi="Consolas" w:cs="Consolas"/><w:sz w:val="20"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="ListParagraph"><w:name w:val="List Paragraph"/><w:basedOn w:val="Normal"/><w:qFormat/><w:pPr><w:ind w:left="720"/><w:contextualSpacing/></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="FootnoteText"><w:name w:val="footnote text"/><w:basedOn w:val="Normal"/><w:pPr><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr><w:rPr><w:sz w:val="20"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="EndnoteText"><w:name w:val="endnote text"/><w:basedOn w:val="Normal"/><w:pPr><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr><w:rPr><w:sz w:val="20"/></w:rPr></w:style>` +
	`<w:style w:type="character" w:styleId="FootnoteReference"><w:name w:val="footnote reference"/><w:rPr><w:vertAlign w:val="superscript"/></w:rPr></w:style>` +
	`<w:style w:type="character" w:styleId="EndnoteReference"><w:name w:val="endnote reference"/><w:rPr><w:vertAlign w:val="superscript"/></w:rPr></w:style>` +
	`<w:style w:type="character" w:styleId="VerbatimChar"><w:name w:val="Verbatim Char"/><w:rPr><w:rFonts w:ascii="Consolas" w:hAnsi="Consolas" w:cs="Consolas"/><w:sz w:val="20"/></w:rPr></w:style>` +
	`<w:style w:type="character" w:styleId="Hyperlink"><w:name w:val="Hyperlink"/><w:rPr><w:color w:val="0563C1"/><w:u w:val="single"/></w:rPr></w:style>` +
	`<w:style w:type="table" w:default="1" w:styleId="TableNormal"><w:name w:val="Normal Table"/><w:uiPriority w:val="99"/><w:semiHidden/><w:tblPr><w:tblInd w:w="0" w:type="dxa"/><w:tblCellMar><w:top w:w="0" w:type="dxa"/><w:left w:w="108" w:type="dxa"/><w:bottom w:w="0" w:type="dxa"/><w:right w:w="108" w:type="dxa"/></w:tblCellMar></w:tblPr></w:style>` +
	`<w:style w:type="table" w:styleId="TableGrid"><w:name w:val="Table Grid"/><w:basedOn w:val="TableNormal"/><w:pPr><w:spacing w:after="0" w:line="240" w:lineRule="auto"/></w:pPr><w:tblPr><w:tblBorders><w:top w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:left w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:bottom w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:right w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:insideH w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:insideV w:val="single" w:sz="4" w:space="0" w:color="auto"/></w:tblBorders></w:tblPr></w:style>` +
	`</w:styles>`

func headingStyles() string {
	sizes := []int{32, 26, 24, 22, 22, 22, 22, 22, 22}
	var b strings.Builder
	for l := 1; l <= 9; l++ {
		color := "2F5496"
		if l > 3 {
			color = "1F3763"
		}
		italic := ""
		if l == 4 || l == 7 {
			italic = "<w:i/>"
		}
		fmt.Fprintf(&b, `<w:style w:type="paragraph" w:styleId="Heading%d"><w:name w:val="heading %d"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:uiPriority w:val="9"/><w:qFormat/><w:pPr><w:keepNext/><w:keepLines/><w:spacing w:before="%d" w:after="0"/><w:outlineLvl w:val="%d"/></w:pPr><w:rPr><w:rFonts w:asciiTheme="majorHAnsi" w:hAnsiTheme="majorHAnsi"/>%s<w:color w:val="%s"/><w:sz w:val="%d"/><w:szCs w:val="%d"/></w:rPr></w:style>`,
			l, l, map[bool]int{true: 240, false: 40}[l == 1], l-1, italic, color, sizes[l-1], sizes[l-1])
	}
	return b.String()
}

// sortedIDs returns the keys of m in increasing order.
func sortedIDs(m map[int][]Block) []int {
	ids := make([]int, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}
