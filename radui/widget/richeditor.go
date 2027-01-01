package widget

import (
	"context"
	"fmt"
	"image"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// RichEditorOptions configures NewRichEditor. Nil means the defaults.
type RichEditorOptions struct {
	// Markdown is the syntax SetMarkdown reads and Markdown writes. Nil
	// means markdown.GFM. A MaxMarkdownBytes of zero means no limit
	// here; with one set, Markdown returns "" for content over it.
	Markdown *markdown.Options
}

// RichEditor edits styled text: bold, italic, strikethrough and code,
// links and pictures, in paragraphs, headings, lists, quotes and code
// blocks. It reads and writes Markdown, Blocks and HTML. Use it from the
// UI goroutine. Make one with NewRichEditor; the zero RichEditor is not
// usable.
//
// The editing text (Text) holds the paragraphs joined by '\n', hard line
// breaks as U+2028 and each picture as U+FFFC. All offsets are bytes
// into it. Markdown the editor cannot show as formats (a table, raw
// HTML, a footnote, a list deeper than MaxRichIndent) is kept as source:
// it shows in monospace on a tinted band, is edited as plain Markdown
// and is written back as it was while unchanged. It and code blocks are
// laid out left to right, in a right-to-left layout too, as in
// CodeEditor. Emphasis Markdown has no
// delimiters for, such as bold "(b)" in "a(b)", is written as <strong>,
// <em> or <del> tags, which the editor reads as the formats.
//
// A code block holds no pictures: where a paragraph with one becomes or
// joins code, its alternative text stands in. A heading of level 3 to 6
// is one line, as Markdown writes it: its line breaks become spaces.
//
// Keys: Enter splits the paragraph; on an empty list item it outdents,
// and at the top level ends the list; on an empty last code line it
// leaves the code block, and so does a second empty last line of kept
// source. Shift+Enter inserts a line break (in a heading
// of level 3 to 6 it splits the paragraph, as Enter does). Backspace at
// a paragraph's start first takes its format off (list marker, quote,
// heading), then joins it to the paragraph before. Tab and Shift+Tab
// indent and outdent list items and insert a tab in code; elsewhere
// they move the focus, as they always do after Escape. The format
// actions' shortcuts (FormatActions) work while the editor has the
// focus. Primary+click follows a link; clicking a task box ticks it, as
// Primary+Enter does with the caret in the item (Primary+Shift+Enter
// too, for an editor whose Primary+Enter submits). Screen readers get a
// check box for each item, named after it, which they can tick.
//
// Copy puts Markdown (text/markdown), HTML and plain text on the
// clipboard. Paste takes Markdown first, then HTML (converted with
// markdown.FromHTML), then a picture (OnPasteImage), then plain text.
// Inside a code block a paste is always plain text. From Word, Word
// Online and Google Docs it keeps bold, italic and struck text, text in
// a typewriter font as code, links, headings, lists with their levels
// and numbers, checklists and tables; comments and hidden text are left
// out. Text whose white space the HTML keeps (white-space: pre or
// pre-wrap) keeps its line breaks and indentation, and a block of it in
// a typewriter font, as code editors copy code, is pasted as code.
//
// A screen reader or automation tool that sets the whole text changes
// only the words that differ, as one undo step, so that formats, links
// and pictures stay on the rest.
//
// Markdown typed in the text becomes formats (Autoformat). SetStyler
// takes a spellcheck.Checker to underline misspelled words, and its
// MenuFor gives the suggestions for ContextMenu.
type RichEditor struct {
	ax richAccess
	Base
	// Placeholder is shown, muted, while the editor is empty.
	Placeholder string
	// OnChange is called after each change to the text or its formats:
	// the user's edits and format commands, and the program's edits
	// and commands. SetMarkdown and SetBlocks do not call it.
	OnChange func()
	// OnSelect is called when the caret or selection moves, with byte
	// offsets into Text.
	OnSelect func(start, end int)
	// OnLink is called with a link's target on Primary+click, on Enter
	// in a read-only editor, and from the "Open Link" menu item. Nil:
	// links are not followed. When the text comes from elsewhere, treat
	// the target as untrusted: check its scheme (http, https, mailto)
	// before opening it.
	OnLink func(target any)
	// OnSubmit, if set, makes Enter submit, as in a chat composer:
	// Enter calls it, except inside a list item or code block, where
	// Enter works as usual; Shift+Enter starts a new paragraph;
	// Primary+Enter always submits.
	OnSubmit func()
	// Lines is the preferred height in lines (default 6). MaxLines, if
	// more than Lines, makes the editor grow with its content up to
	// that many lines, then scroll, as TextArea's do.
	Lines, MaxLines int
	// LoadImage and LoadImageAsync turn a picture's Src into a picture,
	// as DocView's do. A picture with neither, or one not loaded yet,
	// shows as an empty box. They are also given the sources of
	// pictures the user pastes (an http, https or relative address;
	// others are dropped), as soon as they are shown: a loader should
	// check what it fetches.
	LoadImage      func(src any) image.Image
	LoadImageAsync func(ctx context.Context, src any, done func(image.Image))
	// OnPasteImage is called when the user pastes or drops a picture
	// (image/png and the other image types on offer). The app stores
	// data and returns the InlineImage to insert, with its Src. Nil, or
	// false: the picture is not pasted.
	OnPasteImage func(mime string, data []byte) (InlineImage, bool)
	// PasteMarkdown makes a plain-text paste read as Markdown.
	PasteMarkdown bool
	// Autoformat turns Markdown into formats as it is typed: "**bold**",
	// "*italic*" or "_italic_", "~~struck~~" and "`code`" when the
	// closing mark is typed, and at a paragraph's start "# " to
	// "###### " (a heading), "- " (a bulleted list), "1. " (a numbered
	// one, from any number to 999), "[ ] " or "[x] " (a checklist),
	// "> " (a quote), and "```" or "```go" with a space or Enter (a code
	// block). It is an undo step of its own: Undo right after gives the
	// text back as it was typed. It leaves alone code, pasted and dropped
	// text, text an input method is still composing, a mark after a
	// backslash, marks in an address, and marks inside words ("2*3*4",
	// "snake_case"): a closing mark that turns out to be in one goes back
	// to text at the next key.
	// NewRichEditor turns it on; set false to turn it off.
	Autoformat bool

	area *TextArea
	doc  *richDoc
	last string // the text the model knows: changed's old text
	// loading is set while SetMarkdown or SetBlocks puts in a new text
	// with its own model.
	loading bool
	// typing is the format the next typed text takes at typingAt,
	// after ToggleFormat at a bare caret.
	typing   *richRun
	typingAt int
	autoLast *autoDone // see autoTakeBack
	quiet    bool      // do not call OnChange
	// ins, if set, is the format the next edit's text takes, and post
	// runs after the model follows that edit (inside the undo step).
	ins  *richRun
	post func(text string, at int, s string)
	// exact makes the next edit go in as it is (see fit): its post sets
	// the formats.
	exact bool
	// wide is the edit fit widened, for changed.
	wide *richWide

	acts    []*Action
	actFor  map[string]*Action
	esc     bool   // Escape was just pressed: the next Tab moves the focus
	kindNow string // the caret paragraph's kind, as last announced

	starts   []int // paragraph starts of startsOf
	startsOf string
	themeKey string

	imgMu sync.Mutex
	tried map[*InlineImage]context.CancelFunc
}

// NewRichEditor returns an empty RichEditor.
func NewRichEditor(opt *RichEditorOptions) *RichEditor {
	o := markdown.GFM
	if opt != nil && opt.Markdown != nil {
		o = *opt.Markdown
	}
	e := &RichEditor{area: NewTextArea(), Lines: 6, Autoformat: true}
	e.doc = &richDoc{srcs: map[int]*richSrc{}, paras: []ParagraphFormat{{}}, opt: &o}
	a := e.area
	a.SetIndent("")
	a.Filter = func(r rune) bool { return r != '\uFFFC' && r != '\r' }
	a.ed.rich = &richHook{
		para:    e.para,
		changed: e.changed,
		fit:     e.fit,
		plain:   func(a, b int) string { return e.doc.plainText(e.Text(), a, b) },
		access:  e.access,
		follow:  e.accessFollow,
		setText: e.accSetText,
		state:   func() any { return e.doc.state() },
		restore: func(s any) { e.doc.restore(s); e.autoLast = nil },
		size:    func(s any) int { return e.doc.stateSize(s) },
		typed:   e.autoformat,
	}
	a.hooks = &areaHooks{event: e.event, paint: e.paint, accept: e.acceptDrop, drop: e.drop}
	a.OnChange = func(string) {
		if a.growing() {
			a.Relayout() // a format can change the height alone
		}
		if !e.loading && !e.quiet && e.OnChange != nil {
			e.OnChange()
		}
		e.syncActions()
	}
	a.OnSelect = e.selected
	a.ContextMenu = func() []*MenuItem {
		if e.ContextMenu != nil {
			return e.ContextMenu()
		}
		return e.EditMenu()
	}
	e.SetChildren(a)
	return e
}

// Measure returns the size the editor wants (Widget).
func (e *RichEditor) Measure(c Constraints) Size {
	e.area.Lines, e.area.MaxLines, e.area.Placeholder = e.Lines, e.MaxLines, e.Placeholder
	return MeasureChild(e.area, c)
}

// Arrange gives the editing area the whole editor (Widget).
func (e *RichEditor) Arrange() {
	e.area.Placeholder = e.Placeholder
	e.area.WidgetBase().SetRect(e.Bounds())
}

// Paint draws nothing: the editing area draws the text (Widget).
func (e *RichEditor) Paint(*Painter) {}

// Focus gives the editor the keyboard focus.
func (e *RichEditor) Focus() { e.area.Focus() }

// Text returns the editing text: paragraphs joined by '\n', hard line
// breaks as U+2028, pictures as U+FFFC.
func (e *RichEditor) Text() string { return e.area.ed.text }

// PlainText is Text for people: line breaks as '\n', pictures as their
// alternative text. It is what a plain-text copy writes.
func (e *RichEditor) PlainText() string {
	t := e.Text()
	return e.doc.plainText(t, 0, len(t))
}

// IsEmpty reports whether the editor holds no text.
func (e *RichEditor) IsEmpty() bool { return e.Text() == "" }

// Markdown returns the content as Markdown.
func (e *RichEditor) Markdown() string { return e.doc.markdown(e.Text()) }

// HTML returns the content as an HTML fragment, as
// markdown.RenderHTML writes it with SafeHTML set: raw HTML and unsafe
// links are left out.
func (e *RichEditor) HTML() string { return e.doc.html(e.Text()) }

// Blocks returns the content as DocView blocks (MarkdownBlocks of the
// Markdown tree). Their source ranges are zero.
func (e *RichEditor) Blocks() []Block {
	bs := MarkdownBlocks(e.doc.shown(e.Text(), false))
	zeroSources(bs)
	return bs
}

func zeroSources(bs []Block) {
	for i := range bs {
		bs[i].Source, bs[i].SourceEnd = 0, 0
		zeroSources(bs[i].Children)
		for _, row := range bs[i].Rows {
			zeroSources(row)
		}
	}
}

// SetMarkdown replaces the content with Markdown src. For a document
// cut at a limit it sets what was read and returns markdown.ParseErr's
// error. It is not an undo step: it clears the undo history.
func (e *RichEditor) SetMarkdown(src string) error {
	t, d, err := richFromMarkdown(src, e.doc.opt)
	e.load(t, d)
	return err
}

// SetBlocks replaces the content with blocks. Span fields with no
// Markdown form (Size, Scale, Color, Muted, Background, Underline,
// Position) are dropped; a table or rule is kept as Markdown source. It
// clears the undo history.
func (e *RichEditor) SetBlocks(blocks []Block) {
	t, d := richFromBlocks(blocks)
	e.load(t, d)
}

func (e *RichEditor) load(t string, d *richDoc) {
	d.opt = e.doc.opt
	if d.srcs == nil {
		d.srcs = map[int]*richSrc{}
	}
	e.cancelLoads()
	e.doc = d
	e.ax = richAccess{next: e.ax.next}
	e.loading = true
	e.area.ed.setText(t)
	e.loading = false
	e.last = t
	e.typing, e.ins, e.post = nil, nil, nil
	e.area.ed.caret, e.area.ed.anchor = 0, 0
	e.area.sync(true)
	e.syncActions()
}

// changed follows the editor's edit text[a:b] -> s in the model.
func (e *RichEditor) changed(a, b int, s string) {
	e.ax.shift(a, b, len(s))
	t := e.area.ed.text
	w := e.wide
	if w != nil {
		e.wide = nil
		b, s = w.b, w.s
	}
	if e.loading {
		e.last = t
		return
	}
	ins := e.insFormat(a, b)
	if e.ins != nil {
		ins = *e.ins
		e.ins = nil
	}
	if w != nil {
		// The edit asked for, then those it brings with it, which keep
		// the formats of the text around them.
		mid := e.last[:a] + s + e.last[b:]
		e.doc.changed(mid, a, b, e.last[a:b], s, ins)
		e.doc.runs = e.doc.refit(mid, w.edits)
		e.doc.normalize(t)
	} else {
		e.doc.changed(t, a, b, e.last[a:b], s, ins)
	}
	// A kept-source block whose text is all gone is no longer source.
	if k := richParaOf(t, a); k < len(e.doc.paras) && e.doc.paras[k].Source {
		f := e.doc.paras[k]
		pa, pb := e.bounds(k)
		alone := (k == 0 || !sameBand(e.doc.paras[k-1], f)) && (k+1 >= len(e.doc.paras) || !sameBand(f, e.doc.paras[k+1]))
		if pa == pb && alone {
			e.doc.paras[k] = ParagraphFormat{}
		}
	}
	if p := e.post; p != nil {
		e.post = nil
		p(t, a, s)
	}
	e.typing = nil
	e.last = t
}

// insFormat returns the format text typed over old text[a:b] takes:
// the typing format, or that of the text it continues. Typing at the end
// of a link does not extend the link.
func (e *RichEditor) insFormat(a, b int) richRun {
	t := e.last
	p := richParaOf(t, a)
	if p < len(e.doc.paras) && banded(e.doc.paras[p]) {
		return richRun{}
	}
	if e.typing != nil && e.typingAt == a && a == b {
		return *e.typing
	}
	at := a
	if a == b && a > 0 && t[a-1] != '\n' {
		at = a - 1
	}
	r, ok := e.doc.runAt(at)
	if !ok || r.img != nil || r.raw || r.start > at {
		return richRun{}
	}
	out := richRun{f: r.f}
	if r.link != nil && (r.start < a && a < r.end || a < b) {
		out.link, out.title = r.link, r.title
	}
	return out
}

// bounds returns paragraph p's range in the text, from a cache of
// paragraph starts.
func (e *RichEditor) bounds(p int) (int, int) {
	t := e.area.ed.text
	if e.startsOf != t || e.starts == nil {
		e.starts = e.starts[:0]
		e.starts = append(e.starts, 0)
		for i := 0; i < len(t); i++ {
			if t[i] == '\n' {
				e.starts = append(e.starts, i+1)
			}
		}
		e.starts = append(e.starts, len(t)+1)
		e.startsOf = t
	}
	if p+1 >= len(e.starts) {
		return len(t), len(t)
	}
	return e.starts[p], e.starts[p+1] - 1
}

// unit is the theme's body size, the step of indents and spacing.
func (e *RichEditor) unit() float64 {
	if th := e.Theme(); th != nil {
		return th.FontSize
	}
	return 14
}

// indentOf returns paragraph f's start-side indent, and where its list
// marker and quote bar go.
func (e *RichEditor) indentOf(f ParagraphFormat) (indent, marker, bar float64) {
	u := e.unit()
	step := 1.6 * u
	if f.Quote {
		bar = 0.2 * u
		indent = 1.2 * u
	}
	if f.Kind == BlockItem || f.Continue {
		marker = indent + float64(f.Indent)*step
		indent += float64(f.Indent+1) * step
	}
	if f.Kind == BlockCode || f.Source {
		indent += 0.5 * u
	}
	return indent, marker, bar
}

// banded reports a paragraph drawn on a tinted band: code and source.
func banded(f ParagraphFormat) bool { return f.Kind == BlockCode || f.Source }

// sameBand reports whether paragraph f continues the band of g, the
// paragraph before it: lines of one code block or one kept-source block.
func sameBand(g, f ParagraphFormat) bool {
	if g.Source || f.Source {
		return g.Source && f.Source && g.src == f.src
	}
	return g.Kind == BlockCode && f.Kind == BlockCode && !f.first && g.Quote == f.Quote
}

// para is the layout hook: paragraph i's spans, indent and spacing.
func (e *RichEditor) para(i int, para string) *richPara {
	th := e.Theme()
	if th == nil || i >= len(e.doc.paras) {
		return nil
	}
	ed := &e.area.ed
	t := ed.text
	f := e.doc.paras[i]
	a, b := e.bounds(i)
	indent, _, _ := e.indentOf(f)
	rp := &richPara{indent: indent, ltr: banded(f)}
	if i > 0 {
		prev := e.doc.paras[i-1]
		switch {
		case f.Kind == BlockHeading:
			rp.above = 0.6 * e.unit()
		case banded(f) && !sameBand(prev, f) || banded(prev) && !banded(f):
			rp.above = 0.3 * e.unit()
		}
	}
	size, style := th.FontSize, Regular
	if f.Kind == BlockHeading {
		role := TypeH1 + TypeRole(min(max(f.Level, 1), 6)-1)
		size, style = th.TypeSize(role), th.Type[role].Style
	}
	mono := banded(f)
	maxW := e.area.textWidth() - indent
	var key strings.Builder
	key.WriteString(e.themeTag(th))
	fmt.Fprintf(&key, "|%d,%d,%v,%v|", f.Kind, f.Level, f.Source, maxW)
	plain := e.spanStyle(th, richRun{}, size, style, mono, maxW)
	var spans []text.Span
	pos := a
	for _, r := range e.doc.runsIn(a, b) {
		if r.start > pos {
			spans = append(spans, text.Span{Text: t[pos:r.start], Style: plain})
		}
		st := e.spanStyle(th, r, size, style, mono, maxW)
		spans = append(spans, text.Span{Text: t[r.start:r.end], Style: st})
		fmt.Fprintf(&key, "%d,%d,%d,%v,%v", r.start-a, r.end-a, r.f, r.link != nil, r.raw)
		if st.Inline != nil {
			fmt.Fprintf(&key, ",%v,%v", st.Inline.Width, st.Inline.Height)
		}
		key.WriteByte(';')
		pos = r.end
	}
	if pos < b || len(spans) == 0 {
		spans = append(spans, text.Span{Text: t[pos:b], Style: plain})
	}
	composing := ed.preedit != "" && a <= ed.caret && ed.caret <= b
	if !composing { // the preedit moves the offsets the marks are in
		if marks := e.marksOf(i, t[a:b]); len(marks) > 0 {
			spans, rp.marks = markSpans(spans, marks, func(st *text.Style) {
				// A link over a find highlight is read against that.
				if st.Data != nil {
					st.Color = th.linkColor(over(st.Background, th.Field))
				}
			})
			key.WriteString(styleKey("", marks))
		}
	}
	if composing {
		st := plain
		if r := e.insFormat(ed.caret, ed.caret); !r.plain() && !mono {
			st = e.spanStyle(th, r, size, style, mono, maxW)
		}
		st.Underline = true
		spans = insertSpan(spans, ed.caret-a, text.Span{Text: ed.preedit, Style: st})
		fmt.Fprintf(&key, "pre%d", ed.caret-a)
	}
	rp.spans = spans
	rp.key = key.String()
	return rp
}

// SetStyler sets the styler that marks the text, such as a
// spellcheck.Checker, or nil for none. Its lines are the paragraphs of
// Text. Colours, backgrounds, lines and wavy underlines are drawn over
// the text's formats; Bold and Italic are ignored. Nothing is drawn in
// code, kept source and raw HTML (IsCode), and a wavy underline that
// reaches into them is left out whole. The styler is told the current
// text at once, as TextArea.SetStyler tells it.
func (e *RichEditor) SetStyler(s TextStyler) { e.area.SetStyler(s) }

// Styler returns the styler set with SetStyler.
func (e *RichEditor) Styler() TextStyler { return e.area.Styler() }

// Restyle asks the styler for every paragraph's styles again, after they
// changed without an edit.
func (e *RichEditor) Restyle() { e.area.Restyle() }

// IsCode reports whether any of bytes [start, end) of Text is code (a
// code span or block), Markdown kept as source or raw HTML: text that is
// not prose. With start equal to end it looks at the character there.
func (e *RichEditor) IsCode(start, end int) bool {
	t := e.Text()
	start = max(0, min(start, len(t)))
	end = max(start, min(end, len(t)))
	for p := richParaOf(t, start); p < len(e.doc.paras); p++ {
		if a, _ := e.bounds(p); a > end || a == end && a > start {
			break
		}
		if banded(e.doc.paras[p]) {
			return true
		}
	}
	for _, r := range e.doc.runsIn(start, max(end, start+1)) {
		if r.raw || r.f&FormatCode != 0 {
			return true
		}
	}
	return false
}

// marksOf returns the marks over paragraph i, whose text is para: the
// styler's, outside code, and over them a FindBar's matches.
func (e *RichEditor) marksOf(i int, para string) []TextStyle {
	var st []TextStyle
	if s := e.area.ed.styler; s != nil && !banded(e.doc.paras[i]) {
		a, _ := e.bounds(i)
		pos := 0
		for _, m := range s.StyleLine(i, para) {
			m.Start, m.End = max(m.Start, pos), min(m.End, len(para))
			m.Bold, m.Italic = false, false
			if m.Start >= m.End {
				continue
			}
			pos = m.End
			// The parts of m outside code.
			at := m.Start
			from := len(st)
			add := func(end int) {
				if at < end {
					p := m
					p.Start, p.End = at, end
					st = append(st, p)
				}
			}
			for _, r := range e.doc.runsIn(a+m.Start, a+m.End) {
				if r.raw || r.f&FormatCode != 0 {
					m.Wavy = gfx.Color{}
					add(r.start - a)
					at = max(at, r.end-a)
				}
			}
			add(m.End)
			for k := from; k < len(st); k++ {
				st[k].Wavy = m.Wavy
			}
		}
	}
	return withFindMarks(e.area.ed.findMarks, i, para, st)
}

// markSpans lays marks, in order and not overlapping, over a paragraph's
// spans: their colours, lines and backgrounds, and, apart, their wavy
// underlines. The spans keep their faces, and pictures stay as they are.
func markSpans(spans []text.Span, marks []TextStyle, onFill func(*text.Style)) ([]text.Span, []wavyMark) {
	var out []text.Span
	var wavy []wavyMark
	k, pos := 0, 0
	for _, sp := range spans {
		end := pos + len(sp.Text)
		for at := pos; at < end; {
			for k < len(marks) && marks[k].End <= at {
				k++
			}
			next, st := end, sp.Style
			if k < len(marks) {
				if m := marks[k]; m.Start > at {
					next = min(end, m.Start)
				} else {
					next = min(end, m.End)
					if st.Inline == nil {
						if m.Color.A != 0 {
							st.Color = m.Color
						}
						if m.Background.A != 0 {
							st.Background = m.Background
							if m.Color.A == 0 {
								onFill(&st)
							}
						}
						st.Underline = st.Underline || m.Underline
						st.Strikethrough = st.Strikethrough || m.Strikethrough
					}
				}
			}
			out = append(out, text.Span{Text: sp.Text[at-pos : next-pos], Style: st})
			at = next
		}
		if sp.Text == "" {
			out = append(out, sp)
		}
		pos = end
	}
	for _, m := range marks {
		if m.Wavy.A != 0 && m.Start < m.End && m.End <= pos {
			wavy = append(wavy, wavyMark{m.Start, m.End, m.Wavy})
		}
	}
	return out, wavy
}

// themeTag tells layouts made with different themes apart.
func (e *RichEditor) themeTag(th *Theme) string {
	k := fmt.Sprintf("%p", th)
	if k != e.themeKey {
		e.themeKey = k
	}
	return e.themeKey
}

// insertSpan inserts sp at byte offset at of the spans' text.
func insertSpan(spans []text.Span, at int, sp text.Span) []text.Span {
	n := 0
	for k, s := range spans {
		if at <= n+len(s.Text) {
			l, r := s, s
			l.Text, r.Text = s.Text[:at-n], s.Text[at-n:]
			out := append([]text.Span(nil), spans[:k]...)
			if l.Text != "" {
				out = append(out, l)
			}
			out = append(out, sp)
			if r.Text != "" {
				out = append(out, r)
			}
			return append(out, spans[k+1:]...)
		}
		n += len(s.Text)
	}
	return append(spans, sp)
}

// spanStyle returns how run r looks in a paragraph of size and style.
func (e *RichEditor) spanStyle(th *Theme, r richRun, size float64, style FontStyle, mono bool, maxW float64) text.Style {
	if mono {
		return text.Style{Face: th.Face(Mono, 0)}
	}
	bold := style == Bold || style == BoldItalic || r.f&FormatBold != 0
	italic := style == Italic || style == BoldItalic || r.f&FormatItalic != 0
	fs := Regular
	switch {
	case bold && italic:
		fs = BoldItalic
	case bold:
		fs = Bold
	case italic:
		fs = Italic
	}
	st := text.Style{Face: th.Face(fs, size)}
	if r.f&FormatCode != 0 || r.raw {
		st.Face = th.Face(Mono, size)
		st.Background = codeTint(th)
	}
	if r.raw {
		st.Color = th.TextMuted
	}
	st.Strikethrough = r.f&FormatStrikethrough != 0
	if r.link != nil {
		bg := th.Field
		if st.Background.A != 0 {
			bg = over(st.Background, bg)
		}
		st.Color, st.Underline, st.Data = th.linkColor(bg), true, r.link
	}
	if r.img != nil {
		e.loadImage(r.img)
		w, h := size, size
		if r.img.Image != nil {
			w, h = imageSize(r.img, max(1, maxW))
		}
		st.Inline = &text.Inline{Width: w, Height: h, Descent: r.img.Descent}
	}
	return st
}

// codeTint is the background of code spans, code blocks and source.
func codeTint(th *Theme) gfx.Color { return Mix(th.Field, th.Text, 0.07) }

// loadImage starts loading picture im once, through LoadImage or
// LoadImageAsync.
func (e *RichEditor) loadImage(im *InlineImage) {
	if im.Image != nil || im.Src == nil {
		return
	}
	e.imgMu.Lock()
	if e.tried == nil {
		e.tried = map[*InlineImage]context.CancelFunc{}
	}
	_, done := e.tried[im]
	if !done {
		e.tried[im] = func() {}
	}
	e.imgMu.Unlock()
	if done {
		return
	}
	if e.LoadImage != nil {
		if img := e.LoadImage(im.Src); img != nil {
			im.Image = img
			return
		}
	}
	r := e.Root()
	if e.LoadImageAsync == nil || r == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.imgMu.Lock()
	e.tried[im] = cancel
	e.imgMu.Unlock()
	var once sync.Once
	e.LoadImageAsync(ctx, im.Src, func(img image.Image) {
		once.Do(func() {
			r.Post(func() {
				if ctx.Err() != nil || img == nil {
					cancel()
					return
				}
				cancel()
				im.Image = img
				e.area.ed.layOK = false
				e.area.Relayout()
				e.area.Invalidate()
			})
		})
	})
}

// cancelLoads cancels every picture load, for a new document.
func (e *RichEditor) cancelLoads() {
	e.imgMu.Lock()
	for _, c := range e.tried {
		c()
	}
	e.tried = nil
	e.imgMu.Unlock()
}

// Selection returns the selection's byte range; start equals end for a
// bare caret.
func (e *RichEditor) Selection() (start, end int) { return e.area.Selection() }

// Select sets the selection from anchor to caret.
func (e *RichEditor) Select(anchor, caret int) { e.area.Select(anchor, caret) }

// SelectAll selects everything.
func (e *RichEditor) SelectAll() { e.area.SelectAll() }

// Undo takes back the last change.
func (e *RichEditor) Undo() { e.area.Undo(); e.syncActions() }

// Redo does again what Undo took back.
func (e *RichEditor) Redo() { e.area.Redo(); e.syncActions() }

// CanUndo reports whether there is a change to undo.
func (e *RichEditor) CanUndo() bool { return e.area.CanUndo() }

// CanRedo reports whether there is a change to redo.
func (e *RichEditor) CanRedo() bool { return e.area.CanRedo() }

// MarkSaved marks the content as saved: call it after saving or loading the
// document, or let a DocumentController do so (DocumentController.SetEditor).
// Modified then reports false until the text or a format changes, and again
// when undo or redo brings this state back. Typing that follows is an undo
// step of its own. OnChange is not called.
//
// Experimental: new in 1.4.
func (e *RichEditor) MarkSaved() { e.area.MarkSaved() }

// Modified reports whether the content is in another state than MarkSaved
// marked last; a new, empty editor is not modified, and SetMarkdown and
// SetBlocks make it so until the next MarkSaved. It follows the undo history
// rather than comparing the content, as TextArea.Modified does.
//
// Experimental: new in 1.4.
func (e *RichEditor) Modified() bool { return e.area.Modified() }

// WatchModified calls f with Modified's new value whenever it changes, by
// an edit, a format, undo or redo, SetMarkdown, SetBlocks or MarkSaved,
// until cancel is called. f runs before OnChange and must not change the
// content.
//
// Experimental: new in 1.4.
func (e *RichEditor) WatchModified(f func(modified bool)) (cancel func()) {
	return e.area.WatchModified(f)
}

// SetReadOnly makes the editor read-only, or editable again.
func (e *RichEditor) SetReadOnly(ro bool) {
	e.area.SetReadOnly(ro)
	e.syncActions()
}

// ReadOnly reports whether the editor is read-only.
func (e *RichEditor) ReadOnly() bool { return e.area.ReadOnly() }

// SetMaxLength limits Text to n code points, as TextArea.SetMaxLength
// does; 0 means no limit.
func (e *RichEditor) SetMaxLength(n int) { e.area.SetMaxLength(n) }

// MaxLength returns the limit SetMaxLength set.
func (e *RichEditor) MaxLength() int { return e.area.MaxLength() }

// CaretRect returns the caret in window coordinates. It is empty while
// the editor is not in a Root.
func (e *RichEditor) CaretRect() gfx.Rect { return e.area.CaretRect() }

// TextRect returns the caret rectangle before byte offset i, in the
// editor's coordinates as scrolled.
func (e *RichEditor) TextRect(i int) gfx.Rect { return e.area.TextRect(i) }

// TextAt returns the byte offset nearest p, in the editor's
// coordinates.
func (e *RichEditor) TextAt(p gfx.Point) int { return e.area.TextAt(p) }

// edit replaces text[a:b] with s as the program, with the format ins
// (nil: the format there) and post run inside the undo step.
func (e *RichEditor) edit(a, b int, s string, ins *richRun, post func(t string, at int, s string)) bool {
	ed := &e.area.ed
	e.ins, e.post = ins, post
	ed.programEdit = true
	ok := ed.replace(a, b, s, kindNone)
	ed.programEdit = false
	e.ins, e.post = nil, nil
	e.area.sync(true)
	return ok
}

// Replace replaces bytes [start, end) of Text with s as one undo step,
// as a program's edit: the caret and selection stay on their text. s
// takes the formats and link of the text it replaces (the first
// character's, where that has several), or of the text it is put after.
// OnChange is called. Like SetMarkdown it works in a read-only editor.
// A Replace that would make the text longer than SetMaxLength allows is
// refused whole, as TextArea.Replace is. An offset inside a multi-byte
// character moves back to its start.
func (e *RichEditor) Replace(start, end int, s string) {
	t := e.Text()
	a := max(0, min(start, end, len(t)))
	b := min(max(start, end, 0), len(t))
	// Offsets inside a character go to its start.
	for a > 0 && a < len(t) && !utf8.RuneStart(t[a]) {
		a--
	}
	for b > 0 && b < len(t) && !utf8.RuneStart(t[b]) {
		b--
	}
	s = cleanInput(s)
	if !strings.Contains(t[a:b], "\n") && !strings.Contains(s, "\n") && a < b {
		e.replaceMany([]richEdit{{a: a, b: b, s: s, lo: a, hi: b}}, nil)
		return
	}
	e.area.ed.replaceKeep(a, b, s)
	e.area.sync(false)
	e.syncActions()
}

// InsertText inserts s at the caret, over the selection, in the typing
// format.
func (e *RichEditor) InsertText(s string) {
	a, b := e.Selection()
	e.edit(a, b, cleanInput(s), nil, nil)
}

// InsertImage inserts picture im, with alternative text alt, at the
// caret. In a code block it inserts alt instead.
func (e *RichEditor) InsertImage(alt string, im InlineImage) {
	a, b := e.Selection()
	alt = oneLine(cleanInput(alt))
	if e.inCode(a) {
		e.edit(a, b, alt, nil, nil)
		return
	}
	img := im
	e.edit(a, b, text.ObjectReplacement, &richRun{}, func(t string, at int, s string) {
		if s == text.ObjectReplacement {
			e.doc.addRun(richRun{start: at, end: at + len(s), img: &img, alt: alt})
			e.doc.normalize(t)
		}
	})
}

// inCode reports whether offset i is in a code block or kept source,
// which take plain text only.
func (e *RichEditor) inCode(i int) bool {
	p := richParaOf(e.Text(), i)
	return p < len(e.doc.paras) && banded(e.doc.paras[p])
}

// formatRanges calls fn for the parts of [a, b) outside code blocks and
// kept source.
func (e *RichEditor) formatRanges(a, b int, fn func(x, y int)) {
	t := e.Text()
	for p := richParaOf(t, a); p < len(e.doc.paras); p++ {
		pa, pb := e.bounds(p)
		if pa > b || pa == b && a < b {
			break
		}
		if !banded(e.doc.paras[p]) {
			x, y := max(a, pa), min(b, pb)
			if x < y {
				fn(x, y)
			}
		}
	}
}

// applyText changes the runs of [a, b) outside code blocks and kept
// source with fn, in one pass over the model.
func (e *RichEditor) applyText(a, b int, fn func(r *richRun)) {
	t := e.Text()
	e.bounds(0) // fills e.starts for t
	e.doc.apply(t, a, b, func(r *richRun) {
		p := sort.SearchInts(e.starts, r.start+1) - 1
		if p >= 0 && p < len(e.doc.paras) && banded(e.doc.paras[p]) {
			return
		}
		fn(r)
	})
	// A gap run across paragraphs may reach into code.
	e.doc.stripCode(t, richParaOf(t, a), richParaOf(t, b))
}

// Format returns the formats all of the selection has, or the typing
// format at a bare caret, for toolbar buttons.
func (e *RichEditor) Format() TextFormat {
	a, b := e.Selection()
	if a == b {
		if e.typing != nil && e.typingAt == a {
			return e.typing.f
		}
		return e.insFormat(a, a).f
	}
	// Pictures and raw HTML take no formats, so they do not count.
	all, any := ^TextFormat(0), false
	t := e.Text()
	e.formatRanges(a, b, func(x, y int) {
		pos := x
		gap := func(to int) {
			if strings.Trim(t[pos:to], "\n") != "" {
				all, any = 0, true
			}
		}
		for _, r := range e.doc.runsIn(x, y) {
			gap(max(pos, r.start))
			if r.img == nil && !r.raw {
				all &= r.f
				any = true
			}
			pos = max(pos, min(r.end, y))
		}
		gap(max(pos, y))
	})
	if !any {
		return 0
	}
	return all
}

// ToggleFormat sets f on the selection, or clears it when all of the
// selection has it; at a bare caret it changes the typing format. One
// undo step. Code blocks and kept source take no formats. It does
// nothing in a read-only editor.
func (e *RichEditor) ToggleFormat(f TextFormat) {
	a, b := e.Selection()
	if e.ReadOnly() || a == b && e.inCode(a) {
		e.syncActions() // Action.Run has ticked the action already
		return
	}
	on := e.Format()&f != f
	if a == b {
		cur := e.Format()
		r := richRun{f: cur}
		if on {
			r.f |= f
		} else {
			r.f &^= f
		}
		if r.f&FormatCode != 0 && f == FormatCode {
			r.f = FormatCode
		}
		e.typing, e.typingAt = &r, a
		e.autoLast = nil
	} else if !e.formatStep(a, b, func(r *richRun) {
		if r.img != nil || r.raw {
			return
		}
		if on {
			r.f |= f
		} else {
			r.f &^= f
		}
	}) {
		e.syncActions()
		return
	}
	e.syncActions()
	e.announceFormat(f, on)
}

func (e *RichEditor) announceFormat(f TextFormat, on bool) {
	str := stringsOf(e)
	var s string
	switch f {
	case FormatBold:
		s = pick(on, str.RichBold, str.RichNotBold)
	case FormatItalic:
		s = pick(on, str.RichItalic, str.RichNotItalic)
	case FormatStrikethrough:
		s = pick(on, str.RichStrikethrough, str.RichNotStrikethrough)
	case FormatCode:
		s = pick(on, str.RichCode, str.RichNotCode)
	}
	e.announce(s)
}

func pick(on bool, a, b string) string {
	if on {
		return a
	}
	return b
}

func (e *RichEditor) announce(s string) {
	if r := e.Root(); r != nil && s != "" {
		r.Announce(s, a11y.Polite)
	}
}

// formatStep changes the runs of [a, b) with fn (applyText) as one undo
// step, and reports whether it changed anything: when nothing did, the
// history, the redo steps included, stays as it was.
func (e *RichEditor) formatStep(a, b int, fn func(r *richRun)) bool {
	before := e.doc.state()
	e.applyText(a, b, fn)
	if slices.EqualFunc(before.(*richState).runs, e.doc.runs, sameRun) {
		return false
	}
	e.area.ed.stateStep(before)
	return true
}

// sameRun reports whether r and o are the same run. An app's link target
// that == cannot compare is compared deeply.
func sameRun(r, o richRun) bool {
	if !linkEq(r.link, o.link) && !reflect.DeepEqual(r.link, o.link) {
		return false
	}
	r.link, o.link = nil, nil
	return r == o
}

// LinkAt returns the link around byte offset i and its range.
func (e *RichEditor) LinkAt(i int) (target any, start, end int, ok bool) {
	return e.doc.linkAt(i)
}

// SetLink links the selection (or, at a bare caret inside a link, the
// whole link) to target; nil removes the link. Markdown writes a string
// target as the link's destination and any other target as plain text.
// Code blocks and kept source take no links. A link title read from
// Markdown stays while the destination does. One undo step, none when
// nothing changes; nothing in a read-only editor.
func (e *RichEditor) SetLink(target any) {
	a, b := e.Selection()
	if e.ReadOnly() {
		return
	}
	if a == b {
		_, la, lb, ok := e.LinkAt(a)
		if !ok {
			return
		}
		a, b = la, lb
	}
	title := e.linkTitle(a, b, target)
	e.formatStep(a, b, func(r *richRun) { r.link, r.title = target, title })
}

// linkTitle is the title a link in [a, b) to target has, or "".
func (e *RichEditor) linkTitle(a, b int, target any) string {
	for _, r := range e.doc.runsIn(a, b) {
		if r.title != "" && linkEq(r.link, target) {
			return r.title
		}
	}
	return ""
}

// InsertLink inserts label, linked to target, at the caret. An empty
// label inserts the target, when it is a string.
func (e *RichEditor) InsertLink(label string, target any) {
	label = oneLine(cleanInput(label))
	if label == "" {
		label, _ = target.(string)
		label = oneLine(cleanInput(label))
	}
	a, b := e.Selection()
	if label == "" || e.inCode(a) {
		e.edit(a, b, label, nil, nil)
		return
	}
	e.edit(a, b, label, &richRun{link: target}, nil)
}

// ParagraphFormat returns the format of the caret's paragraph.
func (e *RichEditor) ParagraphFormat() ParagraphFormat {
	p := richParaOf(e.Text(), e.area.ed.caret)
	if p >= len(e.doc.paras) {
		return ParagraphFormat{}
	}
	f := e.doc.paras[p]
	f.src, f.first, f.qfirst, f.start = 0, false, false, 0
	return f
}

// SetParagraphFormat sets the format of every paragraph the selection
// touches. Source is ignored: setting a format turns kept source into
// plain text. One undo step; nothing in a read-only editor (as for
// IndentList and OutdentList).
func (e *RichEditor) SetParagraphFormat(f ParagraphFormat) {
	e.setParas(func(g *ParagraphFormat) {
		src, first, qfirst, start := g.src, g.first, g.qfirst, g.start
		*g = f
		g.src, g.first, g.qfirst, g.start = src, first, qfirst, start
		g.Source = false
	})
}

// setParas changes the selection's paragraphs with fn, as one undo
// step, and announces the caret paragraph's new kind.
func (e *RichEditor) setParas(fn func(f *ParagraphFormat)) {
	if e.ReadOnly() {
		return
	}
	a, b := e.Selection()
	t := e.Text()
	ka, kb := richParaOf(t, a), richParaOf(t, b)
	// fn once for each paragraph, then what the new formats cannot hold.
	var next []ParagraphFormat
	var edits []richEdit
	same := true
	for p := ka; p <= kb && p < len(e.doc.paras); p++ {
		f := e.doc.paras[p]
		fn(&f)
		// A format turns kept source into plain text; one that fn
		// leaves as it was keeps it.
		if f != e.doc.paras[p] && e.doc.paras[p].Source {
			f.Source = false
		}
		next = append(next, f)
		same = same && f.normal() == e.doc.paras[p]
		x, y := e.bounds(p)
		edits = append(edits, e.doc.unfit(t, x, y, f.normal())...)
	}
	set := func(t string) {
		i := 0
		e.doc.setParas(t, ka, kb, func(f *ParagraphFormat) { *f = next[i]; i++ })
	}
	switch {
	case len(edits) > 0:
		e.replaceMany(edits, set)
	case !same: // else there is nothing to undo
		before := e.doc.state()
		set(t)
		e.area.ed.stateStep(before)
	}
	e.area.sync(true)
	e.syncActions()
	e.kindNow = e.kindName(e.ParagraphFormat())
	e.announce(e.kindNow)
}

// IndentList moves the selection's list items a level deeper, at most one
// below the item before: Markdown has no deeper form, so the first item of
// a list stays where it is. Kept source in the selection stays as it is.
func (e *RichEditor) IndentList() {
	a, _ := e.Selection()
	var prev ParagraphFormat // the paragraph before, as it will be
	if k := richParaOf(e.Text(), a); k > 0 && k <= len(e.doc.paras) {
		prev = e.doc.paras[k-1]
	}
	e.setParas(func(f *ParagraphFormat) {
		if !f.Source && (f.Kind == BlockItem || f.Continue) {
			deepest := 0
			if (prev.Kind == BlockItem || prev.Continue) && prev.Quote == f.Quote {
				deepest = prev.Indent
				if f.Kind == BlockItem {
					deepest++
				}
			}
			f.Indent = max(f.Indent, min(f.Indent+1, deepest, MaxRichIndent-1))
		}
		prev = *f
	})
}

// OutdentList moves the selection's list items a level out; a top-level
// item becomes a paragraph. Kept source in the selection stays as it is.
func (e *RichEditor) OutdentList() {
	e.setParas(func(f *ParagraphFormat) {
		switch {
		case f.Source, f.Kind != BlockItem && !f.Continue:
		case f.Indent > 0:
			f.Indent--
		case f.Kind == BlockItem:
			f.Kind = BlockParagraph
		default:
			f.Continue = false
		}
	})
}

// kindName names a paragraph's kind for announcements.
func (e *RichEditor) kindName(f ParagraphFormat) string {
	str := stringsOf(e)
	switch {
	case f.Source:
		return str.RichCodeBlock
	case f.Kind == BlockHeading:
		switch f.Level {
		case 1:
			return str.RichHeading1
		case 2:
			return str.RichHeading2
		case 3:
			return str.RichHeading3
		case 4:
			return str.RichHeading4
		case 5:
			return str.RichHeading5
		}
		return str.RichHeading6
	case f.Kind == BlockCode:
		return str.RichCodeBlock
	case f.Kind == BlockItem && f.Task:
		return str.RichChecklist
	case f.Kind == BlockItem && f.Ordered:
		return str.RichNumberedList
	case f.Kind == BlockItem:
		return str.RichBulletedList
	case f.Quote:
		return str.RichQuote
	}
	return str.RichParagraph
}

// selected follows the caret: typing format, actions, OnSelect and the
// announcement of the paragraph kind the caret moved into.
func (e *RichEditor) selected(start, end int) {
	if e.typing != nil && (start != end || start != e.typingAt) {
		e.typing = nil
	}
	if e.autoLast != nil && (start != end || start != e.autoLast.at) {
		e.autoLast = nil
	}
	e.syncActions()
	if k := e.kindName(e.ParagraphFormat()); k != e.kindNow {
		if e.kindNow != "" && e.area.Focused() {
			e.announce(k)
		}
		e.kindNow = k
	}
	if e.OnSelect != nil {
		e.OnSelect(start, end)
	}
}
