package markdown

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// writeMarkdown writes the tree FromHTML built as Markdown for syn. It
// handles only the nodes htmlToTree makes: no soft breaks, indented
// code, footnotes or link references.
func writeMarkdown(doc *Node, syn *Options, maxBytes int) ([]byte, error) {
	w := &mdWriter{syn: *syn, max: maxBytes, limit: "FromHTMLOptions.MaxBytes"}
	w.blocks(doc, false)
	if w.err != nil {
		return nil, w.err
	}
	return w.buf, nil
}

// writeAll writes any tree Parse can make (RenderMarkdown): it keeps
// list markers, writes soft breaks, footnotes and setext headings, and
// never changes doc. A negative maxBytes means no limit.
func writeAll(doc *Node, syn *Options, maxBytes int) ([]byte, error) {
	w := &mdWriter{syn: *syn, max: maxBytes, limit: "Options.MaxMarkdownBytes", full: true, marks: map[*Node]listMarks{}}
	if !syn.Footnotes {
		// Without the extension, the footnote definitions are written
		// at the end, wherever they stand.
		w.notes = []*Node{}
		var all []*Node
		numbered := false
		doc.Walk(func(n *Node, entering bool) bool {
			if entering && n.Kind == FootnoteDefinition {
				all = append(all, n)
				numbered = numbered || n.Index > 0
			}
			return true
		})
		// Parse numbers the referenced definitions (Index) and leaves
		// a second one with the same label unnumbered: list those in
		// Index order. A tree built in code without numbers keeps its
		// order.
		w.noteNum = map[string]int{}
		for _, d := range all {
			if numbered && d.Index == 0 {
				continue
			}
			if _, dup := w.noteNum[d.Label]; dup {
				continue
			}
			w.notes = append(w.notes, d)
			w.noteNum[d.Label] = 0
		}
		if numbered {
			sort.SliceStable(w.notes, func(i, j int) bool { return w.notes[i].Index < w.notes[j].Index })
		}
		for i, d := range w.notes {
			w.noteNum[d.Label] = i + 1
		}
	}
	w.blocks(doc, false)
	if len(w.notes) > 0 && w.err == nil {
		// The definitions, in order, as an ordered list after a
		// thematic break (which also keeps the list apart from one
		// before it).
		if len(w.buf) > 0 {
			w.blank()
		}
		w.line("___")
		for i, d := range w.notes {
			w.blank()
			marker := strconv.Itoa(i+1) + "."
			w.push(marker+" ", strings.Repeat(" ", len(marker)+1))
			if !hasBlocks(w, d) {
				w.line("")
			}
			w.blocks(d, false)
			w.pop()
		}
	}
	if w.err != nil {
		return nil, w.err
	}
	return w.buf, nil
}

type mdWriter struct {
	buf []byte
	syn Options
	// max is the most bytes to write, negative for no limit; limit names
	// the option that set it.
	max    int
	limit  string
	err    error
	prefix []prefixEntry
	// lead is written after the prefix of the next line: a task item's
	// "[ ] ".
	lead string
	// closeQuote is set while writing a block that another follows
	// with no blank line between them: in a tight list item, or last in
	// a container that such a block follows.
	closeQuote bool
	// used holds the footnote labels of the document and spares the last
	// number spareLabel tried.
	used   map[string]bool
	spares int
	// full is set for RenderMarkdown: every node kind Parse makes, list
	// markers kept, the tree left unchanged.
	full bool
	// notes, when not nil, holds the footnote definitions written at
	// the end (Footnotes off), and noteNum their numbers by label.
	notes   []*Node
	noteNum map[string]int
	// marks holds the markers chosen for each list written (full mode,
	// where the tree's ListData is not changed).
	marks map[*Node]listMarks
}

// listMarks is the bullet character and delimiter a list is written with.
type listMarks struct{ bullet, delim byte }

// prefixEntry is a container's line prefix: first for its first line
// (a list marker), rest for the others.
type prefixEntry struct {
	first, rest string
	used        bool
}

// line writes s as one line inside the open containers.
func (w *mdWriter) line(s string) {
	if w.err != nil {
		return
	}
	start := len(w.buf)
	for i := range w.prefix {
		p := &w.prefix[i]
		if !p.used {
			w.buf = append(w.buf, p.first...)
			p.used = true
		} else {
			w.buf = append(w.buf, p.rest...)
		}
	}
	w.buf = append(w.buf, w.lead...)
	w.lead = ""
	w.buf = append(w.buf, s...)
	if s == "" {
		// A blank line keeps only the markers that must be there (">").
		k := len(w.buf)
		for k > start && w.buf[k-1] == ' ' {
			k--
		}
		w.buf = w.buf[:k]
	}
	w.buf = append(w.buf, '\n')
	w.fits(len(w.buf))
}

// fits reports whether n bytes of output, or of a line being built, are
// within the limit and nothing failed before; past the limit it sets
// w.err. Lines are checked while they are built: a paragraph is one line,
// and each reference link in it repeats a whole destination.
func (w *mdWriter) fits(n int) bool {
	if w.err == nil && w.max >= 0 && n > w.max {
		w.err = fmt.Errorf("%w: Markdown over %d bytes (%s)", ErrTooLarge, w.max, w.limit)
		w.buf = nil
	}
	return w.err == nil
}

// blank writes a blank line.
func (w *mdWriter) blank() { w.line("") }

func (w *mdWriter) push(first, rest string) {
	w.prefix = append(w.prefix, prefixEntry{first: first, rest: rest})
}

func (w *mdWriter) pop() { w.prefix = w.prefix[:len(w.prefix)-1] }

// blocks writes the children of n, with a blank line between them
// unless tight.
func (w *mdWriter) blocks(n *Node, tight bool) {
	wrote := false
	var prev *Node // the last child written
	// Set for n: a block follows n, and so n's last child, directly.
	follow := w.closeQuote
	defer func() { w.closeQuote = follow }()
	for b := n.FirstChild; b != nil && w.err == nil; b = b.Next {
		if w.notes != nil && b.Kind == FootnoteDefinition {
			continue // written at the end (writeAll)
		}
		if wrote && !tight {
			w.blank()
		} else if wrote && w.full && w.syn.Footnotes && joins(prev, b) {
			// It holds a break: empty, it would end in a blank line
			// and make the list loose, and text would be continued.
			w.line("[^" + w.spareLabel(b) + "]: ___")
		}
		wrote, prev = true, b
		w.closeQuote = tight && b.Next != nil || b.Next == nil && follow
		w.block(b)
	}
}

func (w *mdWriter) block(b *Node) {
	switch b.Kind {
	case Paragraph:
		for _, l := range strings.Split(w.inlines(b, false), "\n") {
			w.line(l)
		}
	case Heading:
		if w.full && b.Level <= 2 && hasBreak(b) {
			// Only a setext heading spans lines.
			lines := strings.Split(w.inlines(b, false), "\n")
			if b.Level == 2 && w.syn.Tables {
				lines[len(lines)-1] = noTableHeader(lines[len(lines)-1])
			}
			for _, l := range lines {
				w.line(l)
			}
			w.line(map[int]string{1: "===", 2: "---"}[b.Level])
			return
		}
		s := strings.Repeat("#", b.Level)
		if c := w.inlines(b, false); c != "" {
			s += " " + escapeClosingHashes(c)
		}
		w.line(s)
	case ThematicBreak:
		if w.full {
			// "* ***" in a "*" item would be a thematic break alone.
			w.line("___")
		} else {
			w.line("***")
		}
	case CodeBlock:
		w.codeBlock(b)
	case HTMLBlock:
		if !w.full {
			w.line(b.Literal)
			return
		}
		for _, l := range strings.Split(strings.TrimSuffix(b.Literal, "\n"), "\n") {
			w.line(l)
		}
	case FootnoteDefinition:
		w.push("[^"+b.Label+"]: ", "    ")
		if !hasBlocks(w, b) {
			w.line("")
		}
		w.blocks(b, false)
		w.pop()
	case BlockQuote:
		closeQuote := w.full && w.closeQuote
		// The quote ends its own content, below.
		w.closeQuote = false
		w.push("> ", "> ")
		if !hasBlocks(w, b) {
			w.line("")
		}
		w.blocks(b, false)
		if closeQuote {
			// A blank quote line ends the quote's paragraph, so the
			// block after it is not read as a lazy continuation.
			w.line("")
		}
		w.pop()
	case List:
		w.list(b)
	case Table:
		if w.full && !w.syn.Tables {
			w.rawHTML(b)
			return
		}
		w.table(b)
	}
}

// rawHTML writes block b as an HTML block, for a node the syntax has no
// form for.
func (w *mdWriter) rawHTML(b *Node) {
	r := &htmlRenderer{opt: w.syn, max: w.max}
	r.render(b)
	if w.fits(r.buf.Len()) {
		w.htmlLines(r.buf.String())
	}
}

// htmlLines writes HTML, a table RenderHTML wrote, as the lines of an
// HTML block. Table cells hold no line endings, so it has no blank line
// that would end the block.
func (w *mdWriter) htmlLines(h string) {
	for _, l := range strings.Split(strings.TrimRight(h, "\n"), "\n") {
		w.line(l)
	}
}

// joins reports whether b, written on the line after its sibling a in a
// tight list item, would be read as part of a. Parse makes such trees
// when it drops a definition that stood between them, and a
// footnote definition of its own, which it drops too, keeps them apart.
func joins(a, b *Node) bool {
	if a.Kind == BlockQuote && b.Kind == BlockQuote {
		return true
	}
	// Whether b starts with a line that a paragraph takes as its own.
	continues := false
	switch b.Kind {
	case Paragraph:
		continues = true
	case Heading:
		continues = b.Level <= 2 && hasBreak(b) // setext
	case HTMLBlock:
		line, _, _ := strings.Cut(b.Literal, "\n")
		continues = !opensHTMLBlock(strings.TrimLeft(line, " \t"))
	}
	// The block a ends in: a list ends in its last item's last block, and
	// a footnote definition in its last. (A quote ends its own content.)
	nested := false
	for a.Kind == List || a.Kind == Item || a.Kind == FootnoteDefinition {
		if a.LastChild == nil {
			return false
		}
		a, nested = a.LastChild, true
	}
	switch a.Kind {
	case Table:
		return b.Kind == Table || continues && b.Kind != HTMLBlock
	case Paragraph:
		switch b.Kind {
		case Table:
			// A line of a paragraph in a container does not start a
			// table outside it.
			return nested
		case List:
			// Only a list starting with text, at 1 if ordered, can
			// follow a paragraph directly.
			it := b.FirstChild
			return it != nil && (it.FirstChild == nil || b.List.Ordered && b.List.Start != 1)
		}
		return continues
	}
	return false
}

// spareLabel returns a footnote label that no node of n's document uses
// and that it has not returned before: a second definition of a label
// is not dropped.
func (w *mdWriter) spareLabel(n *Node) string {
	if w.used == nil {
		for n.Parent != nil {
			n = n.Parent
		}
		w.used = map[string]bool{}
		n.Walk(func(c *Node, entering bool) bool {
			if entering && (c.Kind == FootnoteReference || c.Kind == FootnoteDefinition) {
				w.used[normalizeLabel(c.Label)] = true
			}
			return true
		})
	}
	for {
		w.spares++
		label := "_" + strconv.Itoa(w.spares)
		if !w.used[label] {
			return label
		}
	}
}

// hasBlocks reports whether container n has a block w writes where it
// stands (not a footnote definition moved to the end).
func hasBlocks(w *mdWriter, n *Node) bool {
	for c := n.FirstChild; c != nil; c = c.Next {
		if w.notes == nil || c.Kind != FootnoteDefinition {
			return true
		}
	}
	return false
}

// noTableHeader escapes the "|" ending line, the last of a setext
// heading, when the "---" under it would otherwise be the delimiter row
// of a one-column table with line as its header.
func noTableHeader(line string) string {
	if cells, pipes := splitRow([]byte(line), 0); !pipes || len(cells) != 1 {
		return line
	}
	// A leading "|" is escaped as it is written, so this one ends the
	// line.
	i := strings.LastIndexByte(line, '|')
	return line[:i] + `\` + line[i:]
}

// hasBreak reports whether heading h is written on more than one line: it
// has a soft or hard line break, or raw HTML that goes over one.
func hasBreak(h *Node) bool {
	found := false
	h.Walk(func(n *Node, entering bool) bool {
		if n.Kind == SoftBreak || n.Kind == LineBreak ||
			n.Kind == HTMLInline && strings.ContainsAny(n.Literal, "\r\n") {
			found = true
		}
		return !found
	})
	return found
}

// escapeClosingHashes escapes a run of "#" ending heading content that
// would read as the heading's closing sequence, and drops white space at
// the end, which can follow that sequence.
func escapeClosingHashes(s string) string {
	s = trimEnd(s)
	if !strings.HasSuffix(s, "#") {
		return s
	}
	i := len(strings.TrimRight(s, "#"))
	if i == 0 || s[i-1] == ' ' || s[i-1] == '\t' {
		return s[:i] + `\` + s[i:]
	}
	return s
}

func (w *mdWriter) codeBlock(b *Node) {
	ch := byte('`')
	if strings.IndexByte(b.Info, '`') >= 0 {
		ch = '~'
	}
	n := max(3, longestRun(b.Literal, ch)+1)
	fence := strings.Repeat(string(ch), n)
	info := escapeInfo(b.Info)
	if w.full {
		info = refEdges(info)
		if info != "" && info[0] == ch {
			// "~~~~x" would be a longer fence.
			info = `\` + info
		}
	}
	w.line(fence + info)
	lit := strings.TrimSuffix(b.Literal, "\n")
	if b.Literal != "" {
		for _, l := range strings.Split(lit, "\n") {
			w.line(l)
		}
	}
	w.line(fence)
}

// escapeInfo escapes what an info string would otherwise unescape.
func escapeInfo(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' || c == '&' && entityAt(s[i:]) {
			sb.WriteByte('\\')
		}
		sb.WriteByte(c)
	}
	return sb.String()
}

// refEdges writes white space at the start and end of s, which an info
// string would lose, and line endings, as character references. White
// space is what unicode.IsSpace reports, as Parse trims an info string:
// a no-break space or U+2028 too.
func refEdges(s string) string {
	s = strings.NewReplacer("\n", "&#10;", "\r", "&#13;").Replace(s)
	lead, trail := "", ""
	if r, size := utf8.DecodeRuneInString(s); unicode.IsSpace(r) {
		lead, s = "&#"+strconv.Itoa(int(r))+";", s[size:]
	}
	if r, size := utf8.DecodeLastRuneInString(s); unicode.IsSpace(r) {
		trail, s = "&#"+strconv.Itoa(int(r))+";", s[:len(s)-size]
	}
	return lead + s + trail
}

func longestRun(s string, c byte) int {
	best, cur := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			cur++
			best = max(best, cur)
		} else {
			cur = 0
		}
	}
	return best
}

func (w *mdWriter) list(l *Node) {
	if w.full {
		w.fullList(l)
		return
	}
	ld := l.List
	// A list right after another of the same type takes the other
	// marker, so the two do not join.
	bullet, delim := byte('-'), byte('.')
	// A list starting an item of a "-" list takes "+" too: "- - -"
	// would be a thematic break.
	if p := l.Prev; p != nil && p.Kind == List && p.List.Ordered == ld.Ordered {
		if p.List.BulletChar == '-' {
			bullet = '+'
		}
		if p.List.Delimiter == '.' {
			delim = ')'
		}
	} else if p := l.Parent; l.Prev == nil && p != nil && p.Kind == Item && p.Parent.List.BulletChar == '-' {
		bullet = '+'
	}
	ld.BulletChar, ld.Delimiter = bullet, delim
	if !ld.Ordered {
		ld.Delimiter = 0
	} else {
		ld.BulletChar = 0
	}
	w.items(l, bullet, delim)
}

// fullList picks list l's markers in full mode: its own, unless they
// would join it to the list before it or, as the first block of an
// item, make a thematic break with the item's marker.
func (w *mdWriter) fullList(l *Node) {
	ld := l.List
	bullet, delim := ld.BulletChar, ld.Delimiter
	if bullet != '-' && bullet != '+' && bullet != '*' {
		bullet = '-'
	}
	if delim != '.' && delim != ')' {
		delim = '.'
	}
	var avoid listMarks
	if p := l.Prev; p != nil && p.Kind == List && p.List.Ordered == ld.Ordered {
		avoid = w.marks[p]
	} else if p := l.Parent; l.Prev == nil && p != nil && p.Kind == Item && p.Parent != nil {
		avoid = w.marks[p.Parent]
	}
	if bullet == avoid.bullet {
		bullet = map[byte]byte{'-': '+', '+': '*', '*': '-'}[bullet]
	}
	if ld.Ordered && delim == avoid.delim && l.Prev != nil {
		delim = map[byte]byte{'.': ')', ')': '.'}[delim]
	}
	w.marks[l] = listMarks{bullet, delim}
	w.items(l, bullet, delim)
}

// items writes the items of list l with the given markers.
func (w *mdWriter) items(l *Node, bullet, delim byte) {
	ld := l.List
	num := ld.Start
	for it := l.FirstChild; it != nil && w.err == nil; it = it.Next {
		if it.Prev != nil && !ld.Tight {
			w.blank()
		}
		marker := string(bullet)
		if ld.Ordered {
			marker = strconv.Itoa(num) + string(delim)
			if num < 999999999 {
				num++
			}
		}
		w.push(marker+" ", strings.Repeat(" ", len(marker)+1))
		if it.Task && w.full && !w.syn.TaskLists {
			w.lead = `<input type="checkbox" disabled="" /> `
			if it.Checked {
				w.lead = `<input type="checkbox" checked="" disabled="" /> `
			}
		} else if it.Task {
			if it.Checked {
				w.lead = "[x] "
			} else {
				w.lead = "[ ] "
			}
		}
		if !hasBlocks(w, it) {
			w.line("")
		}
		follow := w.closeQuote
		w.closeQuote = it.Next != nil && ld.Tight || it.Next == nil && follow
		w.blocks(it, ld.Tight)
		w.closeQuote = follow
		w.lead = ""
		w.pop()
	}
}

func (w *mdWriter) table(t *Node) {
	row := func(r *Node) string {
		var sb strings.Builder
		sb.WriteByte('|')
		for c := r.FirstChild; c != nil && w.fits(sb.Len()); c = c.Next {
			sb.WriteByte(' ')
			sb.WriteString(w.inlines(c, true))
			sb.WriteString(" |")
		}
		return sb.String()
	}
	for r := t.FirstChild; r != nil && w.err == nil; r = r.Next {
		line := row(r)
		if r.Prev == nil && w.full {
			line = noDelimiterRow(line)
		}
		w.line(line)
		if r.Prev == nil {
			var sb strings.Builder
			sb.WriteByte('|')
			for _, a := range t.Align {
				switch a {
				case AlignLeft:
					sb.WriteString(" :-- |")
				case AlignCenter:
					sb.WriteString(" :-: |")
				case AlignRight:
					sb.WriteString(" --: |")
				default:
					sb.WriteString(" --- |")
				}
			}
			w.line(sb.String())
		}
	}
}

// noDelimiterRow escapes the first cell of the header row line when it
// reads as a delimiter row: under a paragraph, with no blank line, it
// would make a table of the paragraph's last line. Cells such as "-" or
// ":-:" come from text Parse trimmed, as a vertical tab after it.
func noDelimiterRow(line string) string {
	cells, _ := splitRow([]byte(line), 0)
	if len(cells) == 0 {
		return line
	}
	for _, c := range cells {
		if _, ok := parseAlign(c.text); !ok {
			return line
		}
	}
	at := cells[0].src
	return line[:at] + `\` + line[at:]
}

// Inline content.

// inlineWriter renders one block's inline content.
type inlineWriter struct {
	w         *mdWriter
	sb        strings.Builder
	lineStart bool // the next character starts a line
	paragraph bool // writing a paragraph
	table     bool // in a table cell: escape every "|"
	linkOpen  bool // the next character follows a link's "[": escape "^"
	// firstLink is the form of a link starting the block, other than
	// linkPlain when that would read as a link reference definition.
	firstLink linkForm
	// wsStart is set (full mode) while the next character starts a
	// line, heading or cell, where a space or tab would be dropped.
	wsStart bool
	// oneLine is set for an ATX heading or a table cell: a soft break
	// is written as a space.
	oneLine bool
	// fellBack is set when emphasis was written as raw HTML; saved is
	// the bytes that takes over delimiters, which another try at the
	// block may need, so they do not count to the size limit yet.
	fellBack bool
	saved    int
	// edge marks Text nodes at the edge of emphasis (markEdge).
	edge map[*Node]int
	// reuse lets emphasis use a delimiter character open emphasis or
	// the previous sibling uses; underFirst tries "_" before "*".
	reuse, underFirst bool
	// letterRefs writes a letter or digit beside emphasis as a
	// reference where that lets a delimiter flank.
	letterRefs bool
}

// lineEnd reports whether only white space follows inline c on its line
// (end), and whether a hard break ends that line (hard). Heading and cell
// ends count as line ends.
func lineEnd(c *Node) (end, hard bool) {
	x := nextReal(c)
	for x != nil && x.Kind == Text && trimEnd(x.Literal) == "" {
		x = nextReal(x)
	}
	if x != nil {
		return x.Kind == SoftBreak || x.Kind == LineBreak, x.Kind == LineBreak
	}
	return c.Parent != nil && c.Parent.Kind.IsBlock(), false
}

// trimEnd returns s without the spaces and tabs at its end.
func trimEnd(s string) string { return strings.TrimRight(s, " \t") }

// lineText returns the literal of Text c without the white space that
// RenderMarkdown leaves out at a line's end (see fullText).
func lineText(c *Node) string {
	s := trimEnd(c.Literal)
	if len(s) < len(c.Literal) {
		if end, hard := lineEnd(c); end && !hard {
			return s
		}
	}
	return c.Literal
}

// inlines renders the inline children of n. Lines are separated by
// "\n"; a line break is written as a backslash ending the line.
func (w *mdWriter) inlines(n *Node, table bool) string {
	start := n.Kind == Paragraph || w.full && n.Kind == Heading && n.Level <= 2 && hasBreak(n)
	// A setext heading, like a paragraph, can start a link reference
	// definition.
	iw := &inlineWriter{w: w, lineStart: start, paragraph: start, table: table, wsStart: w.full}
	iw.oneLine = table || n.Kind == Heading && !start
	iw.children(n, 0)
	out := iw.sb.String()
	// A link starting the block can read as a link reference
	// definition. A line ending before its destination can prevent that;
	// raw HTML always does.
	for _, form := range []linkForm{linkWrapped, linkHTML} {
		if !iw.paragraph || !w.definition(out) {
			break
		}
		iw = &inlineWriter{w: w, lineStart: start, paragraph: true, wsStart: w.full, firstLink: form}
		iw.children(n, 0)
		out = iw.sb.String()
	}
	if w.err == nil && w.full && iw.fellBack {
		// Emphasis was written as HTML because no delimiter character
		// was free, or one would not flank. Markdown can often still
		// delimit it: with a character already in use (CommonMark's
		// rule of 3), or with the letter beside it written as a
		// reference, which is punctuation. Try those, and keep the
		// first that parses back to the same inlines.
		for _, t := range []struct{ reuse, under, refs bool }{
			{reuse: true}, {reuse: true, under: true},
			{refs: true}, {refs: true, reuse: true}, {refs: true, reuse: true, under: true},
		} {
			bold := &inlineWriter{w: w, lineStart: start, paragraph: iw.paragraph, table: table, wsStart: true, oneLine: iw.oneLine, firstLink: iw.firstLink, reuse: t.reuse, underFirst: t.under, letterRefs: t.refs}
			bold.children(n, 0)
			if try := bold.sb.String(); w.readsAs(try, n, table) {
				return try
			}
		}
	}
	return out
}

// readsAs reports whether content, written for the paragraph, heading or
// table cell n, parses back to n's inlines.
func (w *mdWriter) readsAs(content string, n *Node, table bool) bool {
	src := content
	switch {
	case table:
		src = "| " + content + " |\n| - |"
	case n.Kind == Heading && n.Level <= 2 && hasBreak(n):
		src = content + "\n==="
	case n.Kind == Heading:
		src = "# " + escapeClosingHashes(content)
	}
	syn := w.syn
	syn.MaxNodes = -1
	back := Parse([]byte(src), &syn).FirstChild
	if back == nil || back.Next != nil {
		return false
	}
	if table {
		if back.Kind != Table {
			return false
		}
		// A cell's one row, its one cell.
		back = back.FirstChild.FirstChild
	} else if (back.Kind == Paragraph) != (n.Kind == Paragraph) {
		return false
	}
	return sameInlines(back, n)
}

// linkForm is how a link starting a block is written.
type linkForm uint8

const (
	linkPlain   linkForm = iota
	linkWrapped          // a line ending before the destination
	linkHTML             // as raw HTML
)

// sameInlines reports whether the inline content of a and b is the
// same for RenderMarkdown's promise: kinds, text (adjacent Text nodes
// merged, without white space at a line's end), destinations, titles and
// labels.
func sameInlines(a, b *Node) bool {
	blank := func(n *Node) bool { return n != nil && n.Kind == Text && lineText(n) == "" }
	x, y := a.FirstChild, b.FirstChild
	for {
		for blank(x) {
			x = x.Next
		}
		for blank(y) {
			y = y.Next
		}
		if x == nil || y == nil {
			return x == nil && y == nil
		}
		if x.Kind != y.Kind {
			return false
		}
		if x.Kind == Text {
			var sx, sy strings.Builder
			for ; x.Next != nil && x.Next.Kind == Text; x = x.Next {
				sx.WriteString(lineText(x))
			}
			for ; y.Next != nil && y.Next.Kind == Text; y = y.Next {
				sy.WriteString(lineText(y))
			}
			sx.WriteString(lineText(x))
			sy.WriteString(lineText(y))
			if sx.String() != sy.String() {
				return false
			}
		} else if x.Literal != y.Literal || x.Destination != y.Destination || x.Title != y.Title ||
			x.Label != y.Label || !sameInlines(x, y) {
			return false
		}
		x, y = x.Next, y.Next
	}
}

// Delimiter characters in use by open emphasis, as a bit set.
const (
	delimStar   = 1 << iota // *
	delimUnder              // _
	delimTilde              // ~~
	delimTilde1             // ~ (full mode only)
)

// children renders the children of n. open holds the delimiter
// characters of the emphasis around them.
func (iw *inlineWriter) children(n *Node, open int) {
	prevClose := 0 // delimiter character the previous sibling ended with
	for c := n.FirstChild; c != nil && iw.w.fits(iw.sb.Len()-iw.saved); c = c.Next {
		if c.Kind == Text && c.Literal == "" {
			// Parse leaves empty Text nodes; they write nothing and must
			// not change the delimiters chosen around them.
			continue
		}
		used := 0
		if c.Kind != Text {
			iw.linkOpen = false
		}
		switch c.Kind {
		case Text:
			if iw.w.full {
				if p := prevReal(c); p != nil && p.Kind == FootnoteReference && c.Literal[0] == ':' {
					// "[^1]:" at a line's start is a definition.
					iw.sb.WriteByte('\\')
				}
				if x := nextReal(c); x != nil && iw.letterRefs && letterLast(c) && (x.Kind == Emph || x.Kind == Strong || x.Kind == Strikethrough) {
					// See emphasis.
					if f := firstReal(x); firstClass(f) != classOther {
						iw.markEdge(c, 8)
					}
				}
				iw.fullText(c)
			} else {
				iw.text(c.Literal, c.Next != nil)
			}
		case LineBreak:
			if iw.oneLine && iw.w.full {
				iw.sb.WriteByte(' ')
				break
			}
			iw.sb.WriteString("\\\n")
			iw.lineStart = true
			iw.wsStart = iw.w.full
			if iw.w.full {
				prevClose = 0
			}
			continue
		case SoftBreak:
			iw.softBreak()
			prevClose = 0
			continue
		case Code:
			iw.code(c.Literal)
		case HTMLInline:
			if iw.w.full && iw.lineStart && iw.sb.Len() > 0 && opensHTMLBlock(c.Literal) {
				// Indented by four, a continuation line cannot start
				// an HTML block.
				iw.sb.WriteString("    ")
			}
			if iw.w.full {
				iw.rawInline(c.Literal)
			} else {
				iw.sb.WriteString(c.Literal)
			}
		case FootnoteReference:
			if iw.w.syn.Footnotes {
				iw.sb.WriteString(iw.cellPipes("[^" + c.Label + "]"))
			} else {
				// The number of the note in the list at the end.
				var b bytes.Buffer
				if n := iw.w.noteNum[c.Label]; n > 0 {
					b.WriteString(strconv.Itoa(n))
				} else {
					escapeHTML(&b, c.Label)
				}
				iw.sb.WriteString("<sup>" + iw.cellPipes(b.String()) + "</sup>")
			}
		case Strikethrough:
			if iw.w.full && !iw.w.syn.Strikethrough {
				iw.sb.WriteString("<del>")
				iw.wsStart = false
				iw.children(c, open)
				iw.sb.WriteString("</del>")
				break
			}
			used = iw.emphasis(c, open, prevClose)
		case Emph, Strong:
			used = iw.emphasis(c, open, prevClose)
		case Link, Image:
			iw.link(c)
		}
		iw.lineStart = false
		iw.wsStart = false
		prevClose = used
	}
}

// rawInline writes raw HTML in full mode. Its later lines are indented
// by four: Parse drops a continuation line's indentation, and so indented
// no line can start a block. Where only one line fits, its line endings
// are written as spaces.
func (iw *inlineWriter) rawInline(lit string) {
	lit = iw.cellPipes(lit)
	if strings.ContainsAny(lit, "\r\n") {
		next := "\n    "
		if iw.oneLine {
			next = " "
		}
		lit = strings.NewReplacer("\r\n", next, "\n", next, "\r", next).Replace(lit)
	}
	iw.sb.WriteString(lit)
}

// softBreak ends the line; the next line continues the paragraph.
func (iw *inlineWriter) softBreak() {
	if iw.oneLine {
		// An ATX heading or a table cell is one line.
		iw.sb.WriteByte(' ')
		return
	}
	if iw.lineStart {
		// An empty line would end the paragraph: a soft break at the
		// start of a line has no Markdown form and is dropped.
		return
	}
	iw.sb.WriteByte('\n')
	iw.lineStart = true
	iw.wsStart = true
}

// fullText writes Text c in full mode: a space or tab that would be
// dropped at a line's start is written as a character reference, as are
// line endings (text() writes them so), and a vertical tab or form feed at
// either end, which Parse drops at the ends of a block. Other white space at a line's end shows
// nowhere and is left out, but for a paragraph's line of nothing else,
// whose first character is written as a reference. Before a hard break,
// which is a backslash, it is kept as it is.
func (iw *inlineWriter) fullText(c *Node) {
	s := c.Literal
	if t := lineText(c); t != "" || !iw.wsStart || iw.oneLine {
		s = t
	}
	if s == "" {
		return
	}
	edge := iw.edge[c]
	if r, size := utf8.DecodeRuneInString(s); edge&4 != 0 && r != utf8.RuneError ||
		edge&1 != 0 && runeClass(r) == classSpace {
		iw.sb.WriteString("&#" + strconv.Itoa(int(r)) + ";")
		s = s[size:]
		iw.lineStart = false
	} else if iw.wsStart && (s[0] == ' ' || s[0] == '\t' ||
		(s[0] == '\v' || s[0] == '\f') && c.Parent != nil && c.Parent.Kind.IsBlock()) {
		// Not a vertical tab in emphasis, which Parse keeps: the ";" of its
		// reference could keep the emphasis from closing.
		iw.sb.WriteString(wsRef(s[0]))
		s = s[1:]
		iw.lineStart = false
	}
	iw.wsStart = false
	if s != "" && trimEnd(s) == "" {
		if end, hard := lineEnd(c); end && !hard {
			s = "" // the rest of a line of white space
		}
	}
	var tail string
	if r, size := utf8.DecodeLastRuneInString(s); s != "" && (edge&2 != 0 && runeClass(r) == classSpace || edge&8 != 0) {
		tail = "&#" + strconv.Itoa(int(r)) + ";"
		s = s[:len(s)-size]
	} else if (r == '\v' || r == '\f') && c.Parent != nil && c.Parent.Kind.IsBlock() {
		// Parse drops it at the end of a block. Not in emphasis, as at
		// a line's start above.
		if end, _ := lineEnd(c); end {
			tail = wsRef(byte(r))
			s = s[:len(s)-1]
		}
	}
	iw.text(s, tail != "" || c.Next != nil)
	iw.sb.WriteString(tail)
}

// markEdge records that Text t starts (bit 1) or ends (bit 2) the
// content of emphasis, where white space is written as a reference, or
// that it follows (bit 4) or precedes (bit 8) emphasis and needs its
// first or last character written so.
func (iw *inlineWriter) markEdge(t *Node, bit int) {
	if iw.edge == nil {
		iw.edge = map[*Node]int{}
	}
	iw.edge[t] |= bit
}

func wsRef(c byte) string { return "&#" + strconv.Itoa(int(c)) + ";" }

// opensHTMLBlock reports whether a line starting with s could start an
// HTML block that interrupts a paragraph (types 1 to 6).
func opensHTMLBlock(s string) bool {
	for t := 1; t <= 6; t++ {
		if htmlBlockOpen[t].MatchString(s) || htmlBlockOpen[t].MatchString(s+" ") {
			return true
		}
	}
	return false
}

// empty reports an empty Text node, which writes nothing.
func empty(n *Node) bool { return n.Kind == Text && n.Literal == "" }

// prevReal, nextReal, firstReal and lastReal skip empty Text nodes.
func prevReal(n *Node) *Node {
	p := n.Prev
	for p != nil && empty(p) {
		p = p.Prev
	}
	return p
}

func nextReal(n *Node) *Node {
	x := n.Next
	for x != nil && empty(x) {
		x = x.Next
	}
	return x
}

func firstReal(n *Node) *Node {
	c := n.FirstChild
	for c != nil && empty(c) {
		c = c.Next
	}
	return c
}

func lastReal(n *Node) *Node {
	c := n.LastChild
	for c != nil && empty(c) {
		c = c.Prev
	}
	return c
}

// Character classes for CommonMark's flanking rules.
const (
	classOther = iota
	classSpace
	classPunct
)

func runeClass(r rune) int {
	switch {
	case r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r' || unicode.Is(unicode.Zs, r):
		return classSpace
	case r < 0x80 && isASCIIPunct(byte(r)) || unicode.IsPunct(r) || unicode.IsSymbol(r):
		return classPunct
	}
	return classOther
}

func isASCIIPunct(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}

// firstClass and lastClass give the class of the first and last
// character n is written with. Everything but text starts and ends with
// ASCII punctuation (a delimiter, a bracket, a tag, a backtick), and an
// escape puts a backslash before ASCII punctuation, so the class of
// text is that of its own characters.
func firstClass(n *Node) int {
	if n.Kind == Text {
		r, _ := utf8.DecodeRuneInString(n.Literal)
		return runeClass(r)
	}
	return classPunct
}

func lastClass(n *Node) int {
	switch n.Kind {
	case Text:
		r, _ := utf8.DecodeLastRuneInString(n.Literal)
		return runeClass(r)
	case LineBreak:
		return classSpace
	}
	return classPunct
}

// outside gives the class of the character before (or after) n's
// parent's content: the parent's own delimiter or bracket for inlines,
// a line start, "# " or "| " for blocks.
func outside(n *Node) int {
	if n.Parent != nil && !n.Parent.Kind.IsBlock() {
		return classPunct
	}
	return classSpace
}

func leftFlanking(before, after int) bool {
	return after != classSpace && (after != classPunct || before != classOther)
}

func rightFlanking(before, after int) bool {
	return before != classSpace && (before != classPunct || after != classOther)
}

// emphasis writes an Emph, Strong or Strikethrough with a delimiter
// character that no open emphasis uses and that the previous sibling did
// not end with, whose runs open and close as intended, or as raw HTML
// when there is none. It returns the character used (0 for HTML).
func (iw *inlineWriter) emphasis(n *Node, open, prevClose int) int {
	before, after := outside(n), outside(n)
	if p := prevReal(n); p != nil {
		before = lastClass(p)
	}
	if x := nextReal(n); x != nil {
		after = firstClass(x)
	}
	first, last := firstClass(firstReal(n)), lastClass(lastReal(n))
	if iw.w.full {
		// White space at the edge of the content is written as a
		// character reference, which reads as punctuation here.
		if fr := firstReal(n); fr.Kind == Text && first == classSpace {
			iw.markEdge(fr, 1)
			first = classPunct
		}
		if lr := lastReal(n); lr.Kind == Text && last == classSpace {
			iw.markEdge(lr, 2)
			last = classPunct
		}
		// Punctuation at an edge of the content flanks only with no
		// letter outside: that letter is written as a reference, which
		// is punctuation.
		if iw.letterRefs && before == classOther && first == classPunct && letterLast(prevReal(n)) {
			before = classPunct // children marked it
		}
		if iw.letterRefs && after == classOther && last == classPunct {
			if x := nextReal(n); x.Kind == Text {
				iw.markEdge(x, 4)
				after = classPunct
			}
		}
	}
	openL, openR := leftFlanking(before, first), rightFlanking(before, first)
	closeL, closeR := leftFlanking(last, after), rightFlanking(last, after)
	cands := []int{delimStar, delimUnder}
	if iw.underFirst {
		cands = []int{delimUnder, delimStar}
	}
	if n.Kind == Strikethrough {
		cands = []int{delimTilde}
		if iw.w.full {
			// "~x~" works too. Tilde runs of different lengths next to
			// each other join into one run that matches neither, and
			// at a line's start three tildes open a code fence.
			cands = []int{delimTilde, delimTilde1}
			fr, lr := firstReal(n), lastReal(n)
			if prevClose&(delimTilde|delimTilde1) != 0 || fr.Kind == Strikethrough || lr.Kind == Strikethrough {
				cands = nil
			}
		}
	}
	for _, d := range cands {
		if (open|prevClose)&d != 0 && !iw.reuse {
			continue
		}
		// In reuse mode the caller checks the result by parsing it,
		// so a run such as "***" that the flanking model here does not
		// cover may be tried.
		ok := openL && closeR || iw.reuse && d == delimStar
		if d == delimUnder {
			ok = ok && (!openR || before == classPunct) && (!closeL || after == classPunct)
		}
		if !ok {
			continue
		}
		del := map[int]string{delimStar: "*", delimUnder: "_", delimTilde: "~~", delimTilde1: "~"}[d]
		if n.Kind == Strong {
			del += del
		}
		iw.sb.WriteString(del)
		iw.lineStart = false
		iw.children(n, open|d)
		iw.sb.WriteString(del)
		return d
	}
	iw.fellBack = true
	tag := map[Kind]string{Emph: "em", Strong: "strong", Strikethrough: "del"}[n.Kind]
	iw.sb.WriteString("<" + tag + ">")
	iw.saved += 2*len(tag) + 3 // "<em></em>" against "**"
	iw.lineStart = false
	iw.children(n, open)
	iw.sb.WriteString("</" + tag + ">")
	return 0
}

// letterLast reports whether t is a Text ending in a character of class
// classOther, such as a letter or digit.
func letterLast(t *Node) bool {
	if t == nil || t.Kind != Text {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(t.Literal)
	return r != utf8.RuneError && runeClass(r) == classOther
}

// code writes a code span.
func (iw *inlineWriter) code(lit string) {
	if iw.table {
		lit = strings.ReplaceAll(lit, "|", `\|`)
	}
	if iw.w.full {
		// A line ending inside a code span reads as a space, and the
		// next line could start a block.
		lit = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(lit)
	}
	fence := strings.Repeat("`", longestRun(lit, '`')+1)
	pad := lit[0] == '`' || lit[len(lit)-1] == '`' ||
		lit[0] == ' ' && lit[len(lit)-1] == ' ' && strings.Trim(lit, " ") != ""
	iw.sb.WriteString(fence)
	if pad {
		iw.sb.WriteByte(' ')
	}
	iw.sb.WriteString(lit)
	if pad {
		iw.sb.WriteByte(' ')
	}
	iw.sb.WriteString(fence)
}

// link writes a Link or an Image.
func (iw *inlineWriter) link(n *Node) {
	if iw.w.full {
		// An e-mail address can begin "!--" or "?": at a line's start
		// "<!--@b>" would be an HTML block, so write that in full.
		if a := autolinkForm(n); a != "" && !(iw.lineStart && opensHTMLBlock(a)) {
			// A table cell turns "\|" back into "|" before its inlines
			// are read.
			iw.sb.WriteString(iw.cellPipes(a))
			return
		}
	}
	if n.Kind == Image {
		iw.sb.WriteByte('!')
	}
	first := linkPlain
	if n.Kind == Link && iw.sb.Len() == 0 {
		first = iw.firstLink
	}
	if first == linkHTML {
		var b bytes.Buffer
		b.WriteString(`<a href="`)
		escapeHTML(&b, NormalizeURL(n.Destination))
		b.WriteByte('"')
		if n.Title != "" {
			b.WriteString(` title="`)
			escapeHTML(&b, n.Title)
			b.WriteByte('"')
		}
		b.WriteByte('>')
		iw.sb.Write(b.Bytes())
		iw.lineStart = false
		iw.children(n, 0)
		iw.sb.WriteString("</a>")
		return
	}
	iw.sb.WriteByte('[')
	iw.lineStart = false
	// "[^x](...)" would read as a footnote reference with GFM.
	iw.linkOpen = true
	iw.children(n, 0)
	iw.linkOpen = false
	iw.sb.WriteString("](")
	if first == linkWrapped {
		// Indented by four, the destination cannot start a block.
		iw.sb.WriteString("\n    ")
	}
	iw.dest(n.Destination)
	if n.Title != "" {
		iw.sb.WriteString(` "`)
		iw.escapeAttr(n.Title, `"\`)
		iw.sb.WriteByte('"')
	}
	iw.sb.WriteByte(')')
}

// cellPipes escapes "|" in s inside a table cell, where it would end
// the cell; the table reads "\|" as "|" before parsing the cell.
func (iw *inlineWriter) cellPipes(s string) string {
	if !iw.table {
		return s
	}
	return strings.ReplaceAll(s, "|", `\|`)
}

// autolinkForm returns link n written as an autolink ("<https://x>",
// "<a@b.c>"), or "" when it has none: it needs no title and its text
// must be its destination (without "mailto:" for an e-mail address).
func autolinkForm(n *Node) string {
	if n.Kind != Link || n.Title != "" {
		return ""
	}
	c := firstReal(n)
	if c == nil || c.Kind != Text || nextReal(c) != nil {
		return ""
	}
	form := "<" + c.Literal + ">"
	switch n.Destination {
	case c.Literal:
		if reAutolink.FindString(form) == form {
			return form
		}
	case "mailto:" + c.Literal:
		if m := reEmailAuto.FindString(form); m == form {
			return form
		}
	}
	return ""
}

// dest writes a link destination, in angle brackets when it has spaces
// or control characters.
func (iw *inlineWriter) dest(d string) {
	pointy := d == "" // "[](<> \"title\")": a title alone would read as the destination
	for i := 0; i < len(d); i++ {
		if d[i] <= ' ' || d[i] == 0x7f {
			pointy = true
			break
		}
	}
	if pointy {
		iw.sb.WriteByte('<')
		iw.escapeAttr(d, `<>\\`)
		iw.sb.WriteByte('>')
		return
	}
	iw.escapeAttr(d, `()<>\\`)
}

// escapeAttr writes s with a backslash before the characters in special,
// before "|" in a table and before "&" that starts an entity.
func (iw *inlineWriter) escapeAttr(s, special string) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if iw.w.full && (c == '\n' || c == '\r') {
			// A line ending would let the next line start a block.
			iw.sb.WriteString(map[byte]string{'\n': "&#10;", '\r': "&#13;"}[c])
			continue
		}
		if strings.IndexByte(special, c) >= 0 || c == '|' && iw.table || c == '&' && entityAt(s[i:]) {
			iw.sb.WriteByte('\\')
		}
		iw.sb.WriteByte(c)
	}
}

// definition reports whether content, a paragraph or setext heading as
// written, starts with a link reference definition: "[text]:" and a
// destination. The "]:" can stand in code or raw HTML in a link's text,
// where no escape reaches it.
func (w *mdWriter) definition(content string) bool {
	// A task item's mark, written before the content, is part of it.
	if w.err != nil || w.lead != "" || !strings.HasPrefix(content, "[") {
		return false
	}
	p := &blockParser{opt: w.syn, refs: map[string]linkRef{}}
	return p.parseReference(content+"\n") > 0
}

// entityAt reports whether s starts with an entity or numeric character
// reference, which Markdown decodes.
func entityAt(s string) bool {
	if len(s) < 3 || s[0] != '&' {
		return false
	}
	i := 1
	isDigit := func(c byte) bool { return c >= '0' && c <= '9' }
	isHex := func(c byte) bool { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
	switch {
	case s[1] == '#' && len(s) > 2 && (s[2] == 'x' || s[2] == 'X'):
		i = 3
		for i < len(s) && i < 3+6 && isHex(s[i]) {
			i++
		}
		return i > 3 && i < len(s) && s[i] == ';'
	case s[1] == '#':
		i = 2
		for i < len(s) && i < 2+7 && isDigit(s[i]) {
			i++
		}
		return i > 2 && i < len(s) && s[i] == ';'
	}
	for i < len(s) && i < 1+32 && isAlnum(s[i]) {
		i++
	}
	return i > 1 && i < len(s) && s[i] == ';'
}

// text writes text, escaping what Markdown would read as markup. more
// reports that inline content follows in the same block.
func (iw *inlineWriter) text(s string, more bool) {
	b := &iw.sb
	syn := &iw.w.syn
	if iw.linkOpen && s != "" {
		iw.linkOpen = false
		if s[0] == '^' {
			b.WriteByte('\\')
		}
	}
	if iw.lineStart && s != "" {
		iw.lineStart = false
		c := s[0]
		switch {
		case c == '#' || c == '>' || c == '-' || c == '+' || c == '=' || c == '~' ||
			c == ':' && syn.Tables || c == '|' && syn.Tables:
			b.WriteByte('\\')
			b.WriteByte(c)
			s = s[1:]
		case c >= '0' && c <= '9':
			j := 0
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			if j < len(s) && (s[j] == '.' || s[j] == ')') {
				b.WriteString(s[:j])
				b.WriteByte('\\')
				b.WriteByte(s[j])
				s = s[j+1:]
			}
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		esc := false
		switch c {
		case '\\':
			// A line ending is written as a reference, which starts with
			// "&".
			esc = i+1 == len(s) || isASCIIPunct(s[i+1]) || s[i+1] == '\n' || s[i+1] == '\r'
		case '`', '*', '[', ']':
			esc = true
		case '_':
			pr, _ := utf8.DecodeLastRuneInString(s[:i])
			nr, _ := utf8.DecodeRuneInString(s[i+1:])
			esc = i == 0 || i+1 == len(s) || runeClass(pr) != classOther || runeClass(nr) != classOther
		case '<':
			// Always: "<" can start raw HTML or any autolink,
			// "<a@b>" included.
			esc = true
		case '&':
			esc = entityAt(s[i:])
		case '!':
			esc = i+1 == len(s) && more
		case '~':
			esc = syn.Strikethrough
		case '|':
			esc = iw.table
		case '"', '\'':
			esc = syn.Smart && iw.w.full
		case '-', '.':
			esc = syn.Smart && iw.w.full && (i+1 < len(s) && s[i+1] == c || i > 0 && s[i-1] == c)
		case '\r', '\n':
			if iw.w.full {
				b.WriteString(map[byte]string{'\n': "&#10;", '\r': "&#13;"}[c])
				continue
			}
		}
		if esc {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
}
