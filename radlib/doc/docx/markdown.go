package docx

import (
	"bytes"
	"encoding/base64"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
)

// Markdown converts the document to GitHub Flavored Markdown: headings,
// lists (nested, numbered or bulleted), bold, italic, strikethrough,
// code, links, images, tables (cells joined into one line), quotes for
// paragraphs in a Quote style, code blocks for paragraphs whose runs are
// all monospaced, and footnotes. Images are written with imageURL's
// result as their address; when imageURL is nil they become data: URIs.
// Short table rows are padded to the widest row with at most 65,536
// empty cells in all; past that they are written as they are. A picture
// shown more than once is repeated as a data: URI for at most 64 MiB of
// picture data in all; past that its later places have an empty address.
func (d *Document) Markdown(imageURL func(*Image) string) string {
	return d.MarkdownWith(imageURL, TextOptions{})
}

// TextOptions choose what TextWith and MarkdownWith add to the output of
// Text and Markdown.
//
// Experimental: new in 0.3.
type TextOptions struct {
	// TextBoxes adds the text of text boxes and shapes (Run.TextBox)
	// after the paragraph that anchors them, as blocks of their own (in a
	// table cell, as lines of the cell). Without it, Markdown still shows
	// the pictures in a text box, in the anchoring paragraph at the box's
	// place.
	TextBoxes bool
}

// MarkdownWith is Markdown with options; MarkdownWith(imageURL,
// TextOptions{}) is Markdown(imageURL).
//
// Experimental: new in 0.3.
func (d *Document) MarkdownWith(imageURL func(*Image) string, opt TextOptions) string {
	pad := maxPaddedCells
	inline := &inlined{seen: map[dataKey]bool{}, left: maxRepeatedData}
	m := &mdWriter{doc: d, imageURL: imageURL, pad: &pad, inline: inline, opt: opt}
	m.blocks(d.Blocks, "")
	for i := 0; i < len(m.notes.order); i++ {
		var nb strings.Builder
		sub := &mdWriter{doc: d, imageURL: imageURL, notes: m.notes, pad: m.pad, inline: inline, opt: opt}
		sub.blocks(d.note(m.notes.order[i]), "")
		m.notes = sub.notes
		body := strings.TrimSpace(sub.b.String())
		nb.WriteString("[^" + strconv.Itoa(i+1) + "]: ")
		nb.WriteString(strings.ReplaceAll(body, "\n", "\n    "))
		m.sep()
		m.b.WriteString(nb.String() + "\n")
	}
	return m.b.String()
}

type mdWriter struct {
	doc      *Document
	imageURL func(*Image) string
	b        strings.Builder
	notes    notes
	counters map[int]map[int]int // list ID → level → last number
	lastList *List
	inCode   bool
	pad      *int // empty cells left for padding short table rows (#392)
	inline   *inlined
	opt      TextOptions
	tbDepth  int // text boxes open around the blocks being written
}

// maxPaddedCells bounds the empty cells Markdown adds to pad short table
// rows to the widest row, for the whole document, as doc/markdown's
// DefaultMaxPaddedCells does for Parse. Without it one wide row and many
// short ones give rows x columns of output from a small file (#392). Past
// the bound short rows are written unpadded, which GFM readers pad.
const maxPaddedCells = 1 << 16

// maxRepeatedData bounds the bytes of pictures Markdown writes as data:
// URIs again. A file holds a picture once and can show it any number of
// times.
const maxRepeatedData = 64 << 20

// dataKey names picture data by its memory, as Read shares it between the
// places that show one picture.
type dataKey struct {
	first *byte
	n     int
}

func keyOf(data []byte) dataKey { return dataKey{&data[0], len(data)} }

// inlined is what Markdown has written of pictures as data: URIs.
type inlined struct {
	seen map[dataKey]bool
	left int // bytes that may still be repeated
}

// allow reports whether data may be written: always the first time.
func (in *inlined) allow(data []byte) bool {
	k := keyOf(data)
	if !in.seen[k] {
		in.seen[k] = true
		return true
	}
	if len(data) > in.left {
		return false
	}
	in.left -= len(data)
	return true
}

// sep starts a new block: a blank line unless at the start.
func (m *mdWriter) sep() {
	if m.b.Len() > 0 && !strings.HasSuffix(m.b.String(), "\n\n") {
		if strings.HasSuffix(m.b.String(), "\n") {
			m.b.WriteByte('\n')
		} else {
			m.b.WriteString("\n\n")
		}
	}
}

func (m *mdWriter) blocks(blocks []Block, prefix string) {
	for _, bl := range blocks {
		switch x := bl.(type) {
		case *Paragraph:
			m.paragraph(x, prefix)
			if m.opt.TextBoxes && m.tbDepth < maxTextBoxDepth {
				for _, r := range x.Runs {
					if r.TextBox != nil {
						m.tbDepth++
						m.blocks(r.TextBox.Blocks, prefix)
						m.tbDepth--
					}
				}
			}
		case *Table:
			m.endCode()
			m.lastList = nil
			m.table(x, prefix)
		}
	}
	m.endCode()
}

func isCodePara(p *Paragraph) bool {
	if len(p.Runs) == 0 || p.Heading > 0 || p.List != nil {
		return false
	}
	code := false
	for _, r := range p.Runs {
		if !plainRun(r) || !r.Code && strings.TrimSpace(r.Text) != "" {
			return false
		}
		code = code || r.Code && r.Text != ""
	}
	return code
}

func (m *mdWriter) endCode() {
	if m.inCode {
		m.b.WriteString("```\n")
		m.inCode = false
	}
}

// withBoxPictures returns p with the pictures of each of its text boxes
// in the box's place: Markdown without TextBoxes shows them, as it did
// when Read returned them as the paragraph's own runs.
func withBoxPictures(p *Paragraph) *Paragraph {
	var runs []Run
	for i, r := range p.Runs {
		if r.TextBox != nil {
			if pics := pictureRuns(nil, r.TextBox.Blocks, 0); pics != nil {
				if runs == nil {
					runs = append(make([]Run, 0, len(p.Runs)), p.Runs[:i]...)
				}
				runs = append(runs, pics...)
				continue
			}
		}
		if runs != nil {
			runs = append(runs, r)
		}
	}
	if runs == nil {
		return p
	}
	q := *p
	q.Runs = runs
	return &q
}

// pictureRuns appends the image runs of blocks, and of the text boxes and
// tables in them, to out.
func pictureRuns(out []Run, blocks []Block, depth int) []Run {
	if depth >= maxTextBoxDepth {
		return out
	}
	for _, bl := range blocks {
		switch x := bl.(type) {
		case *Paragraph:
			for _, r := range x.Runs {
				if r.Image != nil {
					out = append(out, Run{Image: r.Image})
				}
				if r.TextBox != nil {
					out = pictureRuns(out, r.TextBox.Blocks, depth+1)
				}
			}
		case *Table:
			for _, row := range x.Rows {
				for _, c := range row.Cells {
					out = pictureRuns(out, c.Blocks, depth+1)
				}
			}
		}
	}
	return out
}

func (m *mdWriter) paragraph(p *Paragraph, prefix string) {
	if !m.opt.TextBoxes {
		p = withBoxPictures(p)
	}
	if q := outputPara(p); q != nil {
		p = q
	}
	if isCodePara(p) || ((strings.Contains(strings.ToLower(p.StyleName), "code") || strings.Contains(strings.ToLower(p.Style), "code")) && p.Heading == 0 && p.List == nil) {
		if !m.inCode {
			m.lastList = nil
			m.sep()
			m.b.WriteString(prefix + "```\n")
			m.inCode = true
		}
		for _, line := range strings.Split(p.PlainText(), "\n") {
			m.b.WriteString(prefix + line + "\n")
		}
		return
	}
	m.endCode()
	runs := p.Runs
	if p.Heading > 0 && allBold(runs) {
		runs = unbold(runs) // headings are bold already
	}
	text := escapeOrdered(m.inlines(runs))
	if strings.TrimSpace(text) == "" && p.Heading == 0 {
		return
	}
	style := strings.ToLower(p.StyleName)
	switch {
	case p.Heading > 0 || style == "title":
		m.lastList = nil
		m.sep()
		level := max(1, min(p.Heading, 6))
		m.b.WriteString(prefix + strings.Repeat("#", level) + " " + strings.ReplaceAll(strings.TrimSpace(text), "\n", " ") + "\n")
	case p.List != nil:
		l := p.List
		if m.lastList == nil || m.lastList.ID != l.ID && l.Level == 0 {
			m.sep()
		}
		// Numbering continues per list ID, as in Word, even when other
		// paragraphs come between the items.
		if m.counters == nil {
			m.counters = map[int]map[int]int{}
		}
		c := m.counters[l.ID]
		if c == nil {
			c = map[int]int{}
			m.counters[l.ID] = c
		}
		for lv := range c {
			if lv > l.Level {
				delete(c, lv) // deeper levels restart
			}
		}
		if _, ok := c[l.Level]; !ok {
			c[l.Level] = max(l.Start, 1) - 1
		}
		c[l.Level]++
		marker := "- "
		if l.Ordered {
			marker = strconv.Itoa(c[l.Level]) + ". "
		}
		indent := strings.Repeat("    ", l.Level)
		cont := prefix + indent + strings.Repeat(" ", len(marker))
		m.b.WriteString(prefix + indent + marker + strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n"+cont) + "\n")
		m.lastList = l
		return
	case strings.Contains(style, "quote") || strings.Contains(strings.ToLower(p.Style), "quote"):
		m.lastList = nil
		m.sep()
		m.b.WriteString(prefix + "> " + strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n"+prefix+"> ") + "\n")
	default:
		m.lastList = nil
		m.sep()
		m.b.WriteString(prefix + strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n"+prefix) + "\n")
	}
}

// escapeOrdered escapes a leading "1." or "1)" that would start a list.
func escapeOrdered(s string) string {
	i := 0
	for i < len(s) && i < 10 && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i < len(s) && (s[i] == '.' || s[i] == ')') && (i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t') {
		return s[:i] + "\\" + s[i:]
	}
	return s
}

// escapeMD escapes characters that would start Markdown syntax.
func escapeMD(s string) string {
	var b strings.Builder
	for i, c := range s {
		switch c {
		case '\\', '`', '*', '_', '[', ']', '<', '>', '|', '~':
			b.WriteByte('\\')
		case '#', '+', '-', '!':
			if i == 0 {
				b.WriteByte('\\')
			}
		}
		b.WriteRune(c)
	}
	return b.String()
}

func (m *mdWriter) inlines(runs []Run) string {
	var b strings.Builder
	for i := 0; i < len(runs); i++ {
		r := runs[i]
		switch {
		case r.Footnote != 0 || r.Endnote != 0:
			n, _ := m.notes.number(r)
			b.WriteString("[^" + strconv.Itoa(n) + "]")
			continue
		case r.PageBreak:
			if pageBreakInside(runs, i, b.Len() > 0) {
				b.WriteString("\\\n")
			}
			continue
		case r.Image != nil:
			url := ""
			if m.imageURL != nil {
				url = m.imageURL(r.Image)
			} else if len(r.Image.Data) > 0 && m.inline.allow(r.Image.Data) {
				url = "data:" + dataType(r.Image.ContentType) + ";base64," + base64.StdEncoding.EncodeToString(r.Image.Data)
			}
			b.WriteString("![" + escapeMD(r.Image.AltText) + "](" + url + ")")
			continue
		}
		// Group runs that share a link into one link.
		if r.Link != "" {
			j := i
			var inner []Run
			for j < len(runs) && runs[j].Link == r.Link && runs[j].Image == nil {
				x := runs[j]
				x.Link = ""
				inner = append(inner, x)
				j++
			}
			b.WriteString("[" + m.inlines(inner) + "](" + mdURL(r.Link) + ")")
			i = j - 1
			continue
		}
		b.WriteString(styled(r))
	}
	return b.String()
}

func mdURL(u string) string {
	if strings.ContainsAny(u, " ()<>") {
		return "<" + strings.ReplaceAll(strings.ReplaceAll(u, "<", "%3C"), ">", "%3E") + ">"
	}
	return u
}

// styled writes a text run with its emphasis, keeping surrounding spaces
// outside the markers so they stay valid Markdown.
func styled(r Run) string {
	t := r.Text
	if r.Code {
		if strings.TrimSpace(t) == "" {
			return t
		}
		lead := t[:len(t)-len(strings.TrimLeft(t, " \t"))]
		trail := t[len(strings.TrimRight(t, " \t")):]
		core := strings.TrimSpace(t)
		// One backtick more than the longest run in core, found in one
		// pass (growing the fence and searching again is quadratic, #399).
		run, longest := 0, 0
		for i := 0; i < len(core); i++ {
			if core[i] == '`' {
				run++
				longest = max(longest, run)
			} else {
				run = 0
			}
		}
		fence := strings.Repeat("`", longest+1)
		pad := ""
		if strings.HasPrefix(core, "`") || strings.HasSuffix(core, "`") {
			pad = " "
		}
		return lead + fence + pad + core + pad + fence + trail
	}
	t = escapeMD(t)
	t = strings.ReplaceAll(t, "\n", "\\\n")
	if !(r.Bold || r.Italic || r.Strike) || strings.TrimSpace(t) == "" {
		return t
	}
	lead := t[:len(t)-len(strings.TrimLeft(t, " \t"))]
	trail := t[len(strings.TrimRight(t, " \t")):]
	core := strings.TrimSpace(t)
	if r.Strike {
		core = "~~" + core + "~~"
	}
	if r.Italic {
		core = "*" + core + "*"
	}
	if r.Bold {
		core = "**" + core + "**"
	}
	return lead + core + trail
}

func (m *mdWriter) table(t *Table, prefix string) {
	if len(t.Rows) == 0 {
		return
	}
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
	m.sep()
	for i, r := range t.Rows {
		m.b.WriteString(prefix + "|")
		n := 0
		for _, c := range r.Cells {
			sub := &mdWriter{doc: m.doc, imageURL: m.imageURL, notes: m.notes, pad: m.pad, inline: m.inline, opt: m.opt}
			sub.cell(c.Blocks, i == 0, 0)
			m.notes = sub.notes
			m.b.WriteString(" " + strings.ReplaceAll(sub.b.String(), "\n", " ") + " |")
			for k := 1; k < c.Span; k++ {
				m.b.WriteString("  |")
			}
			n += max(c.Span, 1)
		}
		// The header row is always padded: it sets the column count. A
		// row with no cells gets one even past the bound, so it stays a row.
		if short := cols - n; short > 0 {
			switch {
			case i == 0:
			case short <= *m.pad:
				*m.pad -= short
			default:
				short = max(1-n, 0)
			}
			m.b.WriteString(strings.Repeat("  |", short))
		}
		m.b.WriteString("\n")
		if i == 0 {
			m.b.WriteString(prefix + "|" + strings.Repeat(" --- |", cols) + "\n")
		}
	}
}

// cell writes the paragraphs of a table cell, separated by <br>, with
// the paragraphs of their text boxes when TextBoxes is set.
func (m *mdWriter) cell(blocks []Block, header bool, depth int) {
	for _, bl := range blocks {
		p, ok := bl.(*Paragraph)
		if !ok {
			continue
		}
		if m.b.Len() > 0 {
			m.b.WriteString("<br>")
		}
		shown := p
		if !m.opt.TextBoxes {
			shown = withBoxPictures(p)
		}
		runs := shown.Runs
		if q := outputPara(shown); q != nil {
			runs = q.Runs
		}
		if header && allBold(runs) {
			runs = unbold(runs) // the header row is bold already
		}
		m.b.WriteString(strings.TrimSpace(strings.ReplaceAll(m.inlines(runs), "\\\n", "<br>")))
		if m.opt.TextBoxes && depth < maxTextBoxDepth {
			for _, r := range p.Runs {
				if r.TextBox != nil {
					m.cell(r.TextBox.Blocks, false, depth+1)
				}
			}
		}
	}
}

// allBold reports whether every run with text is bold.
func allBold(runs []Run) bool {
	any := false
	for _, r := range runs {
		if strings.TrimSpace(r.Text) != "" {
			if !r.Bold {
				return false
			}
			any = true
		}
	}
	return any
}

// unbold returns a copy of runs without bold.
func unbold(runs []Run) []Run {
	runs = append([]Run(nil), runs...)
	for k := range runs {
		runs[k].Bold = false
	}
	return runs
}

// FromMarkdown converts GitHub Flavored Markdown to a document: headings,
// paragraphs, emphasis, code (monospaced), links, lists, quotes (Quote
// style), code blocks, tables, footnotes and thematic breaks (page
// breaks are not used; a break becomes an empty paragraph). Images are
// loaded with image, which returns the data, content type and size in
// points for a destination; with nil, or when it fails, the image's alt
// text is written instead. Raw HTML is dropped.
func FromMarkdown(src []byte, image func(dest string) (data []byte, contentType string, width, height float64, err error)) *Document {
	root := markdown.Parse(src, &markdown.GFM)
	c := &mdConv{image: image, doc: &Document{}, notes: map[string]int{}}
	c.doc.Blocks = c.blocks(root, nil, 0)
	return c.doc
}

type mdConv struct {
	image func(string) ([]byte, string, float64, float64, error)
	doc   *Document
	notes map[string]int
	lists int
}

func (c *mdConv) blocks(n *markdown.Node, list *List, depth int) []Block {
	var out []Block
	for k := n.FirstChild; k != nil; k = k.Next {
		switch k.Kind {
		case markdown.Paragraph:
			p := &Paragraph{Runs: c.inlines(k, Run{})}
			out = append(out, p)
		case markdown.Heading:
			out = append(out, &Paragraph{Heading: k.Level, Runs: c.inlines(k, Run{})})
		case markdown.CodeBlock:
			lines := strings.Split(strings.TrimSuffix(k.Literal, "\n"), "\n")
			for _, l := range lines {
				out = append(out, &Paragraph{Style: "SourceCode", Runs: []Run{{Text: l, Code: true}}})
			}
		case markdown.BlockQuote:
			for _, b := range c.blocks(k, list, depth) {
				if p, ok := b.(*Paragraph); ok && p.Heading == 0 && p.List == nil && p.Style == "" {
					p.Style = "Quote"
				}
				out = append(out, b)
			}
		case markdown.List:
			c.lists++
			l := &List{Level: depth, Ordered: k.List != nil && k.List.Ordered, ID: c.lists}
			if l.Ordered && k.List.Start != 1 {
				l.Start = k.List.Start
			}
			if list != nil {
				l.ID = list.ID // nested lists continue their parent's numbering instance
			}
			for item := k.FirstChild; item != nil; item = item.Next {
				first := true
				for _, b := range c.blocks(item, l, depth+1) {
					if p, ok := b.(*Paragraph); ok && p.List == nil {
						if first {
							p.List = &List{Level: depth, Ordered: l.Ordered, ID: l.ID, Start: l.Start}
							if item.Task {
								mark := "☐ "
								if item.Checked {
									mark = "☒ "
								}
								p.Runs = append([]Run{{Text: mark}}, p.Runs...)
							}
						} else if p.Style == "" {
							p.Style = "ListParagraph"
						}
					}
					first = false
					out = append(out, b)
				}
			}
		case markdown.Table:
			t := &Table{}
			for row := k.FirstChild; row != nil; row = row.Next {
				tr := TableRow{Header: row == k.FirstChild}
				for cell := row.FirstChild; cell != nil; cell = cell.Next {
					base := Run{Bold: tr.Header}
					p := &Paragraph{Runs: c.inlines(cell, base)}
					if len(cell.Align) > 0 {
						p.Align = [...]string{"", "left", "center", "right"}[min(int(cell.Align[0]), 3)]
					}
					tr.Cells = append(tr.Cells, TableCell{Blocks: []Block{p}})
				}
				t.Rows = append(t.Rows, tr)
			}
			out = append(out, t)
		case markdown.ThematicBreak:
			out = append(out, &Paragraph{Align: "center", Runs: []Run{{Text: "* * *"}}})
		case markdown.FootnoteDefinition:
			id := c.noteID(k.Label)
			if c.doc.Footnotes == nil {
				c.doc.Footnotes = map[int][]Block{}
			}
			c.doc.Footnotes[id] = c.blocks(k, nil, 0)
		}
	}
	return out
}

func (c *mdConv) noteID(label string) int {
	if id, ok := c.notes[label]; ok {
		return id
	}
	id := len(c.notes) + 1
	c.notes[label] = id
	return id
}

func (c *mdConv) inlines(n *markdown.Node, base Run) []Run {
	var out []Run
	for k := n.FirstChild; k != nil; k = k.Next {
		switch k.Kind {
		case markdown.Text:
			r := base
			r.Text = k.Literal
			out = append(out, r)
		case markdown.SoftBreak:
			r := base
			r.Text = " "
			out = append(out, r)
		case markdown.LineBreak:
			r := base
			r.Text = "\n"
			out = append(out, r)
		case markdown.Code:
			r := base
			r.Text, r.Code = k.Literal, true
			out = append(out, r)
		case markdown.Emph:
			b := base
			b.Italic = true
			out = append(out, c.inlines(k, b)...)
		case markdown.Strong:
			b := base
			b.Bold = true
			out = append(out, c.inlines(k, b)...)
		case markdown.Strikethrough:
			b := base
			b.Strike = true
			out = append(out, c.inlines(k, b)...)
		case markdown.Link:
			b := base
			b.Link = k.Destination
			out = append(out, c.inlines(k, b)...)
		case markdown.Image:
			alt := plainText(k)
			if c.image != nil {
				if data, ct, w, h, err := c.image(k.Destination); err == nil && len(data) > 0 {
					r := base
					r.Image = &Image{Data: data, ContentType: ct, Width: w, Height: h, AltText: alt}
					out = append(out, r)
					continue
				}
			}
			r := base
			r.Text = alt
			out = append(out, r)
		case markdown.FootnoteReference:
			r := base
			r.Footnote = c.noteID(k.Label)
			out = append(out, r)
		case markdown.HTMLInline:
			// dropped
		default:
			out = append(out, c.inlines(k, base)...)
		}
	}
	return mergeRuns(out)
}

func plainText(n *markdown.Node) string {
	var b bytes.Buffer
	for k := n.FirstChild; k != nil; k = k.Next {
		if k.Kind == markdown.Text || k.Kind == markdown.Code {
			b.WriteString(k.Literal)
		} else {
			b.WriteString(plainText(k))
		}
	}
	return b.String()
}

// outputPara returns a copy of p with the runs Markdown and Text have
// always seen, or nil when p's runs are already those: what 0.3 added to
// Read's runs (fields, comment markers, text boxes) is taken out and the
// text runs it split are joined again, so output does not change.
func outputPara(p *Paragraph) *Paragraph {
	marked := false
	for _, r := range p.Runs {
		if r.Field != "" || r.CommentStart != 0 || r.CommentEnd != 0 || r.TextBox != nil {
			marked = true
			break
		}
	}
	if !marked {
		return nil
	}
	runs := make([]Run, 0, len(p.Runs))
	for _, r := range p.Runs {
		r.Field = ""
		r.CommentStart, r.CommentEnd, r.TextBox = 0, 0, nil
		runs = append(runs, r)
	}
	q := *p
	q.Runs = mergeRuns(runs)
	return &q
}

// dataType is a picture's content type as a data: URL in Markdown may
// hold it. The type comes from the file that was read, so one with other
// characters than a type has, which could end the link, is not written.
func dataType(ct string) string {
	for _, r := range ct {
		if !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || strings.ContainsRune("/+-._", r)) {
			return "application/octet-stream"
		}
	}
	return ct
}
