package markdown

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// writeMarkdown writes the tree FromHTML built as Markdown for syn. It
// handles only the nodes htmlToTree makes: no soft breaks, indented
// code, footnotes or link references.
func writeMarkdown(doc *Node, syn *Options, maxBytes int) ([]byte, error) {
	w := &mdWriter{syn: *syn, max: maxBytes}
	w.blocks(doc, false)
	if w.err != nil {
		return nil, w.err
	}
	return w.buf, nil
}

type mdWriter struct {
	buf    []byte
	syn    Options
	max    int
	err    error
	prefix []prefixEntry
	// lead is written after the prefix of the next line: a task item's
	// "[ ] ".
	lead string
}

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
	if w.max >= 0 && len(w.buf) > w.max {
		w.err = fmt.Errorf("%w: Markdown over %d bytes (FromHTMLOptions.MaxBytes)", ErrTooLarge, w.max)
		w.buf = nil
	}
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
	for b := n.FirstChild; b != nil && w.err == nil; b = b.Next {
		if b.Prev != nil && !tight {
			w.blank()
		}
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
		s := strings.Repeat("#", b.Level)
		if c := w.inlines(b, false); c != "" {
			s += " " + escapeClosingHashes(c)
		}
		w.line(s)
	case ThematicBreak:
		w.line("***")
	case CodeBlock:
		w.codeBlock(b)
	case HTMLBlock:
		w.line(b.Literal)
	case BlockQuote:
		w.push("> ", "> ")
		if b.FirstChild == nil {
			w.line("")
		}
		w.blocks(b, false)
		w.pop()
	case List:
		w.list(b)
	case Table:
		w.table(b)
	}
}

// escapeClosingHashes escapes a run of "#" ending heading content that
// would read as the heading's closing sequence.
func escapeClosingHashes(s string) string {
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
	w.line(fence + escapeInfo(b.Info))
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
		if it.Task {
			if it.Checked {
				w.lead = "[x] "
			} else {
				w.lead = "[ ] "
			}
		}
		if it.FirstChild == nil {
			w.line("")
		}
		w.blocks(it, ld.Tight)
		w.lead = ""
		w.pop()
	}
}

func (w *mdWriter) table(t *Node) {
	row := func(r *Node) string {
		var sb strings.Builder
		sb.WriteByte('|')
		for c := r.FirstChild; c != nil; c = c.Next {
			sb.WriteByte(' ')
			sb.WriteString(w.inlines(c, true))
			sb.WriteString(" |")
		}
		return sb.String()
	}
	for r := t.FirstChild; r != nil && w.err == nil; r = r.Next {
		w.line(row(r))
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

// Inline content.

// inlineWriter renders one block's inline content.
type inlineWriter struct {
	w         *mdWriter
	sb        strings.Builder
	lineStart bool // the next character starts a line
	paragraph bool // writing a paragraph
	table     bool // in a table cell: escape every "|"
	linkOpen  bool // the next character follows a link's "[": escape "^"
}

// inlines renders the inline children of n. Lines are separated by
// "\n"; a line break is written as a backslash ending the line.
func (w *mdWriter) inlines(n *Node, table bool) string {
	iw := &inlineWriter{w: w, lineStart: n.Kind == Paragraph, paragraph: n.Kind == Paragraph, table: table}
	iw.children(n, 0)
	return iw.sb.String()
}

// Delimiter characters in use by open emphasis, as a bit set.
const (
	delimStar  = 1 << iota // *
	delimUnder             // _
	delimTilde             // ~
)

// children renders the children of n. open holds the delimiter
// characters of the emphasis around them.
func (iw *inlineWriter) children(n *Node, open int) {
	prevClose := 0 // delimiter character the previous sibling ended with
	for c := n.FirstChild; c != nil; c = c.Next {
		used := 0
		if c.Kind != Text {
			iw.linkOpen = false
		}
		switch c.Kind {
		case Text:
			iw.text(c.Literal, c.Next != nil)
		case LineBreak:
			iw.sb.WriteString("\\\n")
			iw.lineStart = true
			continue
		case Code:
			iw.code(c.Literal)
		case HTMLInline:
			iw.sb.WriteString(c.Literal)
		case Emph, Strong, Strikethrough:
			used = iw.emphasis(c, open, prevClose)
		case Link, Image:
			iw.link(c)
		}
		iw.lineStart = false
		prevClose = used
	}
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
	if n.Prev != nil {
		before = lastClass(n.Prev)
	}
	if n.Next != nil {
		after = firstClass(n.Next)
	}
	first, last := firstClass(n.FirstChild), lastClass(n.LastChild)
	openL, openR := leftFlanking(before, first), rightFlanking(before, first)
	closeL, closeR := leftFlanking(last, after), rightFlanking(last, after)
	cands := []int{delimStar, delimUnder}
	if n.Kind == Strikethrough {
		cands = []int{delimTilde}
	}
	for _, d := range cands {
		if (open|prevClose)&d != 0 {
			continue
		}
		ok := openL && closeR
		if d == delimUnder {
			ok = ok && (!openR || before == classPunct) && (!closeL || after == classPunct)
		}
		if !ok {
			continue
		}
		del := map[int]string{delimStar: "*", delimUnder: "_", delimTilde: "~~"}[d]
		if n.Kind == Strong {
			del += del
		}
		iw.sb.WriteString(del)
		iw.lineStart = false
		iw.children(n, open|d)
		iw.sb.WriteString(del)
		return d
	}
	tag := map[Kind]string{Emph: "em", Strong: "strong", Strikethrough: "del"}[n.Kind]
	iw.sb.WriteString("<" + tag + ">")
	iw.lineStart = false
	iw.children(n, open)
	iw.sb.WriteString("</" + tag + ">")
	return 0
}

// code writes a code span.
func (iw *inlineWriter) code(lit string) {
	if iw.table {
		lit = strings.ReplaceAll(lit, "|", `\|`)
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
	if n.Kind == Image {
		iw.sb.WriteByte('!')
	}
	if n.Kind == Link && iw.sb.Len() == 0 && iw.paragraph {
		// At the start of a paragraph "[text]:" would be a link
		// reference definition; text can have an unescaped "]" in code.
		inner := &inlineWriter{w: iw.w, table: iw.table}
		inner.children(n, 0)
		if defLabel(inner.sb.String()) {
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
			iw.sb.WriteString(inner.sb.String())
			iw.sb.WriteString("</a>")
			return
		}
	}
	iw.sb.WriteByte('[')
	iw.lineStart = false
	// "[^x](...)" would read as a footnote reference with GFM.
	iw.linkOpen = true
	iw.children(n, 0)
	iw.linkOpen = false
	iw.sb.WriteString("](")
	iw.dest(n.Destination)
	if n.Title != "" {
		iw.sb.WriteString(` "`)
		iw.escapeAttr(n.Title, `"\`)
		iw.sb.WriteByte('"')
	}
	iw.sb.WriteByte(')')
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
		if strings.IndexByte(special, c) >= 0 || c == '|' && iw.table || c == '&' && entityAt(s[i:]) {
			iw.sb.WriteByte('\\')
		}
		iw.sb.WriteByte(c)
	}
}

// defLabel reports whether "[" + s would read as the label of a link
// reference definition: its first "]" outside backslash escapes is
// followed by ":".
func defLabel(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			return false
		case ']':
			return i+1 < len(s) && s[i+1] == ':'
		}
	}
	return false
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
			esc = i+1 == len(s) || isASCIIPunct(s[i+1])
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
		}
		if esc {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
}
