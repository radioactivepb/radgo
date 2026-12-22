package odf

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // image sizes for pictures without one
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"git.radon.win/radon/radgo/radlib/doc/docx"
)

// maxWriteDepth bounds the nesting of tables, notes and text boxes
// WriteText follows; deeper content is left out.
const maxWriteDepth = 32

// WriteText writes d as an OpenDocument text file (.odt): paragraphs
// with their styles, headings and alignment; run formatting (bold,
// italic, underline, strike, superscript, subscript, font, colour,
// highlight, code); lists with their nesting, numbering and start
// values; tables with header rows and merged cells; links; images;
// footnotes and endnotes; page size and margins; and the document
// properties. Page-number and page-count fields become ODF fields;
// other fields are written as their text. A page break starts a new
// paragraph on a new page.
//
// Left out, as ReadText does not read them: headers and footers,
// sections after the first (the last section's page is used, as
// Document.Write does), comments, and table styles. Text-box content is
// written as ordinary paragraphs after the paragraph that anchors it,
// as Document.Write does. A paragraph style that is not a heading is
// written as a named style of that name, with no formatting of its own.
//
// Images whose size is 0 are shown at their pixel size at 96 dpi;
// those that are not PNG, JPEG or GIF and have no size are 1 inch
// square.
//
// Experimental: new in 0.3.
func WriteText(w io.Writer, d *docx.Document) error {
	if d == nil {
		return errors.New("odf: nil document")
	}
	tw := &odtWriter{
		doc:        d,
		textStyles: map[string]string{},
		paraStyles: map[string]string{},
		named:      map[string]string{},
		usedNames:  map[string]bool{},
		fonts:      map[string]bool{},
		media:      map[[32]byte]string{},
		listStyles: map[int]*listStyle{},
	}
	tw.page()
	var body strings.Builder
	tw.blocks(&body, d.Blocks, 0)
	tw.closeList(&body)

	var c strings.Builder
	c.WriteString(xmlHeader)
	c.WriteString(`<office:document-content ` + xmlns + ` office:version="1.3">`)
	c.WriteString(tw.fontDecls())
	c.WriteString(`<office:automatic-styles>`)
	c.WriteString(tw.auto.String())
	tw.listStyleXML(&c)
	c.WriteString(`</office:automatic-styles><office:body><office:text>`)
	c.WriteString(body.String())
	c.WriteString(`</office:text></office:body></office:document-content>`)

	parts := []part{
		{"content.xml", "text/xml", []byte(c.String())},
		{"styles.xml", "text/xml", tw.stylesXML()},
		{"meta.xml", "text/xml", tw.meta()},
	}
	parts = append(parts, tw.pictures...)
	return writePackage(w, "application/vnd.oasis.opendocument.text", parts)
}

type odtWriter struct {
	doc *docx.Document

	pageW, pageH                       float64
	marginT, marginR, marginB, marginL float64
	textW                              float64

	auto       strings.Builder   // automatic styles for content.xml
	textStyles map[string]string // text properties -> T name
	paraStyles map[string]string // parent + properties -> P name
	named      map[string]string // display name -> style name, for styles.xml
	usedNames  map[string]bool   // the style names in named
	namedOrder []string
	headings   [10]bool // Heading_20_N styles used
	fonts      map[string]bool
	tables     int
	frames     int
	media      map[[32]byte]string // image data hash -> part name
	pictures   []part
	notes      int                // notes written, for their IDs
	noteRefs   map[[2]int]noteRef // by class (0 footnote) and docx ID
	footnotes  int
	endnotes   int

	// List state: the open top-level list and its depth.
	listID     int
	items      []string // closing tags of the open list items, outermost first
	listStyles map[int]*listStyle
	listOrder  []int
	listSeen   map[int]bool // list IDs that had a list element before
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
	// The last section's page, unless PageSize or Margins are set and
	// differ from it (Read makes them equal), as Document.Write does.
	if s := d.Section; s != nil {
		sizeWins := d.PageSize.Width > 0 && d.PageSize.Height > 0 && d.PageSize != s.Page.Size
		marginWins := d.Margins > 0 && d.Margins != s.Page.Margins.Left
		if !sizeWins {
			if s.Page.Size.Width > 0 && s.Page.Size.Height > 0 {
				tw.pageW, tw.pageH = s.Page.Size.Width, s.Page.Size.Height
			} else if s.Page.Landscape && tw.pageH > tw.pageW {
				tw.pageW, tw.pageH = tw.pageH, tw.pageW
			}
		}
		if mg := s.Page.Margins; mg != (docx.PageMargins{}) && !marginWins {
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
	d := tw.doc
	ts := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format("2006-01-02T15:04:05Z")
	}
	return metaXML(d.Title, d.Subject, d.Author, ts(d.Created), ts(d.Modified))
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

func (tw *odtWriter) stylesXML() []byte {
	var b strings.Builder
	b.WriteString(xmlHeader)
	b.WriteString(`<office:document-styles ` + xmlns + ` office:version="1.3">`)
	b.WriteString(tw.fontDecls())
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
	b.WriteString(`</office:styles><office:automatic-styles>`)
	fmt.Fprintf(&b, `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="%s" fo:page-height="%s" style:print-orientation="%s" fo:margin-top="%s" fo:margin-right="%s" fo:margin-bottom="%s" fo:margin-left="%s"/></style:page-layout>`,
		pt(tw.pageW), pt(tw.pageH), map[bool]string{false: "portrait", true: "landscape"}[tw.pageW > tw.pageH], pt(tw.marginT), pt(tw.marginR), pt(tw.marginB), pt(tw.marginL))
	b.WriteString(`</office:automatic-styles><office:master-styles><style:master-page style:name="Standard" style:page-layout-name="pm1"/></office:master-styles></office:document-styles>`)
	return []byte(b.String())
}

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
	n := "P" + strconv.Itoa(len(tw.paraStyles)+1)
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
	n := "T" + strconv.Itoa(len(tw.textStyles)+1)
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
		case r.Footnote != 0 || r.Endnote != 0:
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

func (tw *odtWriter) image(b *strings.Builder, img *docx.Image) {
	if len(img.Data) == 0 {
		return
	}
	ct := img.ContentType
	w, h := img.Width, img.Height
	cfg, format, err := image.DecodeConfig(bytes.NewReader(img.Data))
	if err == nil {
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
	sum := sha256.Sum256(img.Data)
	name, ok := tw.media[sum]
	if !ok {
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
	fmt.Fprintf(b, `<draw:frame draw:name="%s" text:anchor-type="as-char" svg:width="%s" svg:height="%s" draw:z-index="0"><draw:image xlink:href="%s" xlink:type="simple" xlink:show="embed" xlink:actuate="onLoad" draw:mime-type="%s"/>`,
		esc(frameName), pt(w), pt(h), name, esc(ct))
	if img.AltText != "" {
		b.WriteString(`<svg:desc>` + esc(img.AltText) + `</svg:desc>`)
	}
	b.WriteString(`</draw:frame>`)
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
		ls = &listStyle{name: "L" + strconv.Itoa(len(tw.listStyles)+1)}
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
	ts := "Tbl" + strconv.Itoa(tw.tables)
	fmt.Fprintf(&tw.auto, `<style:style style:name="%s" style:family="table"><style:table-properties style:width="%s" table:align="margins"/></style:style>`, ts, pt(tw.textW))
	if tw.tables == 1 {
		tw.auto.WriteString(`<style:style style:name="TblCell" style:family="table-cell"><style:table-cell-properties fo:padding="2.8pt" fo:border="0.5pt solid #000000"/></style:style>`)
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
			b.WriteString(`<table:table-cell table:style-name="TblCell" office:value-type="string"`)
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
			fmt.Fprintf(b, `<table:table-cell table:style-name="TblCell" table:number-columns-repeated="%d"/>`, cols-end)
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
