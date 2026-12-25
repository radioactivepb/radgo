package markdown

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/web/html"
)

// FromHTMLOptions controls FromHTML and FromHTMLNode. The zero value
// writes GitHub Flavored Markdown, drops the tags of elements that have
// no Markdown form and uses the default limits.
type FromHTMLOptions struct {
	// Syntax is the Markdown the output is written for; nil means GFM.
	// Tables, strikethrough and task lists are written only when it
	// enables them (Tables, Strikethrough, TaskLists); otherwise a table
	// becomes one paragraph per row with " | " between the cells, <del>
	// is an unknown element and a list item's checkbox is dropped. The
	// characters it gives a meaning to are escaped in text (a "|" only
	// with Tables, a "~" with Strikethrough).
	Syntax *Options

	// KeepUnknown keeps the tags of elements that have no Markdown form
	// (<sup>, <u>, <mark>, <dl>, <details>, custom elements and the like)
	// as raw HTML around their converted content. By default their tags
	// are dropped and their content kept. Attributes are kept except
	// event handlers (on...) and names Markdown's raw HTML syntax cannot
	// hold. Elements without document content (<script>, <style>,
	// <head>, form controls, <iframe>, <video>, <svg> and the like) are
	// always dropped with their content.
	KeepUnknown bool

	// MaxDepth bounds how deep in the element tree conversion goes: the
	// content of an element nested deeper is kept as plain text. Zero
	// means DefaultFromHTMLMaxDepth; a negative value means no limit
	// (only for trees of trusted depth: conversion recurses). FromHTML
	// also parses with this depth (web/html Parser.MaxDepth).
	MaxDepth int

	// MaxBytes bounds the HTML FromHTML accepts and the Markdown either
	// function writes, in bytes; past it they return an error wrapping
	// ErrTooLarge. Zero means DefaultFromHTMLMaxBytes; a negative value
	// means no limit.
	MaxBytes int
}

// DefaultFromHTMLMaxDepth is the default for FromHTMLOptions.MaxDepth,
// web/html's DefaultMaxDepth.
const DefaultFromHTMLMaxDepth = html.DefaultMaxDepth

// DefaultFromHTMLMaxBytes is the default for FromHTMLOptions.MaxBytes:
// 32 MiB.
const DefaultFromHTMLMaxBytes = 32 << 20

// FromHTML converts HTML to Markdown. src is UTF-8 text, a whole
// document or a fragment such as the text/html of a clipboard; bytes in
// another encoding can be parsed with web/html and given to
// FromHTMLNode. A nil opt means the zero FromHTMLOptions. The error wraps
// ErrTooLarge when src or the output is over opt.MaxBytes.
//
// The output, parsed with opt.Syntax, gives the document FromHTML built
// from the HTML, whatever text the HTML holds: characters Markdown would
// read as markup are escaped. See the package documentation for how
// elements map and what is lost.
func FromHTML(src []byte, opt *FromHTMLOptions) ([]byte, error) {
	o := fromHTMLDefaults(opt)
	if o.MaxBytes >= 0 && len(src) > o.MaxBytes {
		return nil, fmt.Errorf("%w: HTML over %d bytes (FromHTMLOptions.MaxBytes)", ErrTooLarge, o.MaxBytes)
	}
	p := html.Parser{MaxDepth: o.MaxDepth}
	return fromHTMLNode(p.ParseString(string(src)), o)
}

// FromHTMLNode converts a parsed HTML tree to Markdown: a document, an
// element or a fragment node. Of a document only the body is converted.
// The tree is not changed. A nil opt means the zero FromHTMLOptions. The
// error wraps ErrTooLarge when the output is over opt.MaxBytes.
func FromHTMLNode(n *html.Node, opt *FromHTMLOptions) ([]byte, error) {
	return fromHTMLNode(n, fromHTMLDefaults(opt))
}

func fromHTMLDefaults(opt *FromHTMLOptions) FromHTMLOptions {
	var o FromHTMLOptions
	if opt != nil {
		o = *opt
	}
	if o.Syntax == nil {
		o.Syntax = &GFM
	}
	if o.MaxDepth == 0 {
		o.MaxDepth = DefaultFromHTMLMaxDepth
	}
	if o.MaxBytes == 0 {
		o.MaxBytes = DefaultFromHTMLMaxBytes
	}
	return o
}

func fromHTMLNode(n *html.Node, o FromHTMLOptions) ([]byte, error) {
	doc := htmlToTree(n, o)
	return writeMarkdown(doc, o.Syntax, o.MaxBytes)
}

// htmlToTree builds the Markdown tree FromHTMLNode writes.
func htmlToTree(n *html.Node, o FromHTMLOptions) *Node {
	c := &h2m{opt: o, syn: *o.Syntax, explicit: map[*Node]bool{}}
	c.maxPadded = c.syn.MaxPaddedCells
	if c.maxPadded == 0 {
		c.maxPadded = DefaultMaxPaddedCells
	}
	doc := &Node{Kind: Document}
	b := &blockCtx{parent: doc}
	if n != nil {
		c.markBlocky(n)
		if n.Type == html.DocumentNode {
			if body := n.Find(func(e *html.Node) bool { return e.IsHTML("body") }); body != nil {
				n = body
			}
		}
		switch n.Type {
		case html.DocumentNode, html.DocumentFragmentNode:
			c.blockChildren(n, b, 0)
		default:
			c.blockNode(n, b, 0)
		}
	}
	c.closePara(b)
	c.finishBlocks(doc)
	return doc
}

// h2m holds the state of one HTML to Markdown conversion.
type h2m struct {
	opt       FromHTMLOptions
	syn       Options
	explicit  map[*Node]bool // paragraphs that came from a <p>
	maxPadded int
	padded    int
	inItem    int // list items open around the current block
	blocky    map[*html.Node]bool
}

// blockCtx is a block container being filled; para is the paragraph
// that collects its loose inline content, if one is open.
type blockCtx struct {
	parent *Node
	para   *inlineCtx
}

// inlineMode says what a line break and a block boundary become inside
// inline content.
type inlineMode uint8

const (
	modePara    inlineMode = iota // a hard line break
	modeOneLine                   // a space: headings and table cells
)

// inlineCtx collects inline content into root, collapsing white space
// as CSS does for white-space: normal.
type inlineCtx struct {
	root      *Node
	mode      inlineMode
	space     bool // the last thing added ends in white space (or nothing was added)
	content   bool // something visible was added
	needBreak bool // a block boundary was passed: break before the next content
	inLink    bool
}

func isHTMLSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f'
}

// Element classes.
var (
	// h2mSkip have no document content: dropped with their content.
	h2mSkip = setOf("head", "title", "script", "style", "template", "noscript", "meta", "link", "base",
		"input", "select", "textarea", "option", "optgroup", "datalist", "button", "iframe", "object", "embed",
		"canvas", "svg", "math", "video", "audio", "source", "track", "param", "frame", "frameset",
		"noframes", "noembed", "map", "area", "col", "colgroup", "slot", "dialog", "portal", "selectedcontent")
	// h2mBlock are block elements: a paragraph around them ends.
	h2mBlock = setOf("address", "article", "aside", "blockquote", "center", "details", "dd", "dir", "div", "dl",
		"dt", "fieldset", "figcaption", "figure", "footer", "form", "h1", "h2", "h3", "h4", "h5", "h6",
		"header", "hgroup", "hr", "li", "main", "menu", "nav", "ol", "p", "pre", "section", "summary",
		"table", "caption", "thead", "tbody", "tfoot", "tr", "td", "th", "ul", "legend", "search",
		"html", "body", "listing", "xmp", "plaintext")
	// h2mPlain are wrappers without a meaning of their own: their tags
	// are always dropped, even with KeepUnknown.
	h2mPlain = setOf("html", "body", "div", "span", "section", "article", "header", "footer", "main", "nav",
		"aside", "hgroup", "font", "center", "form", "fieldset", "label", "picture", "search", "legend",
		"bdi", "bdo", "nobr", "time", "data", "wbr", "tbody", "thead", "tfoot", "tr", "td", "th", "caption",
		"li", "dir", "menu", "listing", "xmp", "plaintext", "output", "meter", "progress", "a", "img")
	// htmlBlock6 are CommonMark's type 6 HTML block names, which can
	// interrupt a paragraph; such tags are never kept inline.
	htmlBlock6 = setOf("address", "article", "aside", "base", "basefont", "blockquote", "body", "caption",
		"center", "col", "colgroup", "dd", "details", "dialog", "dir", "div", "dl", "dt", "fieldset",
		"figcaption", "figure", "footer", "form", "frame", "frameset", "h1", "h2", "h3", "h4", "h5", "h6",
		"head", "header", "hr", "html", "iframe", "legend", "li", "link", "main", "menu", "menuitem", "nav",
		"noframes", "ol", "optgroup", "option", "p", "param", "search", "section", "summary", "table",
		"tbody", "td", "tfoot", "th", "thead", "title", "tr", "track", "ul")
	h2mVoid = setOf("area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "source",
		"track", "wbr")
)

func setOf(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// isElem reports whether n is an HTML element with one of the names.
func isElem(n *html.Node, names map[string]bool) bool {
	return n.Type == html.ElementNode && n.Namespace == html.HTMLNS && names[n.Data]
}

func (c *h2m) skip(n *html.Node) bool {
	if n.Type != html.ElementNode {
		return n.Type != html.TextNode
	}
	if n.Namespace != html.HTMLNS {
		return true // stray SVG or MathML content
	}
	return h2mSkip[n.Data]
}

// hasBlock reports whether n contains a block element, not counting
// skipped subtrees.
func (c *h2m) hasBlock(n *html.Node) bool { return c.blocky[n] }

// markBlocky records, in one pass over the tree, every element that
// contains a block element.
func (c *h2m) markBlocky(root *html.Node) {
	c.blocky = map[*html.Node]bool{}
	root.Descendants(func(d *html.Node) bool {
		if d != root && c.skip(d) {
			return false
		}
		if d != root && isElem(d, h2mBlock) {
			for a := d.Parent; a != nil && !c.blocky[a]; a = a.Parent {
				c.blocky[a] = true
				if a == root {
					break
				}
			}
		}
		return true
	})
}

func (c *h2m) tooDeep(depth int) bool {
	return c.opt.MaxDepth >= 0 && depth > c.opt.MaxDepth
}

// para returns b's open paragraph, opening one if needed.
func (c *h2m) para(b *blockCtx) *inlineCtx {
	if b.para == nil {
		b.para = &inlineCtx{root: &Node{Kind: Paragraph}, space: true}
	}
	return b.para
}

// closePara ends b's paragraph, adding it to b.parent if it has content.
func (c *h2m) closePara(b *blockCtx) {
	if b.para == nil {
		return
	}
	p := b.para
	b.para = nil
	c.finishInline(p)
	if p.root.FirstChild != nil {
		b.parent.AppendChild(p.root)
	}
}

func (c *h2m) blockChildren(n *html.Node, b *blockCtx, depth int) {
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		c.blockNode(ch, b, depth+1)
	}
}

// blockNode converts n, a child of a block container.
func (c *h2m) blockNode(n *html.Node, b *blockCtx, depth int) {
	if c.skip(n) {
		return
	}
	if n.Type == html.TextNode {
		if b.para == nil && strings.TrimFunc(n.Data, isHTMLSpace) == "" {
			return
		}
		c.text(c.para(b), n.Data)
		return
	}
	if c.tooDeep(depth) {
		c.text(c.para(b), n.Text())
		return
	}
	switch n.Data {
	case "p":
		c.closePara(b)
		ic := &inlineCtx{root: &Node{Kind: Paragraph}, space: true}
		c.inlineChildren(n, ic, depth)
		c.finishInline(ic)
		if ic.root.FirstChild != nil {
			c.explicit[ic.root] = true
			b.parent.AppendChild(ic.root)
		}
		return
	case "h1", "h2", "h3", "h4", "h5", "h6":
		c.closePara(b)
		ic := &inlineCtx{root: &Node{Kind: Heading, Level: int(n.Data[1] - '0')}, mode: modeOneLine, space: true}
		c.inlineChildren(n, ic, depth)
		c.finishInline(ic)
		b.parent.AppendChild(ic.root)
		return
	case "hr":
		c.closePara(b)
		b.parent.AppendChild(&Node{Kind: ThematicBreak})
		return
	case "pre", "listing", "xmp", "plaintext":
		c.closePara(b)
		b.parent.AppendChild(c.codeBlock(n))
		return
	case "blockquote":
		c.closePara(b)
		q := &Node{Kind: BlockQuote}
		inner := &blockCtx{parent: q}
		c.blockChildren(n, inner, depth)
		c.closePara(inner)
		b.parent.AppendChild(q)
		return
	case "ul", "ol", "dir", "menu":
		c.closePara(b)
		c.list(n, b, depth)
		return
	case "table":
		c.closePara(b)
		c.table(n, b, depth)
		return
	case "br":
		c.lineBreak(c.para(b))
		return
	}
	if !isElem(n, h2mBlock) && (!c.hasBlock(n) || n.Data == "a" && hasAttr(n, "href")) {
		// Inline content; a link stays a link even around blocks, which
		// are then joined with line breaks.
		c.inlineNode(n, c.para(b), depth)
		return
	}
	// A block container without a Markdown form, or an inline element
	// around blocks: its content becomes blocks of b.
	c.closePara(b)
	open, closeTag := c.keepTags(n)
	if open != "" {
		b.parent.AppendChild(&Node{Kind: HTMLBlock, Literal: open})
	}
	c.blockChildren(n, b, depth)
	c.closePara(b)
	if closeTag != "" {
		b.parent.AppendChild(&Node{Kind: HTMLBlock, Literal: closeTag})
	}
}

// keepTags returns n's start and end tags as raw HTML when KeepUnknown
// keeps them, else "", "".
func (c *h2m) keepTags(n *html.Node) (open, closeTag string) {
	if !c.opt.KeepUnknown || h2mPlain[n.Data] || !validTagName(n.Data) {
		return "", ""
	}
	if n.Data == "del" || n.Data == "s" || n.Data == "strike" {
		if c.syn.Strikethrough {
			return "", ""
		}
	}
	var sb strings.Builder
	sb.WriteByte('<')
	sb.WriteString(n.Data)
	for _, a := range n.Attr {
		if a.Namespace != "" || !validAttrName(a.Key) || len(a.Key) > 2 && strings.EqualFold(a.Key[:2], "on") {
			continue
		}
		sb.WriteByte(' ')
		sb.WriteString(a.Key)
		sb.WriteString(`="`)
		for _, r := range a.Val {
			switch r {
			case '"':
				sb.WriteString("&quot;")
			case '&':
				sb.WriteString("&amp;")
			case '<':
				sb.WriteString("&lt;")
			case '>':
				sb.WriteString("&gt;")
			case '\n':
				sb.WriteString("&#10;")
			case '|':
				sb.WriteString("&#124;") // a table cell would end
			case ']':
				sb.WriteString("&#93;") // a link's text would end
			case '\r':
				sb.WriteString("&#13;")
			case 0:
				sb.WriteRune(utf8.RuneError)
			default:
				sb.WriteRune(r)
			}
		}
		sb.WriteByte('"')
	}
	sb.WriteByte('>')
	if h2mVoid[n.Data] {
		return sb.String(), ""
	}
	return sb.String(), "</" + n.Data + ">"
}

// validTagName reports whether s is a tag name in CommonMark's raw HTML
// syntax: an ASCII letter, then letters, digits and hyphens.
func validTagName(s string) bool {
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || i > 0 && (ch >= '0' && ch <= '9' || ch == '-')) {
			return false
		}
	}
	return s != ""
}

// validAttrName reports whether s is an attribute name in CommonMark's
// raw HTML syntax.
func validAttrName(s string) bool {
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch == '_' || ch == ':' ||
			i > 0 && (ch >= '0' && ch <= '9' || ch == '.' || ch == '-')) {
			return false
		}
	}
	return s != ""
}

// codeBlock converts a <pre>.
func (c *h2m) codeBlock(n *html.Node) *Node {
	lit := cleanText(c.preText(n))
	if lit != "" && !strings.HasSuffix(lit, "\n") {
		lit += "\n"
	}
	if c.inItem > 0 {
		// A line of only white space inside a list item reads as a
		// blank line, whose white space Markdown drops.
		lines := strings.Split(lit, "\n")
		for i, l := range lines {
			if strings.Trim(l, " \t") == "" {
				lines[i] = ""
			}
		}
		lit = strings.Join(lines, "\n")
	}
	info := codeLang(n)
	if info == "" {
		if code := n.FirstChild; code != nil && code.NextSibling == nil && code.IsHTML("code") {
			info = codeLang(code)
		}
	}
	return &Node{Kind: CodeBlock, Fenced: true, Literal: lit, Info: info}
}

// preText returns the text of code as it shows: its text, with a line
// break for each <br> and where a block inside it starts or ends (table
// cells stay on their row's line). Elements without document content are
// left out.
func (c *h2m) preText(n *html.Node) string {
	var sb strings.Builder
	ended := false // a block ended: what follows starts a new line
	newLine := func() {
		if sb.Len() > 0 && !strings.HasSuffix(sb.String(), "\n") {
			sb.WriteByte('\n')
		}
		ended = false
	}
	block := func(d *html.Node) bool { return isElem(d, h2mBlock) && d.Data != "td" && d.Data != "th" }
	for d := n.FirstChild; d != nil; { // not recursive: any tree depth
		skip := c.skip(d)
		switch {
		case skip:
		case d.Type == html.TextNode:
			if d.Data != "" {
				if ended {
					newLine()
				}
				sb.WriteString(d.Data)
			}
		case d.IsHTML("br"):
			if ended {
				newLine()
			}
			sb.WriteByte('\n')
		case block(d):
			newLine()
		}
		if !skip && d.FirstChild != nil {
			d = d.FirstChild
			continue
		}
		for d != n {
			ended = ended || block(d)
			if d.NextSibling != nil {
				d = d.NextSibling
				break
			}
			d = d.Parent
		}
		if d == n {
			break
		}
	}
	return sb.String()
}

// codeLang returns the language a "language-x" or "lang-x" class names.
func codeLang(n *html.Node) string {
	cls, _ := n.Attrib("class")
	for _, f := range strings.Fields(cls) {
		for _, p := range []string{"language-", "lang-"} {
			if len(f) > len(p) && strings.EqualFold(f[:len(p)], p) {
				return f[len(p):]
			}
		}
	}
	return ""
}

// cleanText replaces NUL, which Markdown cannot hold, and carriage
// returns, which it reads as line endings.
func cleanText(s string) string {
	if strings.IndexByte(s, 0) < 0 && strings.IndexByte(s, '\r') < 0 {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "\x00", "\uFFFD")
}

// list converts a <ul> or <ol>.
func (c *h2m) list(n *html.Node, b *blockCtx, depth int) {
	ld := &ListData{Tight: true, BulletChar: '-'}
	if n.Data == "ol" {
		ld.Ordered, ld.Delimiter, ld.Start = true, '.', 1
		if s, ok := n.Attrib("start"); ok {
			if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && v >= 0 && v <= 999999999 {
				ld.Start = v
			}
		}
	}
	l := &Node{Kind: List, List: ld}
	var item *blockCtx
	newItem := func() {
		if item != nil {
			c.closePara(item)
		}
		it := &Node{Kind: Item, List: &ListData{Ordered: ld.Ordered, Start: ld.Start, Delimiter: ld.Delimiter, BulletChar: ld.BulletChar, Tight: true}}
		l.AppendChild(it)
		item = &blockCtx{parent: it}
	}
	c.inItem++
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if c.skip(ch) {
			continue
		}
		if ch.Type == html.ElementNode && ch.Data == "li" && !c.tooDeep(depth+1) {
			newItem()
			c.listItem(ch, item, depth+1)
			continue
		}
		// Content outside an <li> (often a nested list) goes into the
		// item before it.
		if item == nil {
			if ch.Type == html.TextNode && strings.TrimFunc(ch.Data, isHTMLSpace) == "" {
				continue
			}
			newItem()
		}
		c.blockNode(ch, item, depth+1)
	}
	c.inItem--
	if item != nil {
		c.closePara(item)
	}
	if l.FirstChild != nil {
		b.parent.AppendChild(l)
	}
}

func (c *h2m) listItem(li *html.Node, item *blockCtx, depth int) {
	it := item.parent
	first := true
	for ch := li.FirstChild; ch != nil; ch = ch.NextSibling {
		if first {
			if ch.Type == html.TextNode && strings.TrimFunc(ch.Data, isHTMLSpace) == "" {
				continue
			}
			if ch.IsHTML("input") {
				if t, _ := ch.Attrib("type"); strings.EqualFold(t, "checkbox") && c.syn.TaskLists {
					it.Task = true
					_, it.Checked = ch.Attrib("checked")
				}
			}
			first = false
		}
		c.blockNode(ch, item, depth)
	}
}

// table converts a <table>: to a GFM table when the syntax has tables,
// else to a paragraph per row.
func (c *h2m) table(n *html.Node, b *blockCtx, depth int) {
	var rows [][]*html.Node
	var caption *html.Node
	var addRows func(p *html.Node, d int)
	addRows = func(p *html.Node, d int) {
		for ch := p.FirstChild; ch != nil; ch = ch.NextSibling {
			switch {
			case ch.IsHTML("tr"):
				var cells []*html.Node
				for td := ch.FirstChild; td != nil; td = td.NextSibling {
					if td.IsHTML("td", "th") {
						cells = append(cells, td)
					}
				}
				rows = append(rows, cells)
			case ch.IsHTML("thead", "tbody", "tfoot") && d == 0:
				addRows(ch, 1)
			case ch.IsHTML("caption") && caption == nil:
				caption = ch
			}
		}
	}
	addRows(n, 0)
	if caption != nil {
		c.blockChildren(caption, b, depth+1)
		c.closePara(b)
	}
	if len(rows) == 0 {
		return
	}
	// Cells added for colspan and to fill short rows count against
	// MaxPaddedCells; written cells cost input bytes.
	cols := 0
	written := 0
	for _, r := range rows {
		w := 0
		for _, td := range r {
			w += colspan(td)
		}
		cols = max(cols, w)
		written += len(r)
	}
	pad := len(rows)*cols - written
	if cols == 0 {
		return
	}
	if !c.syn.Tables || c.maxPadded >= 0 && c.padded+pad > c.maxPadded {
		for _, r := range rows {
			ic := &inlineCtx{root: &Node{Kind: Paragraph}, space: true}
			for i, td := range r {
				if i > 0 {
					c.text(ic, " | ")
				}
				c.inlineChildren(td, ic, depth+2)
			}
			c.finishInline(ic)
			if ic.root.FirstChild != nil {
				b.parent.AppendChild(ic.root)
			}
		}
		return
	}
	c.padded += pad
	t := &Node{Kind: Table, Align: make([]Align, cols)}
	for i, r := range rows {
		row := &Node{Kind: TableRow}
		col := 0
		for _, td := range r {
			if i == 0 {
				t.Align[col] = cellAlign(td)
			}
			ic := &inlineCtx{root: &Node{Kind: TableCell}, mode: modeOneLine, space: true}
			c.inlineChildren(td, ic, depth+2)
			c.finishInline(ic)
			row.AppendChild(ic.root)
			col++
			for k := colspan(td); k > 1; k-- {
				row.AppendChild(&Node{Kind: TableCell})
				col++
			}
		}
		for ; col < cols; col++ {
			row.AppendChild(&Node{Kind: TableCell})
		}
		t.AppendChild(row)
	}
	for row := t.FirstChild; row != nil; row = row.Next {
		i := 0
		for cell := row.FirstChild; cell != nil; cell = cell.Next {
			cell.Align = t.Align[i : i+1]
			i++
		}
	}
	b.parent.AppendChild(t)
}

// colspan returns td's column span, 1 to 1000 as browsers clamp it.
func colspan(td *html.Node) int {
	s, ok := td.Attrib("colspan")
	if !ok {
		return 1
	}
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || v < 1 {
		return 1
	}
	return min(v, 1000)
}

func cellAlign(td *html.Node) Align {
	a, _ := td.Attrib("align")
	if st, ok := td.Attrib("style"); ok {
		for _, decl := range strings.Split(st, ";") {
			k, v, _ := strings.Cut(decl, ":")
			if strings.EqualFold(strings.TrimSpace(k), "text-align") {
				a = strings.TrimSpace(v)
			}
		}
	}
	switch strings.ToLower(a) {
	case "left", "start":
		return AlignLeft
	case "center":
		return AlignCenter
	case "right", "end":
		return AlignRight
	}
	return AlignNone
}

// Inline content.

func (c *h2m) inlineChildren(n *html.Node, ic *inlineCtx, depth int) {
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		c.inlineNode(ch, ic, depth+1)
	}
}

// inlineNode converts n inside inline content; it goes into ic.root,
// the innermost open inline container (see within).
func (c *h2m) inlineNode(n *html.Node, ic *inlineCtx, depth int) {
	if c.skip(n) {
		return
	}
	if n.Type == html.TextNode {
		c.text(ic, n.Data)
		return
	}
	if c.tooDeep(depth) {
		c.text(ic, n.Text())
		return
	}
	switch n.Data {
	case "br":
		c.lineBreak(ic)
		return
	case "img":
		src, ok := n.Attrib("src")
		if !ok {
			return
		}
		alt, _ := n.Attrib("alt")
		title, _ := n.Attrib("title")
		img := &Node{Kind: Image, Destination: cleanURL(src), Title: oneLine(title)}
		if alt = oneLine(alt); alt != "" {
			img.AppendChild(&Node{Kind: Text, Literal: alt})
		}
		c.add(ic, img)
		return
	case "code", "kbd", "samp", "tt":
		lit := strings.Map(func(r rune) rune {
			if r == '\n' || r == '\r' {
				return ' '
			}
			if r == 0 {
				return utf8.RuneError
			}
			return r
		}, strings.Trim(c.preText(n), "\n"))
		if lit != "" {
			c.add(ic, &Node{Kind: Code, Literal: lit})
		}
		return
	case "q":
		c.text(ic, "\u201c")
		c.inlineChildren(n, ic, depth)
		c.text(ic, "\u201d")
		return
	case "input", "wbr":
		return
	}
	if isElem(n, h2mBlock) {
		// A block inside inline content: break around it.
		c.blockBoundary(ic)
		switch n.Data {
		case "pre", "listing", "xmp", "plaintext":
			cb := c.codeBlock(n)
			if lit := strings.TrimSuffix(cb.Literal, "\n"); lit != "" {
				c.add(ic, &Node{Kind: Code, Literal: strings.ReplaceAll(lit, "\n", " ")})
			}
		case "hr":
		default:
			for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
				if ch.IsHTML("td", "th") && ch.PrevSibling != nil {
					c.text(ic, " ")
				}
				c.inlineNode(ch, ic, depth+1)
			}
		}
		c.blockBoundary(ic)
		return
	}
	var kind Kind
	switch n.Data {
	case "em", "i":
		kind = Emph
	case "strong", "b":
		kind = Strong
	case "del", "s", "strike":
		if c.syn.Strikethrough {
			kind = Strikethrough
		}
	case "a":
		if href, ok := n.Attrib("href"); ok && !ic.inLink {
			title, _ := n.Attrib("title")
			l := &Node{Kind: Link, Destination: cleanURL(href), Title: oneLine(title)}
			c.add(ic, l)
			ic.inLink = true
			c.within(ic, l, func() { c.inlineChildren(n, ic, depth) })
			ic.inLink = false
			return
		}
	}
	if kind != 0 {
		e := &Node{Kind: kind}
		c.add(ic, e)
		c.within(ic, e, func() { c.inlineChildren(n, ic, depth) })
		return
	}
	open, closeTag := "", ""
	if !htmlBlock6[n.Data] {
		open, closeTag = c.keepTags(n)
	}
	if open != "" {
		c.add(ic, &Node{Kind: HTMLInline, Literal: open})
	}
	c.inlineChildren(n, ic, depth)
	if closeTag != "" {
		c.add(ic, &Node{Kind: HTMLInline, Literal: closeTag})
	}
}

func hasAttr(n *html.Node, name string) bool {
	_, ok := n.Attrib(name)
	return ok
}

// within runs fn with e as the container that inline content goes into.
func (c *h2m) within(ic *inlineCtx, e *Node, fn func()) {
	saved := ic.root
	ic.root = e
	fn()
	ic.root = saved
}

// cleanURL drops the tabs and line breaks browsers drop from URLs.
func cleanURL(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '\t', '\n', '\r':
			return -1
		case 0:
			return utf8.RuneError
		}
		return r
	}, s)
	return strings.Trim(s, " \f")
}

// oneLine collapses white space to single spaces: titles and alt text
// are written on one line.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(cleanText(s), isHTMLSpace), " ")
}

// add appends a visible inline node.
func (c *h2m) add(ic *inlineCtx, n *Node) {
	c.flushBreak(ic)
	switch n.Kind {
	case Image, Code:
		ic.space = false
		ic.content = true
	}
	ic.root.AppendChild(n)
}

func (c *h2m) flushBreak(ic *inlineCtx) {
	if ic.needBreak {
		ic.needBreak = false
		c.lineBreak(ic)
	}
}

// text appends HTML text, collapsing white space.
func (c *h2m) text(ic *inlineCtx, s string) {
	s = cleanText(s)
	var sb strings.Builder
	for _, r := range s {
		if r < ' ' && !isHTMLSpace(r) || r == 0x7f {
			continue // invisible, and Markdown trims some (\v)
		}
		if isHTMLSpace(r) {
			if !ic.space {
				sb.WriteByte(' ')
				ic.space = true
			}
			continue
		}
		if ic.needBreak {
			if sb.Len() > 0 {
				c.appendText(ic, sb.String())
				sb.Reset()
			}
			c.flushBreak(ic)
		}
		sb.WriteRune(r)
		ic.space = false
		ic.content = true
	}
	if sb.Len() > 0 {
		c.appendText(ic, sb.String())
	}
}

// appendText adds a Text; tidyInlines merges adjacent ones in one pass.
func (c *h2m) appendText(ic *inlineCtx, s string) {
	ic.root.AppendChild(&Node{Kind: Text, Literal: s})
}

// lineBreak adds a hard line break (a space in one-line content).
func (c *h2m) lineBreak(ic *inlineCtx) {
	if ic.mode == modeOneLine {
		c.text(ic, " ")
		return
	}
	if !ic.content {
		return // leading breaks show nothing
	}
	ic.root.AppendChild(&Node{Kind: LineBreak})
	ic.space = true
}

// blockBoundary marks the end or start of a block inside inline content.
func (c *h2m) blockBoundary(ic *inlineCtx) {
	if !ic.content {
		return
	}
	if ic.mode == modeOneLine {
		c.text(ic, " ")
		return
	}
	ic.needBreak = true
}

// finishInline tidies ic.root's inline content: white space and breaks
// move out of emphasis, breaks and spaces at the ends go, empty
// containers go and adjacent texts merge.
func (c *h2m) finishInline(ic *inlineCtx) {
	tidyInlines(ic.root)
	trimEdges(ic.root)
	trimBreaks(ic.root)
	tidyInlines(ic.root)
}

// trimBreaks drops the spaces next to line breaks inside links, where
// Markdown would drop them.
func trimBreaks(n *Node) {
	for ch := n.FirstChild; ch != nil; ch = ch.Next {
		switch ch.Kind {
		case LineBreak:
			if p := ch.Prev; p != nil && p.Kind == Text {
				p.Literal = strings.TrimRight(p.Literal, " ")
			}
			if nx := ch.Next; nx != nil && nx.Kind == Text {
				nx.Literal = strings.TrimLeft(nx.Literal, " ")
			}
		case Emph, Strong, Strikethrough, Link:
			trimBreaks(ch)
		}
	}
}

// tidyInlines tidies the children of n, depth first.
func tidyInlines(n *Node) {
	for ch := n.FirstChild; ch != nil; {
		next := ch.Next
		switch ch.Kind {
		case Emph, Strong, Strikethrough, Link:
			// Emphasis cannot begin or end with white space; empty
			// emphasis shows nothing. An empty link is kept, as
			// Markdown has them ("[](url)").
			tidyInlines(ch)
			hoist(ch)
			if ch.FirstChild == nil && ch.Kind != Link {
				ch.Unlink()
			}
		}
		ch = next
	}
	// Merge adjacent texts; drop empty ones and double spaces made by
	// hoisting.
	for ch := n.FirstChild; ch != nil; {
		next := ch.Next
		if ch.Kind == Code || ch.Kind == Text {
			// Code spans side by side would share their backticks.
			if next != nil && next.Kind == ch.Kind {
				var sb strings.Builder
				sb.WriteString(ch.Literal)
				for next != nil && next.Kind == ch.Kind {
					sb.WriteString(next.Literal)
					nn := next.Next
					next.Unlink()
					next = nn
				}
				ch.Literal = sb.String()
			}
		}
		if ch.Kind == Text {
			for strings.Contains(ch.Literal, "  ") {
				ch.Literal = strings.ReplaceAll(ch.Literal, "  ", " ")
			}
			if ch.Literal == "" {
				ch.Unlink()
			}
		}
		ch = next
	}
}

// hoist moves leading and trailing spaces and line breaks of e out of
// it: Markdown emphasis cannot begin or end with white space.
func hoist(e *Node) {
	for {
		f := e.FirstChild
		if f == nil {
			return
		}
		if f.Kind == LineBreak {
			e.InsertBefore(f)
			continue
		}
		if f.Kind == Text && strings.HasPrefix(f.Literal, " ") {
			f.Literal = f.Literal[1:]
			e.InsertBefore(&Node{Kind: Text, Literal: " "})
			if f.Literal == "" {
				f.Unlink()
			}
			continue
		}
		break
	}
	for {
		l := e.LastChild
		if l == nil {
			return
		}
		if l.Kind == LineBreak {
			e.InsertAfter(l)
			continue
		}
		if l.Kind == Text && strings.HasSuffix(l.Literal, " ") {
			l.Literal = l.Literal[:len(l.Literal)-1]
			e.InsertAfter(&Node{Kind: Text, Literal: " "})
			if l.Literal == "" {
				l.Unlink()
			}
			continue
		}
		break
	}
}

// trimEdges drops spaces and line breaks at the start and end of
// root's content and around its line breaks.
func trimEdges(root *Node) {
	for {
		f := root.FirstChild
		if f == nil {
			return
		}
		if f.Kind == LineBreak || f.Kind == Text && f.Literal == " " {
			f.Unlink()
			continue
		}
		if f.Kind == Text {
			f.Literal = strings.TrimLeft(f.Literal, " ")
		}
		break
	}
	for {
		l := root.LastChild
		if l.Kind == LineBreak || l.Kind == Text && strings.TrimRight(l.Literal, " ") == "" {
			l.Unlink()
			if root.FirstChild == nil {
				return
			}
			continue
		}
		if l.Kind == Text {
			l.Literal = strings.TrimRight(l.Literal, " ")
		}
		break
	}
	for ch := root.FirstChild; ch != nil; ch = ch.Next {
		if ch.Kind != LineBreak {
			continue
		}
		if p := ch.Prev; p != nil && p.Kind == Text {
			p.Literal = strings.TrimRight(p.Literal, " ")
		}
		if n := ch.Next; n != nil && n.Kind == Text {
			n.Literal = strings.TrimLeft(n.Literal, " ")
		}
	}
}

// finishBlocks settles what the tree needs to be written as Markdown:
// list tightness, task items and empty containers, depth first.
func (c *h2m) finishBlocks(n *Node) {
	for ch := n.FirstChild; ch != nil; ch = ch.Next {
		switch ch.Kind {
		case BlockQuote, List, Item:
			c.finishBlocks(ch)
		}
	}
	if n.Kind == Item && n.Task && (n.FirstChild == nil || n.FirstChild.Kind != Paragraph) {
		n.Task, n.Checked = false, false
	}
	if n.Kind != List {
		return
	}
	tight := true
	for it := n.FirstChild; it != nil && tight; it = it.Next {
		for b := it.FirstChild; b != nil; b = b.Next {
			if b.Kind == Paragraph && c.explicit[b] {
				tight = false
				break
			}
		}
	}
	if tight {
		// In a tight item, paragraphs in a row join with line breaks:
		// a blank line between them would make the list loose.
		for it := n.FirstChild; it != nil; it = it.Next {
			for b := it.FirstChild; b != nil; b = b.Next {
				for b.Kind == Paragraph && b.Next != nil && b.Next.Kind == Paragraph {
					nx := b.Next
					b.AppendChild(&Node{Kind: LineBreak})
					for ch := nx.FirstChild; ch != nil; ch = nx.FirstChild {
						b.AppendChild(ch)
					}
					nx.Unlink()
				}
			}
		}
		for it := n.FirstChild; it != nil && tight; it = it.Next {
			for b := it.FirstChild; b != nil && b.Next != nil; b = b.Next {
				if !tightPair(b, b.Next) {
					tight = false
					break
				}
			}
		}
	}
	if !tight && n.FirstChild == n.LastChild && (n.FirstChild.FirstChild == nil || n.FirstChild.FirstChild.Next == nil) {
		// Markdown has no loose list without a blank line inside it.
		tight = true
	}
	n.List.Tight = tight
	for it := n.FirstChild; it != nil; it = it.Next {
		it.List.Tight = tight
	}
}

// tightPair reports whether block b can be followed by next with no
// blank line between them and both still read as written.
func tightPair(b, next *Node) bool {
	// interrupts: next starts on the line after a paragraph without
	// joining it.
	interrupts := false
	switch next.Kind {
	case Heading, CodeBlock, ThematicBreak, BlockQuote:
		interrupts = true
	case List:
		// A list interrupts a paragraph only when its first item is not
		// empty and, if ordered, starts at 1.
		interrupts = next.FirstChild.FirstChild != nil && (!next.List.Ordered || next.List.Start == 1)
	}
	switch b.Kind {
	case Heading, CodeBlock, ThematicBreak:
		return next.Kind != Table && next.Kind != HTMLBlock
	case Paragraph:
		return interrupts
	case BlockQuote:
		// A paragraph would continue the quote lazily, a quote join it.
		return interrupts && next.Kind != BlockQuote
	case List:
		return interrupts && next.Kind != List
	}
	return false // tables and HTML blocks run on
}
