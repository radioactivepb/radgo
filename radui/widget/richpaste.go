package widget

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radlib/web/html"
)

// Paste from word processors. Word, Word Online and Google Docs put
// their formats in style attributes and their lists in paragraphs, which
// markdown.FromHTML does not read. cleanPaste writes such HTML again
// with the elements it reads. What it makes is not trusted more than
// what came in: pasteMarkdown checks addresses and raw HTML afterwards.

// cleanPaste returns HTML a word processor put on the clipboard as plain
// elements: b, i, del, code, pre, a, lists and checkboxes. Other HTML is
// returned as it is.
func cleanPaste(doc *html.Node) *html.Node {
	if doc.Find(pasteStyled) == nil {
		return doc
	}
	n := doc
	if b := doc.Find(func(e *html.Node) bool { return e.IsHTML("body") }); b != nil {
		n = b
	}
	fl := &pasteFlow{dst: pasteElement("body"), doc: &pasteDoc{last: map[string][]int{}}}
	fl.children(n, pasteStyle{})
	fl.flush()
	return fl.dst
}

// pasteStyled reports whether n is written the way cleanPaste reads.
func pasteStyled(n *html.Node) bool {
	if n.Type != html.ElementNode {
		return false
	}
	for _, a := range n.Attr {
		switch a.Key {
		case "style", "aria-checked", "data-aria-level":
			return true
		case "class":
			if strings.HasPrefix(a.Val, "Mso") {
				return true
			}
		}
	}
	return false
}

func pasteElement(name string, attr ...string) *html.Node {
	n := &html.Node{Type: html.ElementNode, Data: name, Namespace: html.HTMLNS}
	for i := 0; i+1 < len(attr); i += 2 {
		n.SetAttrib(attr[i], attr[i+1])
	}
	return n
}

// pasteShell returns n without its children.
func pasteShell(n *html.Node) *html.Node {
	return &html.Node{Type: n.Type, Data: n.Data, Namespace: n.Namespace, Attr: n.Attr}
}

// pasteStyle is the format of the text at a place, from the elements and
// styles around it.
type pasteStyle struct {
	f       TextFormat
	link    *html.Node // the <a> around it
	mono    bool       // in a typewriter font
	filler  bool       // blanks here only fill space
	heading bool       // in a heading, bold without saying so
	// keepSpace and keepLines are CSS's white-space: spaces and line
	// breaks in the text show as they are.
	keepSpace, keepLines bool
}

// pasteLeaf is a piece of inline content: text, a line break, a picture
// or a checkbox.
type pasteLeaf struct {
	n    *html.Node
	st   pasteStyle
	mark bool // a list item's mark, which Word puts in a font of its own
}

func (l *pasteLeaf) blank() bool { return l.n.Type == html.TextNode && pasteBlank(l.n.Data) }

// pasteBlank reports whether s has only spaces, no-break ones included.
func pasteBlank(s string) bool { return strings.Trim(s, " \t\r\n\f\u00a0") == "" }

// pasteDoc is what the pasteFlows of one paste share.
type pasteDoc struct {
	last map[string][]int // by the id of Word's lists, the last number of each level
	// A link around several blocks or formats is written once for each.
	// linkAgain counts the bytes of its address and title past the first
	// time. The parser makes copies of a link too, so addresses are
	// compared, not nodes.
	href      string
	linkAgain int
}

// maxLinkAgain bounds pasteDoc.linkAgain; past it the text of a link
// that was written before comes without the link.
const maxLinkAgain = 1 << 20

// linkFor returns a new element for link, or nil when it was repeated
// too often.
func (d *pasteDoc) linkFor(link *html.Node) *html.Node {
	el := pasteElement("a")
	size := 0
	for _, key := range []string{"href", "title"} {
		if v, ok := link.Attrib(key); ok {
			el.SetAttrib(key, v)
			size += len(v)
		}
	}
	href, _ := link.Attrib("href")
	if d.href == href {
		if d.linkAgain += size; d.linkAgain > maxLinkAgain {
			return nil
		}
	}
	d.href = href
	return el
}

// pasteFlow fills dst, a block container.
type pasteFlow struct {
	doc    *pasteDoc
	dst    *html.Node
	inline bool        // dst holds one paragraph's content: a p, a heading, a cell
	noMark bool        // drop a list item's mark: the list draws it
	leaves []pasteLeaf // content not in dst yet
	lists  []pasteList // the lists open at dst's end, outermost first
}

// pasteList is an open list made from paragraphs that each name their
// level.
type pasteList struct {
	level   int
	id      string
	ordered bool
	n       int // the number of item
	list    *html.Node
	item    *html.Node
}

var (
	// pasteSkip hold no content of the document.
	pasteSkip = pasteSet("head title script style template noscript meta link base select textarea option " +
		"optgroup datalist button iframe object embed canvas svg math video audio source track param frame " +
		"frameset noframes noembed map area col colgroup slot dialog portal selectedcontent xml wbr")
	// pasteBlocks end the paragraph around them.
	pasteBlocks = pasteSet("address article aside blockquote center details dd dir div dl dt fieldset " +
		"figcaption figure footer form h1 h2 h3 h4 h5 h6 header hgroup hr li main menu nav ol p pre section " +
		"summary table caption thead tbody tfoot tr td th ul legend search html body listing xmp plaintext")
	pasteMono = pasteSet("courier consolas menlo monaco monospace ui-monospace sfmono-regular inconsolata")
)

func pasteSet(names string) map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(names) {
		m[n] = true
	}
	return m
}

// isMono reports whether a font-family list starts with a typewriter
// font.
func isMono(families string) bool {
	first, _, _ := strings.Cut(families, ",")
	first = strings.ToLower(strings.Trim(strings.TrimSpace(first), `"'`))
	return pasteMono[first] || first == "courier new" || first == "lucida console" ||
		first == "source code pro" || first == "cascadia code" || first == "fira code" || strings.HasSuffix(first, " mono")
}

// styleDecls calls fn with each declaration of a style attribute, the
// name in lower case.
func styleDecls(s string, fn func(name, val string)) {
	var quote byte
	parens, from := 0, 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) {
			switch ch := s[i]; {
			case quote != 0:
				if ch == quote {
					quote = 0
				}
				continue
			case ch == '"' || ch == '\'':
				quote = ch
				continue
			case ch == '(':
				parens++
				continue
			case ch == ')':
				parens = max(0, parens-1)
				continue
			case ch != ';' || parens > 0:
				continue
			}
		}
		if name, val, ok := strings.Cut(s[from:i], ":"); ok {
			val, _, _ = strings.Cut(val, "!important")
			fn(strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(val))
		}
		from = i + 1
	}
}

// pasteOwn is what an element's own style says besides its format.
type pasteOwn struct {
	drop      bool   // hidden, or a comment on the text
	pageBreak bool   // a page break
	list      string // Word's mso-list
	code      bool   // code: see pasteFlow.code
}

// styled returns the format inside n, an element where st holds outside.
func (st pasteStyle) styled(n *html.Node) (pasteStyle, pasteOwn) {
	block := pasteBlocks[n.Data]
	if block {
		st.mono = false
	}
	var own pasteOwn
	strike, monoBlock := false, false
	switch n.Data {
	case "b", "strong":
		st.f |= FormatBold
	case "i", "em":
		st.f |= FormatItalic
	case "del", "s", "strike":
		strike = true
	case "code", "kbd", "samp", "tt":
		st.f |= FormatCode
	case "o:p":
		st.filler = true
	case "h1", "h2", "h3", "h4", "h5", "h6", "th":
		st.heading = true
		st.f &^= FormatBold
	}
	set := func(f TextFormat, on bool) {
		if on {
			st.f |= f
		} else {
			st.f &^= f
		}
	}
	for _, a := range n.Attr {
		switch a.Key {
		case "class":
			for _, c := range strings.Fields(a.Val) {
				switch c {
				case "Apple-converted-space", "Apple-tab-span", "EOP":
					st.filler = true
				case "msocomanchor":
					own.drop = true
				}
			}
		case "style":
			styleDecls(a.Val, func(name, val string) {
				low := strings.ToLower(val)
				switch name {
				case "font-weight":
					n, err := strconv.Atoi(low)
					switch {
					case low == "bold" || low == "bolder" || err == nil && n >= 600:
						set(FormatBold, !st.heading || st.f&FormatBold != 0)
					case low == "normal" || low == "lighter" || err == nil && n <= 400:
						set(FormatBold, false)
					}
				case "font-style":
					switch {
					case low == "normal":
						set(FormatItalic, false)
					case low == "italic" || strings.HasPrefix(low, "oblique"):
						set(FormatItalic, true)
					}
				case "text-decoration", "text-decoration-line":
					strike = strings.Contains(low, "line-through")
				case "font-family":
					if !block {
						st.mono = isMono(val)
					} else {
						// Editors end their list of fonts with the generic one.
						last := val[strings.LastIndexByte(val, ',')+1:]
						monoBlock = isMono(val) || strings.EqualFold(strings.Trim(last, ` "'`), "monospace")
					}
				case "white-space", "white-space-collapse":
					switch v, _, _ := strings.Cut(low, " "); v {
					case "pre", "pre-wrap", "break-spaces", "preserve":
						st.keepSpace, st.keepLines = true, true
					case "pre-line", "preserve-breaks":
						st.keepSpace, st.keepLines = false, true
					case "normal", "nowrap", "collapse":
						st.keepSpace, st.keepLines = false, false
					}
				case "display":
					own.drop = own.drop || low == "none"
				case "page-break-before":
					own.pageBreak = low == "always"
				case "mso-list":
					own.list = low
				case "mso-spacerun", "mso-tab-count":
					st.filler = true
				case "mso-special-character":
					// A no-break space that stands for the comment.
					own.drop = own.drop || low == "comment"
				case "mso-element":
					own.drop = own.drop || low == "comment" || low == "comment-list"
				}
			})
		}
	}
	if strike {
		st.f |= FormatStrikethrough
	}
	own.code = monoBlock && st.keepSpace && (n.Data == "div" || n.Data == "p")
	return st, own
}

func (fl *pasteFlow) children(n *html.Node, st pasteStyle) {
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		fl.node(ch, st)
	}
}

func (fl *pasteFlow) add(n *html.Node, st pasteStyle) {
	fl.leaves = append(fl.leaves, pasteLeaf{n: n, st: st})
}

func (fl *pasteFlow) text(s string, st pasteStyle) {
	fl.add(&html.Node{Type: html.TextNode, Data: s}, st)
}

// node adds n, whose parent has the format st, to fl.
func (fl *pasteFlow) node(n *html.Node, st pasteStyle) {
	if n.Type == html.TextNode {
		switch {
		case st.filler && pasteBlank(n.Data):
			fl.text(" ", st)
		case st.keepLines && strings.Contains(n.Data, "\n"):
			br := st
			br.f &^= FormatCode
			br.mono = false
			for i, line := range strings.Split(n.Data, "\n") {
				if i > 0 {
					fl.add(pasteElement("br"), br)
				}
				if line != "" {
					fl.text(line, st)
				}
			}
		default:
			fl.text(n.Data, st)
		}
		return
	}
	if n.Type != html.ElementNode || n.Namespace != html.HTMLNS || pasteSkip[n.Data] {
		return
	}
	inCode := st.f&FormatCode != 0
	outer := st
	st, own := st.styled(n)
	if own.drop {
		return
	}
	if inCode && !pasteBlocks[n.Data] {
		st.f = outer.f // <code> holds text only
	}
	if own.list == "ignore" {
		if m := pasteMark(n, false); m != "" && !fl.noMark {
			fl.text(m+" ", st)
		}
		return
	}
	switch n.Data {
	case "input":
		if t, _ := n.Attrib("type"); strings.EqualFold(t, "checkbox") {
			fl.add(pasteShell(n), pasteStyle{})
		}
		return
	case "br":
		if own.pageBreak {
			fl.text(" ", st)
			return
		}
		st.f &^= FormatCode
		st.mono = false
		fl.add(pasteShell(n), st)
		return
	case "img":
		st.f &^= FormatCode
		st.mono = false
		fl.add(pasteShell(n), st)
		return
	case "q":
		fl.text("\u201c", st)
		fl.children(n, st)
		fl.text("\u201d", st)
		return
	case "a":
		// Addresses in the document itself lead nowhere here.
		if href, ok := n.Attrib("href"); ok && st.link == nil && !strings.HasPrefix(strings.TrimSpace(href), "#") {
			st.link = n
		}
	}
	if !pasteBlocks[n.Data] {
		fl.children(n, st)
		return
	}
	fl.block(n, st, own)
}

// block adds the block element n, whose content has the format st.
func (fl *pasteFlow) block(n *html.Node, st pasteStyle, own pasteOwn) {
	fl.flush()
	if own.code {
		fl.code(n)
		return
	}
	switch n.Data {
	case "pre", "listing", "xmp", "plaintext", "hr":
		fl.lists = nil
		fl.dst.AppendChild(n.Clone(true))
		return
	}
	if fl.inline {
		fl.into(fl.dst, pasteShell(n), true, n, st)
		return
	}
	switch n.Data {
	case "p":
		if level, id := wordLevel(own.list); level > 0 {
			mark := wordMark(n)
			ordered, num, drawn := fl.readMark(mark, level, id, n)
			li := fl.item(level, id, ordered, num)
			in := &pasteFlow{doc: fl.doc, dst: li, inline: true, noMark: true}
			if !drawn {
				in.text(mark+" ", st)
				in.leaves[0].mark = true
			}
			in.children(n, st)
			in.flush()
			return
		}
		if c, _ := n.Attrib("class"); len(fl.lists) > 0 && strings.HasPrefix(c, "MsoListParagraph") {
			// A paragraph that goes on with the item before it.
			fl.into(fl.lists[len(fl.lists)-1].item, pasteShell(n), true, n, st)
			return
		}
		fl.lists = nil
		fl.into(fl.dst, pasteShell(n), true, n, st)
	case "h1", "h2", "h3", "h4", "h5", "h6":
		fl.lists = nil
		fl.into(fl.dst, pasteShell(n), true, n, st)
	case "table":
		fl.lists = nil
		t := pasteShell(n)
		fl.dst.AppendChild(t)
		fl.doc.table(t, n, st)
	case "ul", "ol", "dir", "menu":
		if hasLevels(n) {
			fl.levelItems(n, st)
			return
		}
		fl.lists = nil
		l := pasteShell(n)
		fl.dst.AppendChild(l)
		in := &pasteFlow{doc: fl.doc, dst: l}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.IsHTML("li") {
				in.flush()
				in.lists = nil
				fl.doc.listItem(l, ch, st)
			} else {
				in.node(ch, st)
			}
		}
		in.flush()
	case "blockquote":
		fl.lists = nil
		fl.into(fl.dst, pasteShell(n), false, n, st)
	default:
		// Its content is blocks of dst.
		fl.children(n, st)
		fl.flush()
	}
}

// code adds n, a block in a typewriter font that keeps its white space,
// as code editors copy code: a code block, or code in the line when it is
// one line.
func (fl *pasteFlow) code(n *html.Node) {
	pre := pasteElement("pre")
	for n.FirstChild != nil {
		ch := n.FirstChild
		n.RemoveChild(ch)
		pre.AppendChild(ch)
	}
	// Visual Studio Code writes the spaces as no-break ones on Windows,
	// which no compiler reads.
	for d := pre.FirstChild; d != nil; {
		if d.Type == html.TextNode {
			d.Data = strings.ReplaceAll(d.Data, "\u00a0", " ")
		}
		if d.FirstChild != nil {
			d = d.FirstChild
			continue
		}
		for d != pre && d.NextSibling == nil {
			d = d.Parent
		}
		if d == pre {
			break
		}
		d = d.NextSibling
	}
	// Its lines, read the way the whole paste will be.
	md, err := markdown.FromHTMLNode(pre, nil)
	if err != nil {
		return
	}
	doc, _, _ := parseNotes(string(md), &markdown.GFM)
	c := doc.FirstChild
	if c == nil || c.Kind != markdown.CodeBlock {
		return
	}
	if line := strings.TrimRight(c.Literal, "\n"); !strings.Contains(line, "\n") {
		fl.text(line, pasteStyle{f: FormatCode})
		if !fl.inline {
			fl.flush()
		}
		return
	}
	fl.lists = nil
	fl.dst.AppendChild(pre)
}

// into fills shell with n's content and puts it at parent's end, unless
// it is empty.
func (fl *pasteFlow) into(parent, shell *html.Node, inline bool, n *html.Node, st pasteStyle) {
	in := &pasteFlow{doc: fl.doc, dst: shell, inline: inline, noMark: fl.noMark}
	in.children(n, st)
	in.flush()
	if shell.FirstChild != nil {
		parent.AppendChild(shell)
	}
}

// table copies the rows and cells of src, a table or a part of one.
func (d *pasteDoc) table(dst, src *html.Node, st pasteStyle) {
	for ch := src.FirstChild; ch != nil; ch = ch.NextSibling {
		if !ch.IsHTML("thead", "tbody", "tfoot", "tr", "td", "th", "caption") {
			continue
		}
		in, own := st.styled(ch)
		if own.drop {
			continue
		}
		c := pasteShell(ch)
		dst.AppendChild(c)
		if ch.IsHTML("td", "th", "caption") {
			cell := &pasteFlow{doc: d, dst: c, inline: true}
			cell.children(ch, in)
			cell.flush()
		} else {
			d.table(c, ch, in)
		}
	}
}

// listItem adds the <li> li to list. An item with the role of a checkbox,
// as Google Docs writes a checklist, gets one.
func (d *pasteDoc) listItem(list, li *html.Node, st pasteStyle) {
	st, own := st.styled(li)
	if own.drop {
		return
	}
	it := pasteShell(li)
	list.AppendChild(it)
	d.fillItem(it, li, st)
}

func (d *pasteDoc) fillItem(it, li *html.Node, st pasteStyle) {
	in := &pasteFlow{doc: d, dst: it, noMark: true}
	role, _ := li.Attrib("role")
	checked, ok := li.Attrib("aria-checked")
	box := ok && role == "checkbox"
	if box {
		b := pasteElement("input", "type", "checkbox")
		if checked == "true" {
			b.SetAttrib("checked", "")
		}
		it.AppendChild(b)
	}
	for ch := li.FirstChild; ch != nil; ch = ch.NextSibling {
		if box && ch.IsHTML("img") {
			box = false // the picture of the box
			continue
		}
		in.node(ch, st)
	}
	in.flush()
}

// hasLevels reports a list of Word Online, which writes each item as a
// list of its own and says its level.
func hasLevels(list *html.Node) bool {
	for ch := list.FirstChild; ch != nil; ch = ch.NextSibling {
		if _, ok := ch.Attrib("data-aria-level"); ok && ch.IsHTML("li") {
			return true
		}
	}
	return false
}

// levelItems adds the items of Word Online's list n.
func (fl *pasteFlow) levelItems(n *html.Node, st pasteStyle) {
	num := 1
	if s, ok := n.Attrib("start"); ok {
		if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && v >= 0 && v <= maxListNumber {
			num = v
		}
	}
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if !ch.IsHTML("li") {
			continue
		}
		in, own := st.styled(ch)
		if own.drop {
			continue
		}
		s, _ := ch.Attrib("data-aria-level")
		level, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			level = 1
		}
		id, _ := ch.Attrib("data-listid")
		li := fl.item(min(max(level, 1), 99), id, n.Data == "ol", num)
		fl.doc.fillItem(li, ch, in)
	}
}

// item adds a list item at a level, 1 the outermost, and returns it. The
// item goes on with the open list of its level when that has the same
// id and kind; a new ordered list starts at num.
func (fl *pasteFlow) item(level int, id string, ordered bool, num int) *html.Node {
	top := func() *pasteList { return &fl.lists[len(fl.lists)-1] }
	for len(fl.lists) > 0 && top().level > level {
		fl.lists = fl.lists[:len(fl.lists)-1]
	}
	if len(fl.lists) == MaxRichIndent {
		level = min(level, top().level)
	}
	if len(fl.lists) > 0 && top().level == level && (top().id != id || top().ordered != ordered) {
		fl.lists = fl.lists[:len(fl.lists)-1]
	}
	if len(fl.lists) == 0 || top().level < level {
		l := pasteList{level: level, id: id, ordered: ordered, n: num - 1, list: pasteElement("ul")}
		if ordered {
			l.list = pasteElement("ol")
			if num != 1 {
				l.list.SetAttrib("start", strconv.Itoa(num))
			}
		}
		if len(fl.lists) > 0 {
			top().item.AppendChild(l.list)
		} else {
			fl.dst.AppendChild(l.list)
		}
		fl.lists = append(fl.lists, l)
	}
	l := top()
	l.n++
	l.item = pasteElement("li")
	l.list.AppendChild(l.item)
	return l.item
}

// wordLevel reads Word's mso-list, "l0 level1 lfo1": the level and the
// list it belongs to. Level 0 means none.
func wordLevel(s string) (level int, id string) {
	if len(s) > 100 {
		return 0, "" // not Word's
	}
	for _, w := range strings.Fields(s) {
		if n, ok := strings.CutPrefix(w, "level"); ok {
			level, _ = strconv.Atoi(n)
		} else {
			id += w + " "
		}
	}
	return min(max(level, 0), 99), id
}

// maxListNumber is the largest number Markdown takes for a list item.
const maxListNumber = 999999999

// wordMark returns the mark Word wrote in the list paragraph p.
func wordMark(p *html.Node) string {
	m := p.Find(func(e *html.Node) bool {
		return e.IsHTML("span") && styleValue(e, "mso-list") == "ignore"
	})
	if m == nil {
		return ""
	}
	symbols := false
	for e := m; e != p && !symbols; e = e.Parent {
		font := styleValue(e, "font-family")
		symbols = strings.HasPrefix(font, "symbol") || strings.HasPrefix(font, "wingdings") || strings.HasPrefix(font, "webdings")
	}
	return pasteMark(m, symbols)
}

// styleValue returns the value of a property in n's style attribute, in
// lower case and without quotes.
func styleValue(n *html.Node, prop string) string {
	v := ""
	if s, ok := n.Attrib("style"); ok {
		styleDecls(s, func(name, val string) {
			if name == prop {
				v = strings.ToLower(strings.Trim(val, `"'`))
			}
		})
	}
	return v
}

// pasteMark returns the mark in n, Word's bullets as "•"; symbols says
// that it is in a font of symbols.
func pasteMark(n *html.Node, symbols bool) string {
	s := strings.Trim(n.Text(), " \t\r\n\f\u00a0")
	if symbols && utf8.RuneCountInString(s) == 1 {
		return "\u2022"
	}
	switch s {
	case "\u00b7", "o", "\u00a7", "\u00d8", "\u00fc", "v", "\u00a8", "q", "\uf0b7", "\uf0a7", "\uf0d8", "\uf0fc", "\uf076", "\uf0a8", "\uf071":
		return "\u2022" // characters of Symbol and Wingdings
	}
	return s
}

// readMark reads a list item's mark: whether the item is numbered and by
// what number. drawn is false when a list would not draw what the mark
// says, so it must stay as text: "Article I.", or "1.1" where the item is
// not in item 1. p is the item's paragraph.
func (fl *pasteFlow) readMark(m string, level int, id string, p *html.Node) (ordered bool, num int, drawn bool) {
	// A level starts again below each item of a level above.
	last := 0
	levels := fl.doc.last[id]
	if len(levels) > level {
		levels = levels[:level+1]
		last = levels[level]
	}
	defer func() {
		for len(levels) <= level {
			levels = append(levels, 0)
		}
		levels[level] = num
		fl.doc.last[id] = levels
	}()
	if r, n := utf8.DecodeRuneInString(m); n == len(m) && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
		return false, 0, true // a bullet, or no mark
	}
	core := strings.TrimRight(strings.TrimPrefix(m, "("), ".)")
	if parts := strings.Split(core, "."); strings.Trim(core, "0123456789.") == "" {
		// All but the last part are the numbers of the items around it.
		var around []pasteList
		for _, l := range fl.lists {
			if l.level < level {
				around = append(around, l)
			}
		}
		if len(parts) > 1 && len(parts) != len(around)+1 {
			return false, 0, false
		}
		for i, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil || n > maxListNumber || strconv.Itoa(n) != p {
				return false, 0, false
			}
			if i == len(parts)-1 {
				return true, n, true
			}
			if !around[i].ordered || around[i].n != n {
				return false, 0, false
			}
		}
	}
	alpha, roman := alphaNumber(core), romanNumber(core)
	if last == 0 && alpha > 1 && roman > 1 {
		// The first item pasted: the next one tells.
		if next := nextMark(p, level, id); next != "" {
			next = strings.TrimRight(strings.TrimPrefix(next, "("), ".)")
			if alphaNumber(next) == alpha+1 {
				last = alpha - 1
			} else if romanNumber(next) == roman+1 {
				last = roman - 1
			}
		}
	}
	switch {
	case alpha == 0 && roman == 0:
		return false, 0, false
	case roman > 0 && (alpha == 0 || roman == last+1):
		return true, roman, true
	case roman > 0 && alpha != last+1 && strings.Trim(strings.ToLower(core), "ivx") == "":
		return true, roman, true
	}
	return true, alpha, true
}

// nextMark returns the mark of the paragraph after p, when that is an
// item of the same list and level.
func nextMark(p *html.Node, level int, id string) string {
	n := p.NextSibling
	for n != nil && n.Type != html.ElementNode {
		n = n.NextSibling
	}
	if n == nil || !n.IsHTML("p") {
		return ""
	}
	if l, i := wordLevel(styleValue(n, "mso-list")); l != level || i != id {
		return ""
	}
	return wordMark(n)
}

// alphaNumber reads the letters of a list item as Word counts them: a to
// z, aa, bb to zz, aaa and so on. 0 means it is none.
func alphaNumber(s string) int {
	s = strings.ToLower(s)
	if s == "" || len(s) > 40 || s[0] < 'a' || s[0] > 'z' || strings.Trim(s, s[:1]) != "" {
		return 0
	}
	return 26*(len(s)-1) + int(s[0]-'a') + 1
}

// romanNumber reads a Roman numeral in capital or in small letters. 0
// means it is none.
func romanNumber(s string) int {
	if s == "" || len(s) > 15 || s != strings.ToUpper(s) && s != strings.ToLower(s) {
		return 0
	}
	rest, n := strings.ToUpper(s), 0
	for _, d := range []struct {
		s string
		n int
	}{{"M", 1000}, {"CM", 900}, {"D", 500}, {"CD", 400}, {"C", 100}, {"XC", 90}, {"L", 50}, {"XL", 40}, {"X", 10}, {"IX", 9}, {"V", 5}, {"IV", 4}, {"I", 1}} {
		most := 3
		if len(d.s) == 2 || strings.Contains("DLV", d.s) {
			most = 1
		}
		for ; most > 0 && strings.HasPrefix(rest, d.s); most-- {
			rest, n = rest[len(d.s):], n+d.n
		}
	}
	if rest != "" {
		return 0
	}
	return n
}

// flush puts the inline content collected so far at dst's end, each
// format as one element around as much as it covers. Content without
// text is dropped.
func (fl *pasteFlow) flush() {
	ls := fl.leaves
	fl.leaves = nil
	content, plain := false, false
	for i := range ls {
		l := &ls[i]
		if l.n.IsHTML("br") || l.blank() {
			continue
		}
		content = true
		plain = plain || l.n.Type == html.TextNode && !l.st.mono && !l.mark
	}
	if !content {
		return
	}
	fl.lists = nil
	// Typewriter text among other text is code. A paragraph all in it is
	// a font someone likes.
	for i := 0; plain && i < len(ls); i++ {
		if !ls[i].st.mono || ls[i].blank() {
			continue
		}
		last := i
		for j := i; j < len(ls) && ls[j].st.mono; j++ {
			if !ls[j].blank() {
				last = j
			}
		}
		for ; i <= last; i++ {
			ls[i].st.f |= FormatCode
		}
		i--
	}
	keepIndents(ls)
	dst := fl.dst
	if !fl.inline && dst.LastChild != nil {
		dst = pasteElement("div") // apart from what stands before it
		fl.dst.AppendChild(dst)
	}
	fl.doc.group(dst, ls, 0)
}

// keepIndents writes the spaces that start a line, where white space is
// kept, as no-break spaces: the only ones Markdown keeps there. Code
// keeps its own.
func keepIndents(ls []pasteLeaf) {
	start := true
	for i := range ls {
		l := &ls[i]
		switch {
		case l.n.IsHTML("br"):
			start = true
		case !start:
		case l.n.Type != html.TextNode || l.st.f&FormatCode != 0:
			start = false
		case l.st.keepSpace:
			rest := strings.TrimLeft(l.n.Data, " \t")
			indent := l.n.Data[:len(l.n.Data)-len(rest)]
			indent = strings.ReplaceAll(strings.ReplaceAll(indent, "\t", "    "), " ", "\u00a0")
			l.n.Data, start = indent+rest, rest == ""
		default:
			start = pasteBlank(l.n.Data)
		}
	}
}

// The elements group makes; a link and code have their own.
var pasteTags = [...]struct {
	f    TextFormat
	name string
}{{FormatBold, "b"}, {FormatItalic, "i"}, {FormatStrikethrough, "del"}}

// group adds ls to dst inside the elements for their formats,
// links and then code innermost. The bits of used are the pasteTags
// already around dst, the next one the link.
func (d *pasteDoc) group(dst *html.Node, ls []pasteLeaf, used int) {
	const link = 1 << len(pasteTags)
	for i := 0; i < len(ls); {
		first := &ls[i]
		end, bit := i, 0
		tagName := ""
		for k, tag := range pasteTags {
			if used&(1<<k) != 0 || first.st.f&tag.f == 0 {
				continue
			}
			j := i + 1
			for j < len(ls) && ls[j].st.f&tag.f != 0 {
				j++
			}
			if j > end {
				end, bit, tagName = j, 1<<k, tag.name
			}
		}
		if used&link == 0 && first.st.link != nil {
			j := i + 1
			for j < len(ls) && ls[j].st.link == first.st.link {
				j++
			}
			if j > end {
				end, bit = j, link
			}
		}
		if bit != 0 {
			el := (*html.Node)(nil)
			if bit != link {
				el = pasteElement(tagName)
			} else if el = d.linkFor(first.st.link); el == nil {
				d.group(dst, ls[i:end], used|bit)
				i = end
				continue
			}
			d.group(el, ls[i:end], used|bit)
			dst.AppendChild(el)
			i = end
			continue
		}
		if first.st.f&FormatCode == 0 {
			dst.AppendChild(first.n)
			i++
			continue
		}
		code := pasteElement("code")
		for ; i < len(ls) && ls[i].st.f == first.st.f && (used&link != 0 || ls[i].st.link == nil); i++ {
			code.AppendChild(ls[i].n)
		}
		dst.AppendChild(code)
	}
}
