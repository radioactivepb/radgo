package widget

import (
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// MarkdownBlocks converts a document parsed by radlib-go's doc/markdown
// into Blocks for a DocView. Each block's Source range is its node's,
// links carry their destination (a string) as the span's Link, an
// image alone in a paragraph becomes a BlockImage whose Image is its
// destination, an image inside text becomes a span with an
// InlineImage whose Src is its destination (the span has no Link of
// its own unless the image is inside a link, whose destination it then
// carries, and is not Muted), and footnotes become a numbered list at the
// end. Quotes, lists and items nest at most 100 levels deep (a deeper
// one is shown as a paragraph of its plain text), so a hostile document
// cannot build an arbitrarily deep widget tree. Nothing is fetched: DocView's LoadImage or LoadImageAsync turns
// a destination into a picture, and without them the alternative text
// is shown as a link to the destination.
func MarkdownBlocks(doc *markdown.Node) []Block {
	if doc == nil {
		return nil
	}
	return mdBlocks(doc, 0)
}

// markdownMaxDepth is how many quotes, lists and items deep MarkdownBlocks
// nests; the widget tree is as deep as the blocks and layout cost grows
// quickly with depth.
const markdownMaxDepth = 100

func mdBlocks(parent *markdown.Node, depth int) []Block {
	var out []Block
	var notes []Block // consecutive footnote definitions
	flush := func() {
		if len(notes) > 0 {
			start := notes[0].Start
			out = append(out, Block{Kind: BlockRule},
				Block{Kind: BlockList, Ordered: true, Start: start, Tight: true, Children: notes,
					Source: notes[0].Source, SourceEnd: notes[len(notes)-1].SourceEnd})
			notes = nil
		}
	}
	for n := parent.FirstChild; n != nil; n = n.Next {
		if n.Kind == markdown.FootnoteDefinition {
			notes = append(notes, Block{Kind: BlockItem, Start: n.Index, Children: mdBlocks(n, depth+1),
				Source: n.Start, SourceEnd: n.End, Data: n})
			continue
		}
		flush()
		if b, ok := mdBlock(n, depth); ok {
			out = append(out, b)
		}
	}
	flush()
	return out
}

func mdBlock(n *markdown.Node, depth int) (Block, bool) {
	b := Block{Source: n.Start, SourceEnd: n.End, Data: n}
	if depth >= markdownMaxDepth {
		switch n.Kind {
		case markdown.BlockQuote, markdown.List, markdown.Item:
			// Too deep to nest further: show the rest as plain text.
			b.Kind, b.Spans = BlockParagraph, []Span{{Text: n.Text()}}
			return b, true
		}
	}
	switch n.Kind {
	case markdown.Paragraph:
		if img := n.FirstChild; img != nil && img == n.LastChild && img.Kind == markdown.Image {
			b.Kind, b.Image = BlockImage, img.Destination
			b.Spans = []Span{{Text: img.Text()}}
			return b, true
		}
		b.Kind, b.Spans = BlockParagraph, mdSpans(n)
	case markdown.Heading:
		b.Kind, b.Level, b.Spans = BlockHeading, n.Level, mdSpans(n)
	case markdown.BlockQuote:
		b.Kind, b.Children = BlockQuote, mdBlocks(n, depth+1)
	case markdown.List:
		b.Kind = BlockList
		if l := n.List; l != nil {
			b.Ordered, b.Start, b.Tight = l.Ordered, l.Start, l.Tight
		}
		b.Children = mdBlocks(n, depth+1)
	case markdown.Item:
		b.Kind, b.Task, b.Checked, b.Children = BlockItem, n.Task, n.Checked, mdBlocks(n, depth+1)
	case markdown.CodeBlock:
		b.Kind, b.Code = BlockCode, n.Literal
		if f := strings.Fields(n.Info); len(f) > 0 {
			b.Lang = f[0]
		}
	case markdown.HTMLBlock:
		// Raw HTML is shown as written, quietly: the view renders no HTML.
		b.Kind, b.Code, b.Lang = BlockCode, n.Literal, "html"
	case markdown.ThematicBreak:
		b.Kind = BlockRule
	case markdown.Table:
		b.Kind, b.HeaderRows = BlockTable, 1
		for _, a := range n.Align {
			b.Align = append(b.Align, mdAlign(a))
		}
		for row := n.FirstChild; row != nil; row = row.Next {
			var cells []Block
			for c := row.FirstChild; c != nil; c = c.Next {
				cells = append(cells, Block{Kind: BlockParagraph, Spans: mdSpans(c), Source: c.Start, SourceEnd: c.End, Data: c})
			}
			b.Rows = append(b.Rows, cells)
		}
	default:
		return b, false
	}
	return b, true
}

func mdAlign(a markdown.Align) text.Align {
	switch a {
	case markdown.AlignCenter:
		return text.AlignCenter
	case markdown.AlignRight:
		return text.AlignRight
	case markdown.AlignLeft:
		return text.AlignLeft
	}
	return text.AlignStart
}

// mdStyle is the inline style in effect while walking inlines.
type mdStyle struct {
	bold, italic, strike int
	link                 []string
}

func (s *mdStyle) span(t string) Span {
	sp := Span{Text: t}
	switch {
	case s.bold > 0 && s.italic > 0:
		sp.Style = BoldItalic
	case s.bold > 0:
		sp.Style = Bold
	case s.italic > 0:
		sp.Style = Italic
	}
	sp.Strikethrough = s.strike > 0
	if len(s.link) > 0 {
		sp.Link = s.link[len(s.link)-1]
	}
	return sp
}

// mdSpans converts the inline children of n.
func mdSpans(n *markdown.Node) []Span {
	var st mdStyle
	var out []Span
	// The last span (cur) is built in curText so that merging text into
	// it costs only the new text; its Text is set when a span of another
	// style starts or the inlines end (#111).
	var cur Span
	var curText []byte
	hasCur := false
	endSpan := func() {
		if hasCur {
			cur.Text = string(curText)
			out = append(out, cur)
		}
	}
	add := func(sp Span) {
		t := sp.Text
		sp.Text = ""
		// Merge with the previous span when the style is the same.
		if hasCur && cur == sp {
			curText = append(curText, t...)
			return
		}
		endSpan()
		cur, hasCur = sp, true
		curText = append(curText[:0], t...)
	}
	for c := n.FirstChild; c != nil; c = c.Next {
		c.Walk(func(x *markdown.Node, entering bool) bool {
			switch x.Kind {
			case markdown.Text:
				add(st.span(x.Literal))
			case markdown.SoftBreak:
				add(st.span(" "))
			case markdown.LineBreak:
				add(st.span("\n"))
			case markdown.Code:
				sp := st.span(x.Literal)
				sp.Style = Mono
				sp.Background = gfx.RGBA(128, 128, 128, 40)
				add(sp)
			case markdown.HTMLInline:
				if t := strings.ToLower(strings.ReplaceAll(x.Literal, " ", "")); entering && (t == "<br>" || t == "<br/>") {
					add(st.span("\n"))
				} else if entering {
					sp := st.span(x.Literal)
					sp.Muted = true
					add(sp)
				}
			case markdown.Emph:
				st.italic += step(entering)
			case markdown.Strong:
				st.bold += step(entering)
			case markdown.Strikethrough:
				st.strike += step(entering)
			case markdown.Link:
				if entering {
					st.link = append(st.link, x.Destination)
				} else {
					st.link = st.link[:len(st.link)-1]
				}
			case markdown.Image:
				// An image inside text is an inline picture; its text is
				// the alternative text.
				if entering {
					sp := st.span(x.Text())
					sp.Image = &InlineImage{Src: x.Destination}
					add(sp)
				}
				return false
			case markdown.FootnoteReference:
				if entering {
					sp := st.span(strconv.Itoa(x.Index))
					sp.Position, sp.Link = text.Superscript, "footnote:"+x.Label
					add(sp)
				}
			}
			return true
		})
	}
	endSpan()
	return out
}

func step(entering bool) int {
	if entering {
		return 1
	}
	return -1
}

// MarkdownView shows Markdown source as a formatted document: a DocView
// fed by radlib-go's CommonMark and GFM parser. Ticking a task list
// box edits the source and reports it through OnEdit, so a notes app
// can save it (DocView.OnTask, if set, is called as well); links go to
// DocView.OnLink with their destination.
//
// Make one with NewMarkdownView; the zero MarkdownView is not usable.
type MarkdownView struct {
	DocView
	// Options selects the Markdown dialect; nil means GFM. A change
	// takes effect at the next SetMarkdown.
	Options *markdown.Options
	// OnEdit is called with new source after the view changed it (the
	// user ticked a task box). The view already shows the new source.
	// SetMarkdown does not call it.
	OnEdit func(src string)
	// OnReplace, if set, is called before OnEdit with the change alone:
	// bytes [start, end) of the old source became text. The offsets are
	// into the view's own source (Markdown, before the change). An
	// editor showing the same source applies it with TextArea.Replace,
	// keeping its caret and undo history; an editor that may be ahead
	// of the view (it sets the view's source after a pause) must first
	// find the range in its own text, or drop the change.
	OnReplace func(start, end int, text string)

	src string
	doc *markdown.Node
	// changedAt is when SetMarkdown last replaced the source with a
	// different one (zero until then); ScrollSync holds after it.
	changedAt time.Time
}

// NewMarkdownView returns a view of src.
func NewMarkdownView(src string) *MarkdownView {
	v := &MarkdownView{}
	v.Axis = Vertical
	v.taskEdit = v.task
	v.SetMarkdown(src)
	return v
}

// Markdown returns the source shown.
func (v *MarkdownView) Markdown() string { return v.src }

// Document returns the parsed tree of the source shown.
func (v *MarkdownView) Document() *markdown.Node { return v.doc }

// SetMarkdown parses and shows src.
func (v *MarkdownView) SetMarkdown(src string) {
	if v.doc != nil && src != v.src {
		v.changedAt = time.Now()
	}
	v.src = src
	v.doc = markdown.Parse([]byte(src), v.Options)
	v.SetBlocks(MarkdownBlocks(v.doc))
}

// task flips the [ ] or [x] of a task item in the source.
func (v *MarkdownView) task(b *Block, checked bool) {
	s, e := b.Source, min(b.SourceEnd, len(v.src))
	if s < 0 || s >= e {
		return
	}
	item := v.src[s:e]
	i := strings.IndexByte(item, '[')
	if i < 0 || i+2 >= len(item) || item[i+2] != ']' {
		return
	}
	mark := " "
	if checked {
		mark = "x"
	}
	at := s + i + 1
	src := v.src[:at] + mark + v.src[at+1:]
	// Same length, so the other blocks' ranges stay right; keep the
	// widgets (and the scroll position) and only swap the text.
	v.src = src
	v.doc = markdown.Parse([]byte(src), v.Options)
	if v.OnReplace != nil {
		v.OnReplace(at, at+1, mark)
	}
	if v.OnEdit != nil {
		v.OnEdit(src)
	}
}
