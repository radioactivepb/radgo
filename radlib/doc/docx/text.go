package docx

import (
	"strconv"
	"strings"
)

// noteKey identifies a footnote or endnote.
type noteKey struct {
	end bool
	id  int
}

// notes numbers notes in order of first reference, as they are shown.
type notes struct {
	num   map[noteKey]int
	order []noteKey
	// opt and tbDepth carry TextWith's options and the text boxes open
	// around the blocks being written.
	opt     TextOptions
	tbDepth int
}

func (n *notes) number(r Run) (int, bool) {
	k := noteKey{r.Endnote != 0, r.Footnote + r.Endnote}
	if k.id == 0 {
		return 0, false
	}
	if n.num == nil {
		n.num = map[noteKey]int{}
	}
	if v, ok := n.num[k]; ok {
		return v, true
	}
	n.order = append(n.order, k)
	n.num[k] = len(n.order)
	return len(n.order), true
}

func (d *Document) note(k noteKey) []Block {
	if k.end {
		return d.Endnotes[k.id]
	}
	return d.Footnotes[k.id]
}

// Text returns the document's text: paragraphs on their own lines, table
// cells separated by tabs and rows by newlines, and footnotes and
// endnotes at the end, numbered in order of reference ([1] in the text).
// List items, headings and formatting are not marked; see Markdown for
// that.
func (d *Document) Text() string { return d.TextWith(TextOptions{}) }

// TextWith is Text with options; TextWith(TextOptions{}) is Text().
//
// Experimental: new in 0.3.
func (d *Document) TextWith(opt TextOptions) string {
	var b strings.Builder
	var n notes
	n.opt = opt
	writeText(&b, d.Blocks, &n)
	for i := 0; i < len(n.order); i++ { // notes can refer to notes
		b.WriteString("[" + strconv.Itoa(i+1) + "] ")
		writeText(&b, d.note(n.order[i]), &n)
	}
	return b.String()
}

func writeText(b *strings.Builder, blocks []Block, n *notes) {
	for _, bl := range blocks {
		switch x := bl.(type) {
		case *Paragraph:
			b.WriteString(x.text(n))
			b.WriteByte('\n')
			if n != nil && n.opt.TextBoxes && n.tbDepth < maxTextBoxDepth {
				for _, r := range x.Runs {
					if r.TextBox != nil {
						n.tbDepth++
						writeText(b, r.TextBox.Blocks, n)
						n.tbDepth--
					}
				}
			}
		case *Table:
			for _, r := range x.Rows {
				for i, c := range r.Cells {
					if i > 0 {
						b.WriteByte('\t')
					}
					var cb strings.Builder
					writeText(&cb, c.Blocks, n)
					b.WriteString(strings.ReplaceAll(strings.TrimRight(cb.String(), "\n"), "\n", " "))
				}
				b.WriteByte('\n')
			}
		}
	}
}

// PlainText returns the paragraph's text without formatting; note
// references show as their IDs in brackets, and a page break between
// two pieces of text as a line break.
func (p *Paragraph) PlainText() string { return p.text(nil) }

func (p *Paragraph) text(n *notes) string {
	if q := outputPara(p); q != nil {
		p = q
	}
	var b strings.Builder
	for i, r := range p.Runs {
		if pageBreakInside(p.Runs, i, b.Len() > 0) {
			b.WriteByte('\n')
		}
		b.WriteString(r.Text)
		if r.Footnote != 0 || r.Endnote != 0 {
			id := r.Footnote + r.Endnote
			if n != nil {
				id, _ = n.number(r)
			}
			b.WriteString("[" + strconv.Itoa(id) + "]")
		}
	}
	return b.String()
}

// pageBreakInside reports whether runs[i] is a page break that separates
// text: some text was written before it (before) and a later run holds
// text, an image or a note reference. Such a break ends a line in Word, so
// text output writes a line break for it; a break at the start or end of
// a paragraph, or one next to a line break, writes nothing.
func pageBreakInside(runs []Run, i int, before bool) bool {
	if !runs[i].PageBreak || !before {
		return false
	}
	if i > 0 && (runs[i-1].PageBreak || strings.HasSuffix(runs[i-1].Text, "\n")) {
		return false
	}
	for _, r := range runs[i+1:] {
		if r.PageBreak {
			continue
		}
		if r.Text != "" {
			return !strings.HasPrefix(r.Text, "\n")
		}
		if r.Image != nil || r.Footnote != 0 || r.Endnote != 0 {
			return true
		}
	}
	return false
}
