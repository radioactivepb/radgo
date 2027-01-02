package widget

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
)

// Markdown in: a parsed document becomes the editor's text and model.

// richFromMarkdown reads Markdown src with opt into text and a model.
// Each top-level block the model can hold becomes paragraphs; any other
// is kept as source. The error is ParseErr's, after reading what was
// parsed.
func richFromMarkdown(src string, opt *markdown.Options) (string, *richDoc, error) {
	src = cleanInput(src)
	orig := src
	tree, src, err := parseNotes(src, opt)
	liftTags(tree, false)
	m := &mdIn{d: &richDoc{srcs: map[int]*richSrc{}}, src: src, first: true}
	k := 0
	for b := tree.FirstChild; b != nil; b = b.Next {
		if richFits(b, 0) {
			m.block(b, ParagraphFormat{}, 0)
		} else {
			m.source(b, k)
		}
		k++
	}
	if m.first {
		m.d.paras = append(m.d.paras, ParagraphFormat{})
	}
	text := m.sb.String()
	m.d.orig = orig
	m.d.refs = refLines(src, tree, len(src)-len(orig))
	if opt == nil || opt.Footnotes {
		m.d.refs = dropNotes(m.d.refs)
	}
	m.d.opt = opt
	m.d.normalize(text)
	return text, m.d, err
}

// noteDef matches what may be a footnote definition's start, for its
// label: also in a list or quote, and in code, where it is none.
var noteDef = regexp.MustCompile(`(?m)^[ \t>*+\-0-9.)]*\[\^([^\]\s]+)\]:`)

// noteRef matches a footnote reference, for its label.
var noteRef = regexp.MustCompile(`\[\^([^\]\s]+)\]`)

// noteLabels returns the labels noteDef finds in src, each once.
func noteLabels(src string, opt *markdown.Options) []string {
	if opt != nil && !opt.Footnotes || !strings.Contains(src, "[^") {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, m := range noteDef.FindAllStringSubmatch(src, -1) {
		if k := noteKey(m[1]); !seen[k] {
			seen[k] = true
			out = append(out, m[1])
		}
	}
	return out
}

// noteRefs returns a paragraph with a reference to each of labels.
func noteRefs(labels []string) string {
	if len(labels) == 0 {
		return ""
	}
	return "[^" + strings.Join(labels, "][^") + "]\n\n"
}

// parseNotes is markdown.ParseErr but keeps the footnote definitions
// nothing refers to, which the parser drops: it parses src after a
// paragraph that refers to all of them, and takes that paragraph out of
// the tree. The tree's positions are in the source it returns.
func parseNotes(src string, opt *markdown.Options) (*markdown.Node, string, error) {
	refs := noteRefs(noteLabels(src, opt))
	src = refs + src
	tree, err := markdown.ParseErr([]byte(src), opt)
	if refs != "" && tree.FirstChild != nil {
		tree.FirstChild.Unlink()
		numberNotes(tree, false)
	}
	return tree, src, err
}

// noteKey is label as the parser compares labels.
func noteKey(label string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.ToLower(label), "ß", "ss"))
}

// numberNotes numbers doc's footnotes and references as the parser does,
// by first reference, and moves the definitions to the end in that
// order, those nothing refers to last. A reference without a definition
// becomes text. References kept as raw inlines count too, and become
// nodes with raw set.
func numberNotes(doc *markdown.Node, raw bool) {
	defs := map[string]*markdown.Node{}
	var rest []*markdown.Node
	for c := doc.FirstChild; c != nil; {
		next := c.Next
		if c.Kind == markdown.FootnoteDefinition {
			c.Unlink()
			c.Index, c.RefIndex = 0, 0
			rest = append(rest, c)
			if k := noteKey(c.Label); defs[k] == nil {
				defs[k] = c
			}
		}
		c = next
	}
	n := 0
	var order []*markdown.Node
	var visit func(root *markdown.Node)
	visit = func(root *markdown.Node) {
		root.Walk(func(c *markdown.Node, entering bool) bool {
			if !entering {
				return true
			}
			label := c.Label
			if c.Kind == markdown.HTMLInline && noteInline.MatchString(c.Literal) {
				label = c.Literal[len("[^") : len(c.Literal)-1]
			} else if c.Kind != markdown.FootnoteReference {
				return true
			}
			d := defs[noteKey(label)]
			if d == nil {
				if raw || c.Kind == markdown.FootnoteReference {
					c.Kind, c.Label, c.Literal = markdown.Text, "", "[^"+label+"]"
				}
				return true
			}
			first := d.Index == 0
			if first {
				n++
				d.Index = n
				order = append(order, d)
			}
			if raw || c.Kind == markdown.FootnoteReference {
				d.RefIndex++
				c.Kind, c.Label, c.Literal = markdown.FootnoteReference, d.Label, ""
				c.Index, c.RefIndex = d.Index, d.RefIndex
			}
			if first {
				visit(d)
			}
			return true
		})
	}
	visit(doc)
	for _, d := range rest {
		if d.Index == 0 {
			order = append(order, d)
		}
	}
	for _, d := range order {
		doc.AppendChild(d)
	}
}

// shown returns the tree of text and the model for showing it:
// footnotes numbered, with raw as numberNotes takes it, and those
// nothing refers to left out.
func (d *richDoc) shown(text string, raw bool) *markdown.Node {
	doc := d.tree(text)
	numberNotes(doc, raw)
	for c := doc.LastChild; c != nil && c.Kind == markdown.FootnoteDefinition && c.Index == 0; c = doc.LastChild {
		c.Unlink()
	}
	return doc
}

// richFits reports whether block b (at list depth depth) maps to
// paragraphs: paragraphs, headings, code, one level of quote, and lists
// up to MaxRichIndent deep whose items start with a paragraph.
func richFits(b *markdown.Node, depth int) bool {
	switch b.Kind {
	case markdown.Paragraph, markdown.Heading, markdown.CodeBlock:
		return true
	case markdown.BlockQuote:
		if depth > 0 {
			return false
		}
		for c := b.FirstChild; c != nil; c = c.Next {
			if c.Kind == markdown.BlockQuote || !richFits(c, 0) {
				return false
			}
		}
		return true
	case markdown.List:
		if depth >= MaxRichIndent {
			return false
		}
		for it := b.FirstChild; it != nil; it = it.Next {
			c := it.FirstChild
			if c != nil && c.Kind != markdown.Paragraph && c.Kind != markdown.List {
				return false
			}
			for ; c != nil; c = c.Next {
				switch c.Kind {
				case markdown.Paragraph, markdown.CodeBlock:
				case markdown.List:
					if !richFits(c, depth+1) {
						return false
					}
				default:
					return false
				}
			}
		}
		return true
	}
	return false
}

// maxTags bounds how deep liftTags nests what it makes.
const maxTags = 32

// liftTags turns matched <strong>, <em> and <del> tags without
// attributes below n into the nodes they stand for:
// markdown.RenderMarkdown writes these tags for emphasis that has no
// delimiters, such as bold that starts with punctuation inside a word.
// With all set it takes <b>, <i> and <s> too; without, they stay raw
// HTML, written back as it was.
func liftTags(n *markdown.Node, all bool) {
	type tag struct {
		kind markdown.Kind
		name string
		node *markdown.Node
	}
	var open []tag // unclosed tags among n's children, outermost first
	for c := n.FirstChild; c != nil; {
		next := c.Next
		if c.Kind != markdown.HTMLInline {
			liftTags(c, all)
			c = next
			continue
		}
		name, ok := strings.CutPrefix(strings.ToLower(c.Literal), "<")
		name, end := strings.CutPrefix(name, "/")
		name, ok2 := strings.CutSuffix(name, ">")
		kind, known := map[string]markdown.Kind{
			"strong": markdown.Strong, "b": markdown.Strong,
			"em": markdown.Emph, "i": markdown.Emph,
			"del": markdown.Strikethrough, "s": markdown.Strikethrough,
		}[name]
		switch {
		case !ok || !ok2 || !known || len(name) == 1 && !all:
		case !end && len(open) == maxTags:
			open = open[:0]
		case !end:
			open = append(open, tag{kind, name, c})
		case len(open) > 0 && open[len(open)-1].name == name:
			t := open[len(open)-1]
			open = open[:len(open)-1]
			f := &markdown.Node{Kind: t.kind, Start: t.node.Start, End: c.End}
			for t.node.Next != c {
				k := t.node.Next
				k.Unlink()
				f.AppendChild(k)
			}
			t.node.InsertBefore(f)
			t.node.Unlink()
			c.Unlink()
			if f.FirstChild == nil {
				f.Unlink()
			}
		default:
			// It closes no tag, or an outer one across another: tags
			// open here cannot nest any more.
			open = open[:0]
		}
		c = next
	}
}

type mdIn struct {
	sb    strings.Builder
	d     *richDoc
	src   string
	first bool
}

func (m *mdIn) para(f ParagraphFormat) int {
	if !m.first {
		m.sb.WriteByte('\n')
	}
	m.first = false
	m.d.paras = append(m.d.paras, f)
	return m.sb.Len()
}

// block adds block b with base format f (quote, list context).
func (m *mdIn) block(b *markdown.Node, f ParagraphFormat, depth int) {
	switch b.Kind {
	case markdown.Paragraph:
		m.para(f)
		m.inlines(b, richRun{})
	case markdown.Heading:
		f.Kind, f.Level, f.Continue = BlockHeading, b.Level, false
		m.para(f)
		m.inlines(b, richRun{})
	case markdown.CodeBlock:
		f.Kind, f.Lang, f.first = BlockCode, firstWord(b.Info), true
		lit := strings.TrimSuffix(b.Literal, "\n")
		for _, l := range strings.Split(lit, "\n") {
			m.para(f)
			m.sb.WriteString(strings.ReplaceAll(l, "\u2028", " "))
			f.first = false
		}
	case markdown.BlockQuote:
		f.Quote = true
		start := len(m.d.paras)
		for c := b.FirstChild; c != nil; c = c.Next {
			m.block(c, f, 0)
		}
		if start < len(m.d.paras) {
			m.d.paras[start].qfirst = true
		}
	case markdown.List:
		for it := b.FirstChild; it != nil; it = it.Next {
			itf := ParagraphFormat{Kind: BlockItem, Indent: depth, Quote: f.Quote,
				Ordered: b.List.Ordered, Task: it.Task, Checked: it.Checked}
			if it == b.FirstChild && b.List.Ordered && (b.List.Start != 1 || afterOrdered(b)) {
				itf.start = b.List.Start + 1 // 0 means none
			}
			c := it.FirstChild
			m.para(itf)
			if c != nil && c.Kind == markdown.Paragraph {
				m.inlines(c, richRun{})
				c = c.Next
			}
			for ; c != nil; c = c.Next {
				if c.Kind == markdown.List {
					m.block(c, ParagraphFormat{Quote: f.Quote}, depth+1)
					continue
				}
				m.block(c, ParagraphFormat{Quote: f.Quote, Continue: true, Indent: depth}, depth)
			}
		}
	}
}

// afterOrdered reports whether ordered list b comes right after another
// one ("1." and then "1)"): without a number of its own its first item
// would go on with the numbers of that one.
func afterOrdered(b *markdown.Node) bool {
	return b.Prev != nil && b.Prev.Kind == markdown.List && b.Prev.List.Ordered
}

// refLines returns the source lines no top-level block covers: the
// link reference definitions (and footnote definitions Parse moved),
// kept so an edited source block parsed alone still resolves them.
func refLines(src string, tree *markdown.Node, skip int) string {
	// A block covers whole lines: its Start can be past the line's
	// indentation.
	covered := make([]bool, len(src)+1)
	for b := tree.FirstChild; b != nil; b = b.Next {
		from := max(0, min(b.Start, len(src)))
		if c := b.FirstChild; b.Kind == markdown.Paragraph && c != nil {
			from = max(from, min(c.Start, len(src))) // definitions can come before the text
		}
		from = strings.LastIndexByte(src[:from], '\n') + 1
		for i := from; i < min(b.End, len(src)); i++ {
			covered[i] = true
		}
	}
	var sb strings.Builder
	for i := skip; i < len(src); {
		j := strings.IndexByte(src[i:], '\n')
		end := len(src)
		if j >= 0 {
			end = i + j
		}
		if !covered[i] && strings.TrimSpace(src[i:end]) != "" {
			sb.WriteString(src[i:end])
			sb.WriteByte('\n')
		}
		i = end + 1
	}
	return sb.String()
}

// dropNotes leaves out of refs the lines of footnote definitions that
// the parser dropped, such as a label's second one: they resolve no link,
// and before edited source one would take over from the definition that
// is read there.
func dropNotes(refs string) string {
	var sb strings.Builder
	note := false
	for line := range strings.Lines(refs) {
		if m := noteDef.FindStringIndex(line); m != nil {
			note = true
		} else if note = note && (line[0] == ' ' || line[0] == '\t'); !note {
			sb.WriteString(line)
		}
	}
	return sb.String()
}

// firstWord returns an info string's first word, the language.
func firstWord(s string) string {
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i]
	}
	return s
}

// source keeps top-level block b, the k-th, as source lines.
func (m *mdIn) source(b *markdown.Node, k int) {
	s := m.src[b.Start:max(b.Start, min(b.End, len(m.src)))]
	m.d.srcN++
	id := m.d.srcN
	m.d.srcs[id] = &richSrc{text: s, index: k}
	for _, l := range strings.Split(s, "\n") {
		m.para(ParagraphFormat{Source: true, src: id})
		m.sb.WriteString(l)
	}
}

// inlines adds n's inline content with format run.
func (m *mdIn) inlines(n *markdown.Node, run richRun) {
	for c := n.FirstChild; c != nil; c = c.Next {
		switch c.Kind {
		case markdown.Text:
			m.text(c.Literal, run)
		case markdown.SoftBreak:
			m.text(" ", run)
		case markdown.LineBreak:
			m.text("\u2028", run)
		case markdown.Code:
			r := run
			r.f |= FormatCode
			m.text(c.Literal, r)
		case markdown.Emph, markdown.Strong, markdown.Strikethrough:
			r := run
			r.f |= map[markdown.Kind]TextFormat{markdown.Emph: FormatItalic, markdown.Strong: FormatBold, markdown.Strikethrough: FormatStrikethrough}[c.Kind]
			m.inlines(c, r)
		case markdown.Link:
			r := run
			if r.link == nil {
				r.link, r.title = c.Destination, c.Title
			}
			m.inlines(c, r)
		case markdown.Image:
			r := run
			r.f = 0
			r.img = &InlineImage{Src: c.Destination}
			r.alt, r.imgTitle = oneLine(cleanInput(c.Text())), c.Title
			r.start = m.sb.Len()
			m.sb.WriteString("\uFFFC")
			r.end = m.sb.Len()
			m.d.runs = append(m.d.runs, r)
		case markdown.HTMLInline:
			m.raw(c.Literal, run)
		case markdown.FootnoteReference:
			m.raw("[^"+c.Label+"]", run)
		}
	}
}

// text adds s with format run; line breaks and U+FFFC in it, which the
// model reserves, become spaces or go.
func (m *mdIn) text(s string, run richRun) {
	if s == "" {
		return
	}
	if s != "\u2028" {
		s = strings.NewReplacer("\n", " ", "\r", " ", "\u2028", " ", "\uFFFC", "").Replace(s)
	}
	r := run
	r.start = m.sb.Len()
	m.sb.WriteString(s)
	r.end = m.sb.Len()
	if !r.plain() {
		m.d.runs = append(m.d.runs, r)
	}
}

func (m *mdIn) raw(s string, run richRun) {
	s = strings.NewReplacer("\n", " ", "\r", " ", "\uFFFC", "").Replace(s)
	r := run
	r.raw = true
	r.start = m.sb.Len()
	m.sb.WriteString(s)
	r.end = m.sb.Len()
	m.d.runs = append(m.d.runs, r)
}

// Markdown out: the model becomes a markdown tree.

// tree builds the markdown tree of text and the model.
func (d *richDoc) tree(text string) *markdown.Node {
	doc := &markdown.Node{Kind: markdown.Document}
	t := &mdOut{d: d, text: text, doc: doc}
	t.build()
	// A quote whose paragraphs were all blank has no Markdown form.
	for c := doc.FirstChild; c != nil; {
		next := c.Next
		if c.Kind == markdown.BlockQuote && c.FirstChild == nil {
			prev := c.Prev
			c.Unlink()
			// Without it, the lists on both sides may read as one, and
			// must be written as one.
			if joinLists(prev, next) {
				next = prev.Next
			}
		}
		c = next
	}
	return doc
}

// joinLists moves the items of list b to the end of list a, if they are the
// same kind of list and b goes on where a stops, and removes b.
func joinLists(a, b *markdown.Node) bool {
	if a == nil || b == nil || a.Kind != markdown.List || b.Kind != markdown.List || a.List.Ordered != b.List.Ordered {
		return false
	}
	if a.List.Ordered {
		n := a.List.Start
		for c := a.FirstChild; c != nil; c = c.Next {
			n++
		}
		if b.List.Start != n {
			return false
		}
	}
	a.List.Tight = a.List.Tight && b.List.Tight
	for c := b.FirstChild; c != nil; c = b.FirstChild {
		c.Unlink()
		a.AppendChild(c)
	}
	b.Unlink()
	return true
}

type mdOut struct {
	d     *richDoc
	text  string
	doc   *markdown.Node
	quote *markdown.Node
	stack []mdLevel
	orig  []*markdown.Node // the original document's blocks, parsed when needed
	notes map[string]bool  // the text's footnote labels, found when needed
	owner map[string]int   // where the run of source starts whose definition of a footnote is read
	wrote map[string]bool  // the labels of the footnotes the tree defines so far
}

type mdLevel struct{ list, item *markdown.Node }

func (t *mdOut) container() *markdown.Node {
	if t.quote != nil {
		return t.quote
	}
	return t.doc
}

func (t *mdOut) build() {
	starts := make([]int, len(t.d.paras)+1)
	pos := 0
	for p := range t.d.paras {
		starts[p] = pos
		k := strings.IndexByte(t.text[pos:], '\n')
		if k < 0 {
			pos = len(t.text) + 1
		} else {
			pos += k + 1
		}
	}
	starts[len(t.d.paras)] = len(t.text) + 1
	bounds := func(p int) (int, int) { return starts[p], starts[p+1] - 1 }
	t.ownNotes(bounds)
	for p := 0; p < len(t.d.paras); {
		f := t.d.paras[p]
		a, b := bounds(p)
		if f.Source {
			q := p
			var s string
			s, q = t.run(p, bounds)
			t.quote, t.stack = nil, nil
			t.source(p, f.src, s)
			p = q
			continue
		}
		if f.Quote != (t.quote != nil) || f.Quote && f.qfirst {
			t.stack = nil
			t.quote = nil
			if f.Quote {
				t.quote = &markdown.Node{Kind: markdown.BlockQuote}
				t.doc.AppendChild(t.quote)
			}
		}
		switch f.Kind {
		case BlockCode:
			q := p
			var lines []string
			for q < len(t.d.paras) {
				g := t.d.paras[q]
				if g.Kind != BlockCode || g.Source || g.Quote != f.Quote || g.Continue != f.Continue || g.Indent != f.Indent || g.Lang != f.Lang ||
					q > p && (g.first || g.qfirst) {
					break
				}
				qa, qb := bounds(q)
				// Code holds no pictures: their text stands in.
				lines = append(lines, t.d.plainText(t.text, qa, qb))
				q++
			}
			cb := &markdown.Node{Kind: markdown.CodeBlock, Fenced: true, Info: f.Lang, Literal: strings.Join(lines, "\n") + "\n"}
			t.place(cb, f)
			p = q
			continue
		case BlockItem:
			t.item(f, a, b)
		case BlockHeading:
			t.stack = nil
			h := &markdown.Node{Kind: markdown.Heading, Level: f.Level}
			t.inlines(h, a, b)
			t.container().AppendChild(h)
		default:
			if a == b || strings.TrimSpace(t.text[a:b]) == "" {
				// An empty paragraph has no Markdown form; it still
				// ends a list.
				if !f.Continue {
					t.stack = nil
				}
				break
			}
			para := &markdown.Node{Kind: markdown.Paragraph}
			t.inlines(para, a, b)
			t.place(para, f)
		}
		p++
	}
}

// place adds block n, continuing a list item when f says so.
func (t *mdOut) place(n *markdown.Node, f ParagraphFormat) {
	if f.Continue && f.Indent < len(t.stack) {
		t.stack = t.stack[:f.Indent+1]
		lv := t.stack[f.Indent]
		lv.item.AppendChild(n)
		if n.Kind == markdown.Paragraph {
			lv.list.List.Tight = false
		}
		return
	}
	t.stack = nil
	t.container().AppendChild(n)
}

func (t *mdOut) item(f ParagraphFormat, a, b int) {
	// The item's text, or nil: line breaks alone have no Markdown form.
	p := &markdown.Node{Kind: markdown.Paragraph}
	if t.inlines(p, a, b); p.FirstChild == nil {
		p = nil
	}
	depth := min(f.Indent, len(t.stack))
	t.stack = t.stack[:min(len(t.stack), depth+1)]
	if len(t.stack) == depth+1 && t.stack[depth].list.List.Ordered != f.Ordered {
		t.stack = t.stack[:depth]
	}
	// An item with a number of its own that the list before it would not
	// give starts another list, as the editor shows it: the renderer
	// keeps the two apart with the other delimiter.
	if len(t.stack) == depth+1 && f.Ordered && f.start > 0 {
		l := t.stack[depth].list
		next := l.List.Start
		for c := l.FirstChild; c != nil; c = c.Next {
			next++
		}
		if f.start-1 != next {
			t.stack = t.stack[:depth]
		}
	}
	if len(t.stack) == depth {
		start := 1
		if f.start > 0 {
			start = f.start - 1
		}
		l := &markdown.Node{Kind: markdown.List, List: &markdown.ListData{Ordered: f.Ordered, Start: start, Tight: true, BulletChar: '-', Delimiter: '.'}}
		if depth > 0 && (p == nil || f.Ordered && start != 1) {
			// A nested list starting with an empty item, or numbered
			// from other than 1, cannot follow a paragraph line in a
			// tight list: it would make a heading or run on.
			t.stack[depth-1].list.List.Tight = false
		}
		if depth == 0 {
			t.container().AppendChild(l)
		} else {
			t.stack[depth-1].item.AppendChild(l)
		}
		t.stack = append(t.stack, mdLevel{list: l})
	}
	it := &markdown.Node{Kind: markdown.Item, Task: f.Task, Checked: f.Checked}
	switch {
	case p != nil:
		it.AppendChild(p)
	case f.Task:
		// A task box needs a paragraph to sit before; without one it
		// would land on a nested item's line.
		it.AppendChild(&markdown.Node{Kind: markdown.Paragraph})
	}
	t.stack[depth].list.AppendChild(it)
	t.stack[depth].item = it
}

// pictureSource returns picture r as Markdown for the middle of a kept
// line, a table's included.
func (t *mdOut) pictureSource(r richRun) string {
	doc := &markdown.Node{Kind: markdown.Document}
	p := &markdown.Node{Kind: markdown.Paragraph}
	t.inlines(p, r.start, r.end)
	if p.FirstChild == nil {
		return ""
	}
	doc.AppendChild(p)
	var b bytes.Buffer
	if err := markdown.RenderMarkdown(&b, doc, ownOptions(t.d.opt)); err != nil {
		return r.alt
	}
	s := oneLine(strings.TrimSpace(b.String()))
	return strings.ReplaceAll(strings.ReplaceAll(s, `\|`, "|"), "|", `\|`)
}

// run returns the kept source that starts at paragraph p, and the
// paragraph after it.
func (t *mdOut) run(p int, bounds func(int) (int, int)) (string, int) {
	var lines []string
	id := t.d.paras[p].src
	for ; p < len(t.d.paras) && t.d.paras[p].Source && t.d.paras[p].src == id; p++ {
		a, b := bounds(p)
		// A picture joined onto the source goes in as source.
		lines = append(lines, t.d.replacePictures(t.text, a, b, t.pictureSource))
	}
	return strings.Join(lines, "\n"), p
}

// ownNotes finds the kept source that holds the footnote definitions
// the document's references read, so that a definition of the same label
// anywhere else does not take over.
func (t *mdOut) ownNotes(bounds func(int) (int, int)) {
	t.owner, t.wrote = map[string]int{}, map[string]bool{}
	if t.d.orig == "" || len(noteLabels(t.text, t.d.opt)) == 0 {
		return
	}
	for p := 0; p < len(t.d.paras); {
		f := t.d.paras[p]
		if !f.Source {
			p++
			continue
		}
		s, q := t.run(p, bounds)
		// The parser moves the definitions it reads to the top level;
		// others stay where they are.
		if src, b := t.d.srcs[f.src], t.block(f.src); b != nil && b.Kind == markdown.FootnoteDefinition {
			k := noteKey(b.Label)
			_, ok := t.owner[k]
			if !ok && (s == src.text || slices.ContainsFunc(noteLabels(s, t.d.opt), func(l string) bool { return noteKey(l) == k })) {
				t.owner[k] = p
			}
		}
		p = q
	}
}

// block returns the original block of kept source id, or nil.
func (t *mdOut) block(id int) *markdown.Node {
	src := t.d.srcs[id]
	if src == nil || t.d.orig == "" {
		return nil
	}
	if t.orig == nil {
		// Parsed once per tree: each kept block is taken from it.
		back, _, _ := parseNotes(t.d.orig, t.d.opt)
		for b := back.FirstChild; b != nil; b = b.Next {
			t.orig = append(t.orig, b)
		}
	}
	if src.index < len(t.orig) {
		return t.orig[src.index]
	}
	return nil
}

// keep adds block b of the kept source at paragraph p. A definition in it
// of a footnote that is read from source further down becomes text, as it
// would be read instead.
func (t *mdOut) keep(p int, b *markdown.Node) {
	var second []*markdown.Node
	b.Walk(func(c *markdown.Node, entering bool) bool {
		if !entering || c.Kind != markdown.FootnoteDefinition {
			return true
		}
		k := noteKey(c.Label)
		if _, ok := t.owner[k]; !ok {
			t.owner[k] = p
		}
		if t.owner[k] == p {
			t.wrote[k] = true
		} else if c != b && !t.wrote[k] {
			second = append(second, c)
		}
		return true
	})
	for _, c := range second {
		first := c.FirstChild
		if first == nil || first.Kind != markdown.Paragraph {
			first = &markdown.Node{Kind: markdown.Paragraph}
			c.InsertBefore(first)
		}
		label := &markdown.Node{Kind: markdown.Text, Literal: "[^" + c.Label + "]: "}
		if first.FirstChild != nil {
			first.FirstChild.InsertBefore(label)
		} else {
			first.AppendChild(label)
		}
		for k := c.FirstChild; k != nil; k = c.FirstChild {
			k.Unlink()
			c.InsertBefore(k)
		}
		c.Unlink()
	}
	t.doc.AppendChild(b)
}

// source adds kept-source block id, which starts at paragraph p, with its
// current text s: the original block while s is unchanged, else s parsed
// again.
func (t *mdOut) source(p, id int, s string) {
	if src := t.d.srcs[id]; src != nil && src.text == s {
		if b := t.block(id); b != nil && b.Parent != nil {
			b.Unlink()
			t.keep(p, b)
			return
		}
	}
	// The document's reference definitions go along, so its links
	// still resolve; they make no blocks.
	// Before s, so a block s leaves open cannot take them in. So does a
	// paragraph that refers to s's footnotes and, for s's references, a
	// definition of each of the document's other footnotes; those blocks
	// start before s and are left out.
	if t.notes == nil {
		t.notes = map[string]bool{}
		for _, l := range noteLabels(t.text, t.d.opt) {
			t.notes[noteKey(l)] = true
		}
	}
	own := noteLabels(s, t.d.opt)
	done := map[string]bool{}
	for _, l := range own {
		done[noteKey(l)] = true
	}
	var pre strings.Builder
	// A second definition of a label is not read, so it is made text
	// below: one of the label goes before s.
	for _, l := range own {
		if at, ok := t.owner[noteKey(l)]; ok && at != p {
			pre.WriteString("[^" + l + "]: x\n")
		}
	}
	if len(t.notes) > 0 {
		for _, m := range noteRef.FindAllStringSubmatch(s, -1) {
			if k := noteKey(m[1]); t.notes[k] && !done[k] {
				done[k] = true
				pre.WriteString("[^" + m[1] + "]: x\n")
			}
		}
	}
	if pre.Len() > 0 {
		pre.WriteByte('\n')
	}
	// The paragraph is there without footnotes too: an indented s would
	// go on with a definition before it.
	pre.WriteString(t.d.refs + "\n" + noteRefs(own))
	if len(own) == 0 {
		pre.WriteString("x\n\n")
	}
	before := pre.String()
	back := markdown.Parse([]byte(before+s), t.d.opt)
	before, s, back = escapeUnusedRefs(before, s, t.d.refs, back, t.d.opt)
	if e := escapeExtraCells(before+s, back, len(before)); e != s {
		back = markdown.Parse([]byte(before+e), t.d.opt)
	}
	for b := back.FirstChild; b != nil; {
		next := b.Next
		if b.Start >= len(before) {
			t.keep(p, b)
		}
		b = next
	}
}

// defStart matches what may be the start of a link reference definition
// or a footnote definition, for its label: also in a list or quote, with
// a label over several lines, and right after the "]:" of the one before.
var defStart = regexp.MustCompile(`(?m)^(?:\]:)?[ \t>*+\-0-9.)]*\[((?:[^\[\]\\]|\\(?s:.))+)\]:`)

// refKey is the form in which the parser compares link labels.
func refKey(label string) string {
	return noteKey(strings.Join(strings.Fields(label), " "))
}

// keepsRefs reports whether every link, picture and footnote reference
// in a is in b too, with the same destination.
func keepsRefs(a, b *markdown.Node) bool {
	type ref struct {
		kind               markdown.Kind
		dest, title, label string
	}
	n := map[ref]int{}
	count := func(tree *markdown.Node, by int) {
		tree.Walk(func(c *markdown.Node, entering bool) bool {
			if entering && (c.Kind == markdown.Link || c.Kind == markdown.Image || c.Kind == markdown.FootnoteReference) {
				n[ref{c.Kind, c.Destination, c.Title, c.Label}] += by
			}
			return true
		})
	}
	count(a, 1)
	count(b, -1)
	for _, left := range n {
		if left > 0 {
			return false
		}
	}
	return true
}

// maxRefTries bounds the parses in escapeUnusedRefs.
const maxRefTries = 16

// escapeUnusedRefs returns s, source the user edited, with the
// definitions in it that nothing refers to escaped into plain text: such
// a definition makes no node in back, the parse of pre+s, so its text
// would be on screen but not in the output. refs are the document's
// reference definitions in pre. It also returns what now goes before s,
// and the parse of both.
//
// The definitions that links in s use go before s too. An escaped one is
// the start of a paragraph that can take in the lines after it, so a
// definition there may become text, but then its links still work.
func escapeUnusedRefs(pre, s, refs string, back *markdown.Node, opt *markdown.Options) (string, string, *markdown.Node) {
	defs := unshownDefs(pre+s, back, len(pre))
	if len(defs) == 0 {
		return pre, s, back
	}
	used, lines := usedRefs(pre+s, back, len(pre))
	// Only a label's first definition is read, and the document's are
	// before those in s.
	for _, m := range defStart.FindAllStringSubmatch(refs, -1) {
		delete(used, sourceKey(m[1]))
	}
	unused := defs[:0]
	for _, d := range defs {
		l := linkLabel.FindString(s[d:])
		k := sourceKey(strings.TrimSuffix(strings.TrimPrefix(l, "["), "]"))
		if used[k] {
			delete(used, k)
		} else {
			unused = append(unused, d)
		}
	}
	if len(unused) == 0 {
		return pre, s, back
	}
	before := lines + pre
	out, tree := s, (*markdown.Node)(nil)
	var at []int
	tries := 0
	// Escaping them all works but for odd cases, such as a backquote in
	// one that now pairs with a later one: then halves are tried, to
	// leave out those that would lose a link or a footnote.
	var add func(defs []int)
	add = func(defs []int) {
		if len(defs) == 0 || tries == maxRefTries {
			return
		}
		tries++
		with := slices.Concat(at, defs)
		e := escapeAt(s, with)
		if b := markdown.Parse([]byte(before+e), opt); keepsRefs(back, b) {
			at, out, tree = with, e, b
			return
		}
		if len(defs) > 1 {
			add(defs[:len(defs)/2])
			add(defs[len(defs)/2:])
		}
	}
	add(unused)
	if tree == nil {
		return pre, s, back
	}
	return before, out, tree
}

// linkLabel matches a link label, a definition's included.
var linkLabel = regexp.MustCompile(`\[(?:[^\[\]\\]|\\(?s:.))+\]`)

// linePrefix matches a line break in a label with the quote marks and
// indentation after it, which are not the label's.
var linePrefix = regexp.MustCompile(`\n[ \t>]*`)

// sourceKey is refKey for a label as it is in the source.
func sourceKey(label string) string {
	return refKey(linePrefix.ReplaceAllString(label, " "))
}

// usedRefs returns the labels by which links and pictures in src[skip:]
// refer to definitions, given src's parse, and a definition of each.
func usedRefs(src string, tree *markdown.Node, skip int) (map[string]bool, string) {
	used := map[string]bool{}
	var sb strings.Builder
	tree.Walk(func(n *markdown.Node, entering bool) bool {
		if !entering || n.Kind != markdown.Link && n.Kind != markdown.Image || n.Start < skip || n.End > len(src) || n.End <= n.Start {
			return true
		}
		// "[text][label]", "[label][]" or "[label]"; other links do not
		// end in a bracket.
		s, ok := strings.CutSuffix(src[n.Start:n.End], "]")
		if !ok {
			return true
		}
		s = strings.TrimSuffix(s, "][")
		i := len(s) - 1
		for ; i >= 0; i-- {
			if s[i] == '[' && (len(s[:i])-len(strings.TrimRight(s[:i], `\`)))%2 == 0 {
				break
			}
		}
		label := linePrefix.ReplaceAllString(s[i+1:], " ")
		for _, l := range []string{label, strings.ReplaceAll(label, `\|`, "|")} { // in a table, "\|" is a "|"
			if k := refKey(l); !used[k] {
				used[k] = true
				sb.WriteString("[" + l + "]: <" + refEscaper.Replace(n.Destination) + "> \"" + refEscaper.Replace(n.Title) + "\"\n")
			}
		}
		return true
	})
	if sb.Len() > 0 {
		sb.WriteByte('\n')
	}
	return used, sb.String()
}

// refEscaper escapes the destination and title of a definition.
var refEscaper = strings.NewReplacer(`\`, `\\`, "<", `\<`, ">", `\>`, `"`, `\"`, "&", `\&`, "\n", "&#10;", "\r", "&#13;")

// unshownDefs returns where in src[skip:] the labels start of the link
// reference and footnote definitions that tree, src's parse, shows
// nothing of.
func unshownDefs(src string, tree *markdown.Node, skip int) []int {
	s := src[skip:]
	var defs []int // the "[" of each
	for from := 0; ; {
		m := defStart.FindStringSubmatchIndex(s[from:])
		if m == nil {
			break
		}
		defs = append(defs, from+m[2]-1)
		from += m[3]
	}
	if defs == nil {
		return nil
	}
	// The bytes tree shows, as steps up and down: a definition can share
	// a paragraph with text, so a block's range does not tell.
	steps := make([]int, len(s)+1)
	tree.Walk(func(n *markdown.Node, entering bool) bool {
		if !entering || n.Start < skip || n.Start >= len(src) {
			return true
		}
		end := n.End
		switch n.Kind {
		case markdown.FootnoteDefinition:
			// The one of a label that is read is moved to the top level.
			// A second one can be a node too, where it stands.
			if n.Parent != tree {
				return false
			}
			end = n.Start + 1
		case markdown.Text, markdown.Code, markdown.HTMLInline, markdown.Link, markdown.Image,
			markdown.FootnoteReference, markdown.CodeBlock, markdown.HTMLBlock, markdown.TableCell:
		default:
			return true
		}
		if end > n.Start {
			steps[n.Start-skip]++
			steps[min(end, len(src))-skip]--
		}
		return true
	})
	at, shown := 0, 0
	unshown := defs[:0]
	for _, open := range defs {
		for ; at <= open; at++ {
			shown += steps[at]
		}
		if shown == 0 {
			unshown = append(unshown, open)
		}
	}
	return unshown
}

// escapeAt returns s with a "\\" before each of the offsets in at, which
// are in order.
func escapeAt(s string, at []int) string {
	var sb strings.Builder
	pos := 0
	for _, i := range at {
		sb.WriteString(s[pos:i])
		sb.WriteByte('\\')
		pos = i
	}
	sb.WriteString(s[pos:])
	return sb.String()
}

// escapeExtraCells returns src[skip:], source the user edited, with the
// "|" escaped that start more cells than a table in tree, src's parse,
// has columns: Markdown drops such cells, so their text would be on
// screen but not in the output. It stays in the row's last cell.
func escapeExtraCells(src string, tree *markdown.Node, skip int) string {
	var at []int // the bars to escape
	tree.Walk(func(n *markdown.Node, entering bool) bool {
		if !entering || n.Kind != markdown.TableRow || n.Start < skip || n.Prev == nil {
			return true
		}
		line, _, _ := strings.Cut(src[min(n.Start, len(src)):], "\n")
		body := strings.TrimRight(line, " \t")
		i := len(body) - len(strings.TrimLeft(body, " \t"))
		if strings.HasPrefix(body[i:], "|") {
			i++
		}
		if strings.HasSuffix(body, "|") && len(body) > i && !strings.HasSuffix(body, `\|`) {
			body = body[:len(body)-1]
		}
		cells := 1
		for ; i < len(body); i++ {
			switch {
			case body[i] == '\\' && i+1 < len(body) && body[i+1] == '|':
				i++
			case body[i] == '|':
				if cells++; cells > len(n.Parent.Align) {
					at = append(at, n.Start+i)
				}
			}
		}
		return true
	})
	if len(at) == 0 {
		return src[skip:]
	}
	slices.Sort(at)
	var sb strings.Builder
	pos := skip
	for _, i := range at {
		sb.WriteString(src[pos:i])
		sb.WriteByte('\\')
		pos = i
	}
	sb.WriteString(src[pos:])
	return sb.String()
}

// breakFormat is the format of the piece of a hard line break while
// inlines works, which no run of text has.
const breakFormat = ^TextFormat(0)

// inlines adds the inline content of text[a:b] to n.
func (t *mdOut) inlines(n *markdown.Node, a, b int) {
	type piece struct {
		a, b  int
		r     richRun
		keepF TextFormat // a hard break: the formats around it
	}
	var ps []piece
	pos := a
	add := func(x, y int, r richRun) {
		// Split at hard line breaks.
		for x < y {
			k := strings.Index(t.text[x:y], "\u2028")
			if k < 0 {
				ps = append(ps, piece{a: x, b: y, r: r})
				return
			}
			if k > 0 {
				ps = append(ps, piece{a: x, b: x + k, r: r})
			}
			ps = append(ps, piece{a: x + k, b: x + k + len("\u2028"), r: richRun{f: breakFormat}})
			x += k + len("\u2028")
		}
	}
	for _, r := range t.d.runsIn(a, b) {
		if r.start > pos {
			add(pos, r.start, richRun{})
		}
		add(max(r.start, a), min(r.end, b), r)
		pos = min(r.end, b)
	}
	if pos < b {
		add(pos, b, richRun{})
	}
	// Wrappers in the order they nest when they start together.
	const (
		wLink = iota
		wStrike
		wStrong
		wEmph
		wN
	)
	wants := func(r richRun) [wN]bool {
		var w [wN]bool
		if r.f == breakFormat && !r.raw && r.img == nil {
			return w // a line break
		}
		_, isStr := r.link.(string)
		w[wLink] = isStr
		w[wStrike] = r.f&FormatStrikethrough != 0 && r.img == nil
		w[wStrong] = r.f&FormatBold != 0 && r.img == nil
		w[wEmph] = r.f&FormatItalic != 0 && r.img == nil
		return w
	}
	isBreak := func(r richRun) bool { return r.f == breakFormat && !r.raw && r.img == nil }
	// A hard break at the start or end of a block has no Markdown form
	// (a backslash there is text).
	for len(ps) > 0 && isBreak(ps[0].r) {
		ps = ps[1:]
	}
	for len(ps) > 0 && isBreak(ps[len(ps)-1].r) {
		ps = ps[:len(ps)-1]
	}
	// Spaces at the ends of emphasis go outside it, where they look the
	// same: "**a **b" is not bold in Markdown. First the spaces at the
	// ends of the pieces become pieces of their own.
	var sp []piece
	isSpace := func(p piece) bool {
		return !isBreak(p.r) && p.r.img == nil && !p.r.raw && p.r.f&FormatCode == 0 && strings.TrimSpace(t.text[p.a:p.b]) == ""
	}
	const emphasis = FormatBold | FormatItalic | FormatStrikethrough
	for _, p := range ps {
		if isBreak(p.r) || p.r.img != nil || p.r.raw || p.r.f&FormatCode != 0 || p.r.f&emphasis == 0 {
			sp = append(sp, p)
			continue
		}
		s := t.text[p.a:p.b]
		x := p.b - len(strings.TrimLeftFunc(s, unicode.IsSpace))
		y := max(x, p.a+len(strings.TrimRightFunc(s, unicode.IsSpace)))
		for _, q := range [][2]int{{p.a, x}, {x, y}, {y, p.b}} {
			if q[0] < q[1] {
				sp = append(sp, piece{a: q[0], b: q[1], r: p.r})
			}
		}
	}
	for _, f := range []TextFormat{FormatBold, FormatItalic, FormatStrikethrough} {
		has := func(i int) bool {
			return i >= 0 && i < len(sp) && !isBreak(sp[i].r) && sp[i].r.img == nil && sp[i].r.f&f != 0
		}
		// trim clears f from the spaces from i on in direction d, up to
		// the first thing that is not one.
		trim := func(i, d int) {
			for ; i >= 0 && i < len(sp) && (isBreak(sp[i].r) || isSpace(sp[i])); i += d {
				if !isBreak(sp[i].r) {
					sp[i].r.f &^= f
				}
			}
		}
		// next is the piece beside i in direction d, over line breaks.
		next := func(i, d int) int {
			for i += d; i >= 0 && i < len(sp) && isBreak(sp[i].r); i += d {
			}
			return i
		}
		for i := range sp {
			if has(i) && isSpace(sp[i]) && !has(next(i, -1)) {
				trim(i, 1)
			}
		}
		for i := len(sp) - 1; i >= 0; i-- {
			if has(i) && isSpace(sp[i]) && !has(next(i, 1)) {
				trim(i, -1)
			}
		}
	}
	ps = ps[:0]
	for _, p := range sp {
		if n := len(ps); n > 0 && ps[n-1].b == p.a && !isBreak(p.r) && !isBreak(ps[n-1].r) && ps[n-1].r.same(p.r) {
			ps[n-1].b = p.b
			continue
		}
		ps = append(ps, p)
	}
	// A hard break inside a link or emphasis stays inside it: it takes
	// the wrappers both its neighbours want.
	for i := range ps {
		if !isBreak(ps[i].r) {
			continue
		}
		prev, next := ps[i-1].r, richRun{}
		for j := i + 1; j < len(ps); j++ {
			if !isBreak(ps[j].r) {
				next = ps[j].r
				break
			}
		}
		br := richRun{f: breakFormat}
		if linkEq(prev.link, next.link) {
			br.link = prev.link
		}
		br.f = breakFormat
		ps[i].r = br
		ps[i].keepF = prev.f & next.f &^ FormatCode
		if prev.img != nil || next.img != nil {
			ps[i].keepF = 0
		}
	}
	type open struct {
		w    int
		link any
		node *markdown.Node
	}
	var stack []open
	top := func() *markdown.Node {
		if len(stack) == 0 {
			return n
		}
		return stack[len(stack)-1].node
	}
	for i, p := range ps {
		w := wants(p.r)
		if isBreak(p.r) {
			_, isStr := p.r.link.(string)
			w = [wN]bool{wLink: isStr, wStrike: p.keepF&FormatStrikethrough != 0, wStrong: p.keepF&FormatBold != 0, wEmph: p.keepF&FormatItalic != 0}
		}
		// Close what this piece does not want.
		keep := 0
		for keep < len(stack) {
			o := stack[keep]
			if !w[o.w] || o.w == wLink && !linkEq(o.link, p.r.link) {
				break
			}
			keep++
		}
		stack = stack[:keep]
		var isOpen [wN]bool
		for _, o := range stack {
			isOpen[o.w] = true
		}
		// Open the rest, the longest-lasting outermost.
		var need []int
		for k := 0; k < wN; k++ {
			if w[k] && !isOpen[k] {
				need = append(need, k)
			}
		}
		extent := func(k int) int {
			e := 0
			for j := i + 1; j < len(ps) && j < i+64; j++ {
				wj := wants(ps[j].r)
				if !wj[k] || k == wLink && !linkEq(ps[j].r.link, p.r.link) {
					break
				}
				e++
			}
			return e
		}
		for x := 1; x < len(need); x++ {
			for y := x; y > 0 && extent(need[y]) > extent(need[y-1]); y-- {
				need[y], need[y-1] = need[y-1], need[y]
			}
		}
		for _, k := range need {
			kind := map[int]markdown.Kind{wLink: markdown.Link, wStrike: markdown.Strikethrough, wStrong: markdown.Strong, wEmph: markdown.Emph}[k]
			nd := &markdown.Node{Kind: kind}
			if k == wLink {
				nd.Destination, nd.Title = p.r.link.(string), p.r.title
			}
			top().AppendChild(nd)
			stack = append(stack, open{w: k, link: p.r.link, node: nd})
		}
		s := t.text[p.a:p.b]
		var leaf *markdown.Node
		switch {
		case isBreak(p.r):
			leaf = &markdown.Node{Kind: markdown.LineBreak}
		case p.r.img != nil:
			if src, ok := p.r.img.Src.(string); ok {
				leaf = &markdown.Node{Kind: markdown.Image, Destination: src, Title: p.r.imgTitle}
				if p.r.alt != "" {
					leaf.AppendChild(&markdown.Node{Kind: markdown.Text, Literal: p.r.alt})
				}
			} else if p.r.alt != "" {
				leaf = &markdown.Node{Kind: markdown.Text, Literal: p.r.alt}
			}
		case p.r.raw && s != "[^]": // that one is text until it has a label
			leaf = &markdown.Node{Kind: markdown.HTMLInline, Literal: s}
		case p.r.f&FormatCode != 0:
			leaf = &markdown.Node{Kind: markdown.Code, Literal: s}
		default:
			leaf = &markdown.Node{Kind: markdown.Text, Literal: s}
		}
		if leaf != nil {
			top().AppendChild(leaf)
		}
	}
	// Emphasis or a link left empty (a picture with no form) has no
	// Markdown form: drop it.
	pruneEmpty(n)
}

// pruneEmpty removes emphasis with no content below n.
func pruneEmpty(n *markdown.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.Next
		switch c.Kind {
		case markdown.Emph, markdown.Strong, markdown.Strikethrough:
			pruneEmpty(c)
			if c.FirstChild == nil {
				c.Unlink()
			}
		case markdown.Link:
			pruneEmpty(c)
		}
		c = next
	}
}

// ownOptions returns opt for writing the editor's own content: with no
// size limit unless opt sets one, as an error would lose the user's text.
func ownOptions(opt *markdown.Options) *markdown.Options {
	o := markdown.GFM
	if opt != nil {
		o = *opt
	}
	if o.MaxMarkdownBytes == 0 {
		o.MaxMarkdownBytes = -1
	}
	return &o
}

// markdown writes the content as Markdown.
func (d *richDoc) markdown(text string) string {
	var b bytes.Buffer
	if err := markdown.RenderMarkdown(&b, d.tree(text), ownOptions(d.opt)); err != nil {
		return ""
	}
	return b.String()
}

// html writes the content as an HTML fragment, with raw HTML, unsafe
// links and footnotes nothing refers to dropped.
func (d *richDoc) html(text string) string { return d.renderHTML(d.shown(text, true)) }

// fragmentHTML is html for a copied part of a document, which keeps
// footnotes referred to elsewhere.
func (d *richDoc) fragmentHTML(text string) string {
	doc := d.tree(text)
	numberNotes(doc, true)
	return d.renderHTML(doc)
}

func (d *richDoc) renderHTML(doc *markdown.Node) string {
	o := markdown.GFM
	if d.opt != nil {
		o = *d.opt
	}
	o.SafeHTML = true
	var b bytes.Buffer
	markdown.RenderHTML(&b, doc, &o)
	return b.String()
}
