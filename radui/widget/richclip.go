package widget

import (
	"bytes"
	"fmt"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radlib/web/html"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// mimeMarkdown is the clipboard type RichEditor copies and pastes
// Markdown as.
const mimeMarkdown = "text/markdown"

// fragment returns text[a:b] with its own model, for copying. A part of
// one paragraph copies as inline text, without the paragraph's format.
func (e *RichEditor) fragment(a, b int) (string, *richDoc) {
	t := e.Text()
	pa, pb := richParaOf(t, a), richParaOf(t, b)
	d := &richDoc{srcs: map[int]*richSrc{}, refs: e.doc.refs, opt: e.doc.opt}
	d.paras = append([]ParagraphFormat(nil), e.doc.paras[pa:pb+1]...)
	if x, y := e.bounds(pa); pa == pb && (a > x || b < y) {
		d.paras[0] = ParagraphFormat{}
	}
	for _, r := range e.doc.runsIn(a, b) {
		if r.img != nil && (r.start < a || r.end > b) {
			continue
		}
		if r.start < a || r.end > b {
			r.raw = false // part of a tag is text
		}
		r.start, r.end = max(r.start, a)-a, min(r.end, b)-a
		d.runs = append(d.runs, r)
	}
	sub := t[a:b]
	d.normalize(sub)
	return sub, d
}

// Copy puts the selection on the clipboard as Markdown (text/markdown),
// HTML and plain text, as Primary+C does.
func (e *RichEditor) Copy() {
	r := e.Root()
	a, b := e.Selection()
	if r == nil || a == b {
		return
	}
	s, d := e.fragment(a, b)
	md := d.markdown(s)
	richCopied.Lock()
	richCopied.md = md
	richCopied.Unlock()
	// A host that holds only text takes the plain text and says so.
	_ = r.SetClipboardData(map[string][]byte{
		window.MimeText: []byte(d.plainText(s, 0, len(s))),
		mimeMarkdown:    []byte(md),
		"text/html":     []byte(d.fragmentHTML(s)),
	})
}

// Cut moves the selection to the clipboard, as Primary+X does.
func (e *RichEditor) Cut() {
	a, b := e.Selection()
	if e.ReadOnly() || a == b || e.Root() == nil {
		return
	}
	e.Copy()
	e.userEdit(a, b, "", nil, nil)
}

// Paste inserts the clipboard's content at the caret, as Primary+V
// does: Markdown (text/markdown), else HTML, else a picture
// (OnPasteImage), else plain text (Markdown with PasteMarkdown). Inside
// a code block it pastes plain text. On Linux, what another program
// copied goes in after Paste returned, when that program has sent it.
func (e *RichEditor) Paste() {
	r := e.Root()
	if r == nil || e.ReadOnly() {
		return
	}
	a, _ := e.Selection()
	if e.inCode(a) {
		e.PasteText()
		return
	}
	types := []string{mimeMarkdown, window.MimeHTML}
	if e.OnPasteImage != nil {
		types = append(types, r.pasteImageTypes()...)
	}
	types = append(types, window.MimeText)
	e.area.ed.await(false, func(ev window.ClipboardEvent) (again []string) {
		if ev.Err != nil {
			return nil
		}
		ok := true
		switch s := string(ev.Data); ev.Type {
		case mimeMarkdown:
			ok = e.pasteMarkdown(s)
		case window.MimeHTML:
			ok = e.pasteHTML(ev.Data)
		case window.MimeText:
			if !e.PasteMarkdown || !e.pasteMarkdown(s) {
				e.pasteText(s)
			}
		default:
			e.pasteImage(ev.Type, ev.Data)
		}
		if !ok { // nothing in it to paste: the next best
			return types[slices.Index(types, ev.Type)+1:]
		}
		return nil
	}, types...)
}

// pasteImageTypes returns the picture types to ask the clipboard for. On
// Linux listing what is there would wait for the other program.
func (r *Root) pasteImageTypes() []string {
	if _, ok := r.host.(ClipboardRequester); ok && runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		return []string{
			window.MimePNG, "image/jpeg", "image/webp", "image/gif", "image/avif", "image/heic", "image/heif",
			"image/jxl", "image/tiff", "image/bmp", "image/x-bmp", "image/svg+xml", "image/x-icon",
		}
	}
	return slices.DeleteFunc(r.ClipboardTypes(), func(m string) bool { return !strings.HasPrefix(m, "image/") })
}

// PasteText inserts the clipboard's text without formats, as
// Primary+Shift+V does. It goes in when Paste's would.
func (e *RichEditor) PasteText() {
	e.area.ed.await(false, func(ev window.ClipboardEvent) []string {
		e.pasteText(string(ev.Data))
		return nil
	})
}

func (e *RichEditor) pasteText(s string) {
	if s == "" {
		return
	}
	e.area.ed.userInsert(cleanInput(s), kindNone)
	e.area.sync(true)
}

// pasteHTML pastes HTML through cleanPaste and markdown.FromHTMLNode,
// reporting false when nothing is left to paste.
func (e *RichEditor) pasteHTML(data []byte) bool {
	if len(data) > markdown.DefaultFromHTMLMaxBytes {
		return false
	}
	p := html.Parser{MaxDepth: markdown.DefaultFromHTMLMaxDepth}
	n := cleanPaste(p.ParseString(string(data)))
	md, err := markdown.FromHTMLNode(n, &markdown.FromHTMLOptions{Syntax: e.doc.opt})
	if err != nil {
		return false
	}
	return e.pasteMarkdown(string(md))
}

func (e *RichEditor) pasteImage(mime string, data []byte) {
	if e.OnPasteImage == nil {
		return
	}
	if im, ok := e.OnPasteImage(mime, data); ok {
		e.InsertImage("", im)
	}
}

// pasteMarkdown pastes Markdown, reporting false when nothing is left
// to paste. Markdown a RichEditor copied goes in as it is; other
// Markdown goes through safeMarkdown.
func (e *RichEditor) pasteMarkdown(md string) bool {
	md = safeMarkdown(md, e.doc.opt, ownCopy(md))
	s, d, _ := richFromMarkdown(md, e.doc.opt)
	if s == "" && len(d.paras) == 1 {
		return false
	}
	e.insertDoc(s, d)
	return true
}

// richCopied is the Markdown a RichEditor last put on the clipboard:
// pasting it back is not pasting from outside.
var richCopied struct {
	sync.Mutex
	md string
}

func ownCopy(md string) bool {
	richCopied.Lock()
	defer richCopied.Unlock()
	return md != "" && md == richCopied.md
}

// safeMarkdown returns pasted Markdown without raw HTML (bold, italic
// and strikethrough tags become the formats), with links to
// unsafe addresses (see safeHref) and pictures from other than http,
// https or a relative path (safeImageSrc) turned into their text, so
// nothing pasted keeps them, kept source included. Markdown a
// RichEditor copied (own) keeps its raw HTML and links to other
// schemes (an app's own), losing only scripts, data and files.
func safeMarkdown(md string, opt *markdown.Options, own bool) string {
	doc, _, _ := parseNotes(cleanInput(md), opt)
	liftTags(doc, !own)
	var walk func(n *markdown.Node)
	walk = func(n *markdown.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.Next
			switch c.Kind {
			case markdown.HTMLBlock, markdown.HTMLInline:
				if !own {
					c.Unlink()
				}
			case markdown.Link, markdown.Image:
				ok := c.Kind == markdown.Link && (c.Destination == "" || safeHref(c.Destination) || own && !badScheme(c.Destination)) ||
					c.Kind == markdown.Image && safeImageSrc(c.Destination)
				if !ok {
					walk(c)
					for k := c.FirstChild; k != nil; {
						kn := k.Next
						k.Unlink()
						c.InsertBefore(k)
						k = kn
					}
					c.Unlink()
				} else {
					walk(c)
				}
			default:
				walk(c)
			}
			c = next
		}
	}
	walk(doc)
	pruneAll(doc)
	if own {
		opt = ownOptions(opt)
	}
	var b bytes.Buffer
	if err := markdown.RenderMarkdown(&b, doc, opt); err != nil {
		return ""
	}
	return b.String()
}

// userEdit replaces text[a:b] with s as the user, so read-only and the
// max length apply, with format ins and post as edit takes them.
func (e *RichEditor) userEdit(a, b int, s string, ins *richRun, post func(t string, at int, s string)) {
	e.ins, e.post = ins, post
	e.area.ed.replace(a, b, s, kindNone)
	e.ins, e.post = nil, nil
	e.area.sync(true)
}

// insertDoc pastes text s with model d over the selection: its formats,
// links and pictures, and its paragraphs' formats. A pasted block that
// is not a plain paragraph (a heading, list item, quote, code or kept
// source) at the start or end of the paste stands on its own: the
// paragraph pasted into is split around it. Otherwise the text before
// the paste keeps its paragraph's format, and so does the text after
// it. Links and pictures to unsafe addresses were dropped by
// safeMarkdown; kept source stays source.
func (e *RichEditor) insertDoc(s string, d *richDoc) {
	a, b := e.Selection()
	if e.inCode(a) {
		e.pasteText(d.plainText(s, 0, len(s)))
		return
	}
	d.normalize(s)
	ids := map[int]int{}
	for i := range d.paras {
		f := &d.paras[i]
		if !f.Source {
			continue
		}
		id, ok := ids[f.src]
		if !ok {
			e.doc.srcN++
			id = e.doc.srcN
			ids[f.src] = id
		}
		f.src = id // no entry in srcs: written by parsing its text
	}
	t := e.Text()
	ka, kb := richParaOf(t, a), richParaOf(t, b)
	pa, pae := e.bounds(ka)
	_, pb := e.bounds(kb)
	// The text after the paste keeps its paragraph's format, as a new
	// paragraph: not ticked, not starting a list, code block or quote.
	tail := e.doc.paras[kb]
	tail.Checked, tail.first, tail.qfirst, tail.start = false, false, false, 0
	paras := d.paras
	runs := d.runs
	if a > pa && !plainPara(paras[0]) {
		s = "\n" + s
		paras = append([]ParagraphFormat{e.doc.paras[ka]}, paras...)
		runs = nil
		for _, r := range d.runs {
			r.start++
			r.end++
			runs = append(runs, r)
		}
	}
	if b < pb && !plainPara(paras[len(paras)-1]) {
		s += "\n"
		paras = append(paras, tail)
	}
	n := len(paras)
	// The first paragraph's own format goes when the paste starts it
	// and it was empty or wholly replaced, or the paste brings one.
	first := a == pa && (b >= pae && pae > pa || !plainPara(paras[0]))
	// What goes into a paragraph that keeps its format has to fit that.
	if !first {
		end := strings.IndexByte(s, '\n')
		if end < 0 {
			end = len(s)
		}
		s, runs = fitPart(s, runs, 0, end, e.doc.paras[ka])
	}
	if n > 1 && b < pb && plainPara(paras[n-1]) {
		s, runs = fitPart(s, runs, strings.LastIndexByte(s, '\n')+1, len(s), tail)
	}
	if !e.area.ed.fitsStrict(a, b, s) {
		// Cut at the max length, the text goes in plain, with the
		// pictures' text for the pictures.
		alt := &richDoc{runs: runs}
		e.userEdit(a, b, alt.altText(s, 0, len(s)), &richRun{}, nil)
		return
	}
	// The text after the paste goes into the paragraph pasted into only
	// here; otherwise it keeps its own format.
	e.exact = first || n > 1
	defer func() { e.exact = false }()
	e.userEdit(a, b, s, &richRun{}, func(t string, at int, _ string) {
		for _, r := range runs {
			r.start += at
			r.end += at
			e.doc.runs = append(e.doc.runs, r) // normalize sorts them in
		}
		p0 := richParaOf(t, at)
		for k, f := range paras {
			switch {
			case p0+k >= len(e.doc.paras):
				continue
			case k == 0 && !first && n > 0:
				continue
			case k == n-1 && k > 0 && b < pb && plainPara(f):
				f = tail // the text after the paste keeps its format
			}
			e.doc.paras[p0+k] = f
		}
		e.doc.normalize(t)
	})
}

// plainPara reports a paragraph with no block format.
func plainPara(f ParagraphFormat) bool {
	return f.Kind == BlockParagraph && !f.Quote && !f.Source && !f.Continue
}

// acceptDrop takes Markdown, HTML, pictures (with OnPasteImage) and
// text.
func (e *RichEditor) acceptDrop(mimes []string) string {
	for _, want := range []string{mimeMarkdown, "text/html"} {
		if slices.Contains(mimes, want) {
			return want
		}
	}
	if e.OnPasteImage != nil {
		for _, m := range mimes {
			if strings.HasPrefix(m, "image/") {
				return m
			}
		}
	}
	return acceptText(mimes)
}

// drop inserts a drop at offset i.
func (e *RichEditor) drop(mime string, data []byte, i int) {
	e.area.ed.move(i, false)
	switch {
	case e.inCode(i):
		e.pasteText(dropText(mime, data, "\n"))
	case mime == mimeMarkdown:
		e.pasteMarkdown(string(data))
	case mime == "text/html":
		e.pasteHTML(data) // HTML that converts to nothing drops nothing
	case strings.HasPrefix(mime, "image/"):
		e.pasteImage(mime, data)
	default:
		e.pasteText(dropText(mime, data, "\n"))
	}
}

// ShowLinkEditor opens a popover with Text and Address fields for the
// link at the caret, or for the selection, as Primary+K does. A
// selection is offered the link it starts in. Apply sets the link (and
// the text, when changed); Remove Link takes it off. An address left as
// it was keeps the link's title and an app's own target, and Apply with
// nothing to change just closes. Both do nothing when the text changed
// while the popover was open, and give the keyboard to the editor.
func (e *RichEditor) ShowLinkEditor() {
	if e.ReadOnly() || e.Root() == nil {
		return
	}
	a, b := e.Selection()
	target, la, lb, ok := e.LinkAt(a)
	if a == b && ok {
		a, b = la, lb
	} else if a < b && ok && lb <= a {
		// The link ends where the selection starts.
		target, ok = nil, false
	}
	// Whether nothing of the selection is outside the link.
	inside := !ok || la <= a && b <= lb
	if e.inCode(a) {
		return
	}
	t := e.Text()
	// Text holding pictures or several paragraphs keeps its text.
	fixed := strings.ContainsAny(t[a:b], "\uFFFC\n")
	label := oneLine(e.doc.plainText(t, a, b))
	str := stringsOf(e)
	tf := NewTextField(str.LinkText)
	tf.SetText(label)
	tf.SetReadOnly(fixed)
	addr := ""
	if s, ok := target.(string); ok {
		addr = s
	} else if target != nil {
		addr = fmt.Sprint(target)
	}
	af := NewTextField(str.LinkAddress)
	af.SetText(addr)
	var close func()
	// The range holds only while the text is the one it was taken from.
	stale := func() bool { return e.Text() != t }
	// What the fields show before the user edits them.
	label0, addr0 := tf.Text(), af.Text()
	apply := func() {
		close()
		e.Focus() // not the toolbar button that opened the popover
		same := af.Text() == addr0
		if stale() || same && inside && tf.Text() == label0 {
			return
		}
		var to any
		switch s := strings.TrimSpace(af.Text()); {
		case same:
			to = target // an app's object stays one
		case s != "":
			to = s
		}
		text := label
		if tf.Text() != label0 {
			text = tf.Text()
		}
		e.applyLink(a, b, label, text, to, fixed)
	}
	remove := func() {
		close()
		e.Focus()
		if !stale() {
			e.Select(a, b)
			e.SetLink(nil)
		}
	}
	tf.OnSubmit = func(string) { apply() }
	af.OnSubmit = func(string) { apply() }
	rm := NewButton(str.RemoveLink, remove)
	rm.SetDisabled(!ok)
	box := Column(NewLabel(str.LinkText), tf, NewLabel(str.LinkAddress), af, Row(rm, NewButton(str.ApplyLink, apply)))
	close = e.area.ShowPopover(box, window.PopupBelow, nil)
	if label == "" {
		tf.Focus()
	} else {
		af.Focus()
	}
}

// applyLink is the link editor's Apply: [a, b), which read old, gets
// text label (unless fixed) linked to target.
func (e *RichEditor) applyLink(a, b int, old, label string, target any, fixed bool) {
	label = oneLine(cleanInput(label))
	if label == "" {
		label, _ = target.(string)
		label = oneLine(cleanInput(label))
	}
	if !fixed && (label != old || a == b) {
		if label == "" {
			return
		}
		e.last = e.Text()
		ins := e.insFormat(a, b)
		ins.link, ins.title = target, e.linkTitle(a, b, target)
		e.userEdit(a, b, label, &ins, nil)
		return
	}
	e.Select(a, b)
	e.SetLink(target)
}

// badScheme reports a link to a script, data or a local file.
func badScheme(h string) bool {
	u, err := url.Parse(strings.TrimSpace(h))
	if err != nil {
		return true
	}
	switch strings.ToLower(u.Scheme) {
	case "javascript", "vbscript", "data", "file":
		return true
	}
	return false
}

// safeImageSrc reports a pasted picture source a loader may be given
// without asking: http or https, or a path relative to the document
// that does not climb out of it (no leading '/' or '\\', no "..", no
// drive letter).
func safeImageSrc(s string) bool {
	u, err := url.Parse(s)
	if err != nil || s == "" || strings.ContainsAny(s, "\\") {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	case "":
		if strings.HasPrefix(s, "/") || u.Host != "" {
			return false
		}
		for _, seg := range strings.Split(u.Path, "/") {
			if seg == ".." {
				return false
			}
		}
		return true
	}
	return false
}

// pruneAll drops emphasis and paragraphs left empty anywhere in n.
func pruneAll(n *markdown.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.Next
		pruneAll(c)
		switch c.Kind {
		case markdown.Emph, markdown.Strong, markdown.Strikethrough, markdown.Paragraph:
			if c.FirstChild == nil {
				c.Unlink()
			}
		}
		c = next
	}
}

// richFromBlocks makes a model from DocView blocks.
func richFromBlocks(bs []Block) (string, *richDoc) {
	m := &blkIn{d: &richDoc{srcs: map[int]*richSrc{}}, first: true}
	m.blocks(bs, ParagraphFormat{}, 0)
	if m.first {
		m.d.paras = append(m.d.paras, ParagraphFormat{})
	}
	t := m.sb.String()
	m.d.normalize(t)
	return t, m.d
}

type blkIn struct {
	d      *richDoc
	sb     strings.Builder
	first  bool
	qfirst bool // the next quoted paragraph starts a quote
}

func (m *blkIn) para(f ParagraphFormat) {
	if !m.first {
		m.sb.WriteByte('\n')
	}
	m.first = false
	if f.Quote && m.qfirst {
		f.qfirst, m.qfirst = true, false
	}
	m.d.paras = append(m.d.paras, f)
}

func (m *blkIn) blocks(bs []Block, f ParagraphFormat, depth int) {
	for i := range bs {
		b := &bs[i]
		g := f
		switch b.Kind {
		case BlockHeading:
			g.Kind, g.Level = BlockHeading, b.Level
			m.para(g)
			ss := b.Spans
			if oneLineHeading(g) {
				ss = append([]Span(nil), ss...)
				for i := range ss {
					ss[i].Text = oneLine(ss[i].Text)
				}
			}
			m.spans(ss)
		case BlockCode:
			g.Kind, g.Lang, g.first = BlockCode, oneLine(cleanInput(b.Lang)), true
			for _, line := range strings.Split(strings.TrimSuffix(cleanInput(b.Code), "\n"), "\n") {
				m.para(g)
				m.sb.WriteString(line)
				g.first = false
			}
		case BlockQuote:
			if !f.Quote {
				m.qfirst = true
			}
			g.Quote = true
			m.blocks(b.Children, g, depth)
		case BlockList:
			m.list(b, f, depth, i > 0 && orderedList(&bs[i-1]))
		case BlockItem:
			m.list(&Block{Kind: BlockList, Children: []Block{*b}}, f, depth, false)
		case BlockImage:
			m.para(g)
			m.picture(joinSpans(b.Spans), &InlineImage{Src: b.Image}, b.Link)
		case BlockTable, BlockRule:
			m.source(b, g)
		default:
			m.para(g)
			m.spans(b.Spans)
		}
	}
}

func orderedList(b *Block) bool { return b.Kind == BlockList && b.Ordered }

// list adds list b. again is whether it comes right after another ordered
// list, whose numbers it would go on with if it had no start of its own.
func (m *blkIn) list(b *Block, f ParagraphFormat, depth int, again bool) {
	for k := range b.Children {
		it := &b.Children[k]
		g := f
		g.Kind, g.Indent, g.Ordered, g.Continue = BlockItem, min(depth, MaxRichIndent-1), b.Ordered, false
		g.Task, g.Checked = it.Task, it.Checked
		if k == 0 && b.Ordered && (b.Start > 1 || again) {
			g.start = max(b.Start, 1) + 1
		}
		kids := it.Children
		if it.Kind != BlockItem {
			kids = []Block{*it}
		}
		m.para(g)
		if len(kids) > 0 && kids[0].Kind == BlockParagraph {
			m.spans(kids[0].Spans)
			kids = kids[1:]
		}
		c := f
		c.Continue, c.Indent = true, g.Indent
		for i, kb := range kids {
			if kb.Kind == BlockList {
				m.list(&kb, f, depth+1, i > 0 && orderedList(&kids[i-1]))
				continue
			}
			m.blocks([]Block{kb}, c, depth)
		}
	}
}

func (m *blkIn) spans(ss []Span) {
	for _, s := range ss {
		if s.Image != nil {
			im := *s.Image
			m.picture(s.Text, &im, s.Link)
			continue
		}
		txt := strings.ReplaceAll(cleanInput(s.Text), "\n", "\u2028")
		if txt == "" {
			continue
		}
		r := richRun{start: m.sb.Len(), link: s.Link}
		switch s.Style {
		case Bold:
			r.f = FormatBold
		case Italic:
			r.f = FormatItalic
		case BoldItalic:
			r.f = FormatBold | FormatItalic
		case Mono:
			r.f = FormatCode
		}
		if s.Strikethrough {
			r.f |= FormatStrikethrough
		}
		m.sb.WriteString(txt)
		r.end = m.sb.Len()
		m.d.runs = append(m.d.runs, r)
	}
}

func (m *blkIn) picture(alt string, im *InlineImage, link any) {
	start := m.sb.Len()
	m.sb.WriteString(text.ObjectReplacement)
	m.d.runs = append(m.d.runs, richRun{start: start, end: m.sb.Len(), img: im, alt: oneLine(cleanInput(alt)), link: link})
}

// source adds a table or rule as kept Markdown source.
func (m *blkIn) source(b *Block, f ParagraphFormat) {
	doc := &markdown.Node{Kind: markdown.Document}
	if b.Kind == BlockRule {
		doc.AppendChild(&markdown.Node{Kind: markdown.ThematicBreak})
	} else {
		tb := &markdown.Node{Kind: markdown.Table}
		cols := 0
		for _, row := range b.Rows {
			cols = max(cols, len(row))
		}
		for c := 0; c < cols; c++ {
			al := markdown.AlignNone
			if c < len(b.Align) {
				switch b.Align[c] {
				case text.AlignLeft:
					al = markdown.AlignLeft
				case text.AlignCenter:
					al = markdown.AlignCenter
				case text.AlignRight:
					al = markdown.AlignRight
				}
			}
			tb.Align = append(tb.Align, al)
		}
		for _, row := range b.Rows {
			tr := &markdown.Node{Kind: markdown.TableRow}
			for c := 0; c < cols; c++ {
				cell := &markdown.Node{Kind: markdown.TableCell, Align: tb.Align[c : c+1]}
				if c < len(row) {
					if s := oneLine(cleanInput(joinSpans(row[c].Spans))); s != "" {
						cell.AppendChild(&markdown.Node{Kind: markdown.Text, Literal: s})
					}
				}
				tr.AppendChild(cell)
			}
			tb.AppendChild(tr)
		}
		if cols == 0 {
			return
		}
		doc.AppendChild(tb)
	}
	var buf bytes.Buffer
	o := markdown.GFM
	if err := markdown.RenderMarkdown(&buf, doc, &o); err != nil {
		return
	}
	m.d.srcN++
	f.Kind, f.Source, f.src = BlockParagraph, true, m.d.srcN
	f.Continue = false
	for _, line := range strings.Split(strings.TrimRight(buf.String(), "\n"), "\n") {
		m.para(f)
		m.sb.WriteString(line)
	}
}
