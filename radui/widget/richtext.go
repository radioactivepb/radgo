package widget

import (
	"image"
	"math"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/words"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// Span is a piece of a RichText in one style. Its fonts come from the
// theme, so the text follows theme changes.
//
// The zero Span is empty regular text in the theme's size and colour.
type Span struct {
	// Text is the span's text; Style its font style.
	Text  string
	Style FontStyle // Regular, Bold, Italic, BoldItalic or Mono
	// Size is the font size in logical pixels; 0 is the theme's. Scale,
	// if not 0, multiplies the theme's size instead (headings).
	Size, Scale float64
	// Color is the text colour; zero is the theme's text colour, or its
	// muted colour when Muted is set, or the accent for links, lightened or
	// darkened as far as it takes to read it (4.5 to 1 on the theme's
	// window, surface and field colours; a RichText does not know of
	// another fill behind it).
	Color gfx.Color
	Muted bool
	// Background fills behind the text (inline code, highlights).
	Background               gfx.Color
	Underline, Strikethrough bool
	// Position sets the span as superscript or subscript: smaller and
	// raised or lowered (text.Style.Position). Zero keeps it on the
	// baseline.
	Position text.Position
	// Link, if not nil, makes the span a link: drawn in the accent
	// colour and underlined, with a hand cursor, and passed to
	// RichText.OnLink when clicked.
	Link any
	// Image, if not nil, makes the span an inline picture that flows
	// with the text (see InlineImage); Text is then the picture's
	// alternative text. While Image.Image is nil the span shows Text
	// instead, in the muted colour unless Color or Link says otherwise.
	// A shown picture ignores Color, Underline, Strikethrough and
	// Position (a superscript picture still sits on the baseline; a
	// linked one is not underlined).
	Image *InlineImage
}

// InlineImage is a picture inside a paragraph (Span.Image). It is laid
// out as one character: it sits on the baseline, the line grows to
// hold it, lines may break before and after it, and it is selected,
// hit and passed over by the caret as a whole. In RichText.Text it is
// U+FFFC (text.ObjectReplacement); copying a selection gives the
// span's Text, its alternative text, in its place, and screen readers
// read that text as the picture's name (an empty Text marks a
// decorative picture, which they skip). A linked picture follows its
// span's Link like linked text.
//
// RichText reads an InlineImage when it lays out; to change one, set a
// new value with SetSpans.
type InlineImage struct {
	// Image is the picture. Nil shows the span's Text in its place, as
	// while a picture loads; DocView fills it in from Src.
	Image image.Image
	// Src is where the picture comes from, such as a Markdown image's
	// destination: DocView passes it to LoadImage and LoadImageAsync.
	// RichText does not read it.
	Src any
	// Width and Height are the size the picture is shown at, in logical
	// pixels. Zero for both means the picture's own size, one image
	// pixel to a logical pixel; zero for one keeps the picture's aspect
	// ratio; negative, infinite and NaN values count as zero. A picture
	// wider than the paragraph is scaled down to its width, and one
	// larger than MaxInlineImageSide on either side is scaled down to
	// fit, keeping the aspect ratio.
	Width, Height float64
	// Descent is how far the picture reaches below the baseline, in
	// logical pixels (text.Inline.Descent), clamped to [-h, h] for the
	// shown height h. Zero sets its bottom on the baseline, as browsers
	// set images.
	Descent float64
}

// shown reports whether the span is laid out as a picture.
func (s *Span) shown() bool { return s.Image != nil && s.Image.Image != nil }

// MaxInlineImageSide is the largest width or height, in logical
// pixels, an InlineImage is shown at; a larger one is scaled down to
// fit, keeping its aspect ratio, so an absurd size or a decoded picture
// of extreme shape cannot make a paragraph (or an exported PDF)
// millions of pixels tall.
const MaxInlineImageSide = 8192

// imageSize returns the size picture im is shown at in a paragraph
// maxW wide (0 for no limit).
func imageSize(im *InlineImage, maxW float64) (w, h float64) {
	b := im.Image.Bounds()
	nw, nh := float64(b.Dx()), float64(b.Dy())
	ok := func(v float64) bool { return v > 0 && !math.IsInf(v, 1) }
	switch {
	case ok(im.Width) && ok(im.Height):
		w, h = im.Width, im.Height
	case ok(im.Width):
		w = min(im.Width, MaxInlineImageSide) // so the ratio cannot overflow
		if nw > 0 {
			h = w * (nh / nw)
		}
	case ok(im.Height):
		h = min(im.Height, MaxInlineImageSide)
		if nh > 0 {
			w = h * (nw / nh)
		}
	default:
		w, h = nw, nh
	}
	if math.IsInf(w, 0) || math.IsInf(h, 0) {
		w, h = nw, nh // overflowed: the picture's own size
	}
	limW := float64(MaxInlineImageSide)
	if maxW > 0 {
		limW = min(limW, maxW)
	}
	if w > limW {
		h, w = h*(limW/w), limW
	}
	if h > MaxInlineImageSide {
		w, h = w*(MaxInlineImageSide/h), MaxInlineImageSide
	}
	return w, h
}

// Plain, B, I and Code return spans in the regular, bold, italic and
// monospace styles, for building RichText content:
//
//	widget.NewRichText(widget.Plain("Press "), widget.Code("Ctrl+S"), widget.Plain(" to save."))
func Plain(s string) Span { return Span{Text: s} }

// B returns a bold span.
func B(s string) Span { return Span{Text: s, Style: Bold} }

// I returns an italic span.
func I(s string) Span { return Span{Text: s, Style: Italic} }

// Code returns a monospace span on a faint background.
func Code(s string) Span { return Span{Text: s, Style: Mono, Background: gfx.RGBA(128, 128, 128, 40)} }

// Link returns a link span; target is passed to RichText.OnLink.
func Link(s string, target any) Span { return Span{Text: s, Link: target} }

// RichText is a wrapped paragraph of spans in several styles: bold,
// italic, code, sizes, colours and links. With Selectable set, the text
// can be selected with the pointer (double click for a word, triple for
// everything) and copied with Ctrl+C.
type RichText struct {
	Base
	// OnLink is called with a link span's Link when it is clicked, or
	// activated with Enter while focused and the link is selected.
	OnLink func(target any)
	// Align aligns the lines.
	Align text.Align
	// LineSpacing scales the distance between lines; 0 means 1.
	LineSpacing float64
	// Selectable lets the user select and copy the text.
	Selectable bool
	// HeadingLevel, when 1 to 6, tells screen readers the paragraph is a
	// heading of that level.
	HeadingLevel int

	spans  []Span
	pics   []*gfx.Surface // the shown pictures, by span, converted when first drawn
	lay    *text.RichLayout
	layW   float64
	hover  int // span under the pointer, or -1
	anchor int // selection, in bytes of the laid-out text
	caret  int
	press  int // span pressed, for link clicks
	drag   bool

	onAttach func()   // DocView: runs when the paragraph joins a Root's tree
	marks    [][2]int // a FindBar's matches in Text, filled with Theme.Highlight
	// page, if set, is the background the paragraph is drawn on.
	page func(*Theme) gfx.Color
}

// attachHook runs onAttach; see attach.
func (t *RichText) attachHook() {
	if t.onAttach != nil {
		t.onAttach()
	}
}

// NewRichText returns a paragraph of spans.
func NewRichText(spans ...Span) *RichText {
	return &RichText{spans: spans, hover: -1, press: -1}
}

// Spans returns the spans.
func (t *RichText) Spans() []Span { return t.spans }

// SetSpans replaces the content and clears the selection.
func (t *RichText) SetSpans(spans ...Span) {
	t.spans = spans
	t.lay, t.pics = nil, nil
	t.anchor, t.caret, t.hover = 0, 0, -1
	t.marks = nil
	t.Relayout()
}

// Text returns the plain text of all spans, the text that Selection
// and Select count in. A span showing a picture (Span.Image) counts as
// U+FFFC, text.ObjectReplacement; one whose picture is not there yet
// counts as its Text.
func (t *RichText) Text() string {
	var b strings.Builder
	for i := range t.spans {
		if s := &t.spans[i]; s.shown() {
			b.WriteString(text.ObjectReplacement)
		} else {
			b.WriteString(s.Text)
		}
	}
	return b.String()
}

// altText returns bytes [a, b) of Text with each picture replaced by
// its alternative text: what is copied and read aloud.
func (t *RichText) altText(a, b int) string {
	var out strings.Builder
	pos := 0
	for i := range t.spans {
		s := &t.spans[i]
		st := s.Text
		if s.shown() {
			st = text.ObjectReplacement
		}
		lo, hi := max(a, pos), min(b, pos+len(st))
		if lo < hi {
			if s.shown() {
				out.WriteString(s.Text) // the whole picture is one character
			} else {
				out.WriteString(st[lo-pos : hi-pos])
			}
		}
		pos += len(st)
	}
	return out.String()
}

// Selection returns the selected byte range of Text; start == end when
// nothing is selected.
func (t *RichText) Selection() (start, end int) {
	return min(t.anchor, t.caret), max(t.anchor, t.caret)
}

// Select selects bytes [start, end) of Text.
func (t *RichText) Select(start, end int) {
	n := len(t.Text())
	t.anchor, t.caret = clampInt(start, 0, n), clampInt(end, 0, n)
	t.Invalidate()
}

// SelectedText returns the selected text, with the alternative text
// of each selected picture in its place.
func (t *RichText) SelectedText() string {
	a, b := t.Selection()
	return t.altText(a, b)
}

func clampInt(v, lo, hi int) int { return max(lo, min(v, hi)) }

// ThemeChanged drops the layout.
func (t *RichText) ThemeChanged() { t.lay = nil }

// face returns the theme face for a span.
func spanFace(th *Theme, s *Span) *text.Face {
	size := s.Size
	if s.Scale != 0 {
		size = th.FontSize * s.Scale
	}
	return th.Face(s.Style, size)
}

func (t *RichText) layoutFor(w float64) *text.RichLayout {
	if t.lay != nil && t.layW == w {
		return t.lay
	}
	th := t.Theme()
	ts := make([]text.Span, len(t.spans))
	for i := range t.spans {
		s := &t.spans[i]
		st := text.Style{Face: spanFace(th, s), Color: s.Color, Background: s.Background,
			Underline: s.Underline, Strikethrough: s.Strikethrough, Position: s.Position, Data: s.Link}
		if st.Color.A == 0 {
			switch {
			case s.Link != nil:
				bg := th.pageColor()
				if t.page != nil {
					bg = t.page(th)
				}
				st.Color = th.linkColor(over(s.Background, bg))
			case s.Muted || s.Image != nil:
				st.Color = th.TextMuted
			}
		}
		if s.Link != nil {
			st.Underline = true
		}
		if s.shown() {
			iw, ih := imageSize(s.Image, w)
			st.Inline = &text.Inline{Width: iw, Height: ih, Descent: s.Image.Descent}
		}
		ts[i] = text.Span{Text: s.Text, Style: st}
	}
	if len(ts) == 0 {
		ts = []text.Span{{Style: text.Style{Face: th.Body()}}}
	}
	t.lay = text.LayoutRich(ts, text.Options{MaxWidth: w, Align: t.Align, LineSpacing: t.LineSpacing})
	t.layW = w
	return t.lay
}

// Measure returns the size the RichText wants within c (Widget).
func (t *RichText) Measure(c Constraints) Size {
	w := c.MaxW
	if math.IsInf(w, 1) || w <= 0 {
		w = 0
	}
	l := t.layoutFor(w)
	// The widest line, not l.Width, which is the full width for
	// centred and right-aligned text.
	var lw float64
	for _, ln := range l.Lines {
		lw = max(lw, ln.Width)
	}
	return c.Clamp(Size{math.Ceil(lw), math.Ceil(l.Height)})
}

// Arrange places the RichText's children in its bounds (Widget).
func (t *RichText) Arrange() { t.layoutFor(t.rect.W) }

// Paint draws the RichText (Widget).
func (t *RichText) Paint(p *Painter) {
	th := p.Theme
	l := t.layoutFor(t.rect.W)
	f := textFills{hl: matchBackground(th), marks: t.marks}
	if len(t.marks) > 0 {
		carets := caretCache{}
		var rects []gfx.Rect
		for _, m := range t.marks {
			rects = appendTextRects(rects[:0], l, m[0], m[1], carets)
			for _, r := range rects {
				p.Fill(r, f.hl)
			}
		}
	}
	f.a, f.b = t.Selection()
	if f.a < f.b {
		f.sel = th.Selection
		if !t.focused {
			f.sel = Mix(th.Selection, th.Window, 0.4)
		}
		fillTextRange(p, l, f.a, f.b, f.sel)
	}
	color := th.Text
	if t.Disabled() {
		color = th.TextDisabled
	}
	if len(t.marks) > 0 || f.a < f.b {
		f.page = th.pageColor()
		if t.page != nil {
			f.page = t.page(th)
		}
		own := func(k int) bool { return k < len(t.spans) && t.spans[k].Color.A == 0 }
		th.drawFilledRich(p, l, 0, 0, color, f, own)
	} else {
		p.Text.DrawRich(p.Canvas, l, 0, 0, color)
	}
	t.paintPictures(p, l)
}

// fillTextRange fills behind bytes [a, b) of l's text.
func fillTextRange(p *Painter, l *text.RichLayout, a, b int, c gfx.Color) {
	for _, r := range appendTextRects(nil, l, a, b, nil) {
		p.Fill(r, c)
	}
}

// caretCache holds the LineCarets of a layout's lines, by line, for
// callers that ask for many ranges of one layout.
type caretCache map[int][]float64

// appendTextRects appends to out the boxes of bytes [a, b) of l's text:
// a piece per cluster, as right-to-left runs make a range several
// pieces, with pieces that meet joined. carets may be nil.
func appendTextRects(out []gfx.Rect, l *text.RichLayout, a, b int, carets caretCache) []gfx.Rect {
	for k := sort.Search(len(l.Lines), func(k int) bool { return l.Lines[k].End > a }); k < len(l.Lines); k++ {
		ln := &l.Lines[k]
		if ln.Start >= b {
			break
		}
		lo, hi := max(a, ln.Start), min(b, ln.End)
		if lo >= hi {
			continue
		}
		xs := carets[k]
		if xs == nil {
			xs = l.LineCarets(k)
			if carets != nil {
				carets[k] = xs
			}
		}
		top, bot := ln.Y-ln.Ascent, ln.Y+ln.Descent
		first := len(out)
		prev := math.NaN()
		for i := lo; i <= min(hi, ln.Start+len(xs)-1); i++ {
			x := xs[i-ln.Start]
			if math.IsNaN(x) {
				continue
			}
			if !math.IsNaN(prev) && i > lo {
				r := gfx.Rect{X: min(prev, x), Y: top, W: math.Abs(x - prev), H: bot - top}
				// Right-to-left text goes on at the left of the last piece.
				switch n := len(out); {
				case n > first && math.Abs(out[n-1].X+out[n-1].W-r.X) < 1.0/64:
					out[n-1].W = r.X + r.W - out[n-1].X
				case n > first && math.Abs(r.X+r.W-out[n-1].X) < 1.0/64:
					out[n-1].W += out[n-1].X - r.X
					out[n-1].X = r.X
				default:
					out = append(out, r)
				}
			}
			prev = x
		}
	}
	return out
}

// paintPictures draws the shown pictures in their boxes, tinted with
// the selection colour where selected.
func (t *RichText) paintPictures(p *Painter, l *text.RichLayout) {
	a, b := t.Selection()
	for k := range t.spans {
		s := &t.spans[k]
		if !s.shown() {
			continue
		}
		box, ok := l.InlineRect(k)
		if !ok || box.Empty() {
			continue
		}
		if len(t.pics) != len(t.spans) {
			t.pics = make([]*gfx.Surface, len(t.spans))
		}
		if t.pics[k] == nil {
			if sf, ok := s.Image.Image.(*gfx.Surface); ok {
				t.pics[k] = sf
			} else {
				t.pics[k] = gfx.FromImage(s.Image.Image)
			}
		}
		p.Canvas.DrawImage(t.pics[k], box)
		if i := l.SpanStart(k); a <= i && i < b {
			sel := p.Theme.Selection
			p.Fill(box, gfx.RGBA(sel.R, sel.G, sel.B, 128))
		}
	}
}

// Cursor is a hand over links and the text cursor over selectable text.
func (t *RichText) Cursor() window.Cursor {
	if t.hover >= 0 && t.hover < len(t.spans) && t.spans[t.hover].Link != nil {
		return window.CursorPointer
	}
	if t.Selectable {
		return window.CursorText
	}
	return window.CursorDefault
}

func (t *RichText) setHover(k int) {
	if k == t.hover {
		return
	}
	t.hover = k
	if r := t.Root(); r != nil {
		r.CursorChanged()
	}
}

func (t *RichText) spanAt(p gfx.Point) int {
	if t.lay == nil {
		return -1
	}
	return t.lay.SpanAt(p.X, p.Y)
}

// Event handles an input event for the RichText and reports whether it used it (Widget).
func (t *RichText) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerMove, PointerEnter:
			t.setHover(t.spanAt(e.Pos))
			if t.drag && t.lay != nil {
				t.caret = t.lay.Index(e.Pos.X, e.Pos.Y)
				t.Invalidate()
				return true
			}
		case PointerLeave:
			t.setHover(-1)
		case PointerDown:
			if e.Button != window.ButtonLeft {
				return false
			}
			t.press = t.spanAt(e.Pos)
			if !t.Selectable || t.lay == nil {
				return t.press >= 0 && t.spans[t.press].Link != nil
			}
			i := t.lay.Index(e.Pos.X, e.Pos.Y)
			switch {
			case e.Clicks == 2:
				if k, _, ok := t.lay.ClusterAt(e.Pos.X, e.Pos.Y); ok {
					t.anchor, t.caret = words.At(t.lay.Text, k)
				} else {
					t.anchor, t.caret = words.Around(t.lay.Text, lineLast(t.lay, t.lay.Text, i, e.Pos.Y))
				}
			case e.Clicks >= 3:
				t.anchor, t.caret = 0, len(t.lay.Text)
			case e.Mods.Has(window.ModShift):
				t.caret = i
			default:
				t.anchor, t.caret = i, i
				t.drag = true
			}
			t.Invalidate()
			return true
		case PointerCancel:
			// The capture ended without a release: no click, no more
			// selecting (#201, #202).
			t.drag, t.press = false, -1
		case PointerUp:
			t.drag = false
			k := t.spanAt(e.Pos)
			a, b := t.Selection()
			if k >= 0 && k == t.press && t.spans[k].Link != nil && a == b && t.OnLink != nil {
				t.OnLink(t.spans[k].Link)
			}
			if t.Selectable && a < b {
				if r := t.Root(); r != nil {
					r.SetPrimarySelection(t.SelectedText())
				}
			}
			t.press = -1
			return true
		}
	case *KeyEvent:
		if !e.Pressed || !t.Selectable {
			return false
		}
		if e.Mods.Has(ModCommand) {
			switch e.Key {
			case window.KeyA:
				t.Select(0, len(t.Text()))
				return true
			case window.KeyC:
				t.copySelection()
				return true
			}
		}
		if e.Key == window.KeyEnter || e.Key == window.KeyKPEnter {
			if t.lay != nil && t.OnLink != nil {
				a, b := t.Selection()
				if k := t.lay.SpanOf(a); a < b && k >= 0 && t.spans[k].Link != nil {
					t.OnLink(t.spans[k].Link)
					return true
				}
			}
		}
	}
	return false
}

// Access describes the paragraph as a label holding its text, with its
// links as link nodes and its pictures as image nodes named by their
// alternative text (pictures with none are decorative and left out;
// a linked picture is a link node). In the label's text each picture
// reads as its alternative text.
func (t *RichText) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleLabel
	c.Node.Name = joinSpans(t.spans)
	if t.HeadingLevel > 0 {
		c.Node.Role, c.Node.Level = a11y.RoleHeading, t.HeadingLevel
	}
	if t.lay == nil {
		return
	}
	for k, s := range t.spans {
		if s.Link == nil {
			if box, ok := t.lay.InlineRect(k); ok && s.shown() && strings.TrimSpace(s.Text) != "" {
				n := c.Virtual(k, box)
				n.Role = a11y.RoleImage
				n.Name = s.Text
			}
			continue
		}
		// The link's box: the union of its runs.
		var box gfx.Rect
		for _, ln := range t.lay.Lines {
			for _, r := range ln.Runs {
				if r.Span == k {
					rr := gfx.Rect{X: ln.X + r.X, Y: ln.Y - ln.Ascent, W: r.Advance, H: ln.Ascent + ln.Descent}
					if box.Empty() {
						box = rr
					} else {
						box = union(box, rr)
					}
				}
			}
		}
		n := c.Virtual(k, box)
		n.Role = a11y.RoleLink
		n.Name = s.Text
		if s.shown() && strings.TrimSpace(s.Text) == "" {
			n.Name = linkName(s.Link)
		}
		n.Actions = []a11y.Action{a11y.Click}
	}
}

// AccessRequest follows a link.
func (t *RichText) AccessRequest(key int, r a11y.Request) bool {
	if key < 0 || key >= len(t.spans) || t.spans[key].Link == nil || r.Kind != a11y.DoAction || r.Action != a11y.Click {
		return false
	}
	if t.OnLink != nil {
		t.OnLink(t.spans[key].Link)
	}
	return true
}

// TextLink is a link in a RichText: where it is drawn and its target.
type TextLink struct {
	Rect   gfx.Rect // in the widget's coordinates; one per line it covers
	Target any
}

// Links returns the areas of the text's links, as laid out at the
// widget's width: for exporting them (as PDF link annotations, say) or
// for drawing custom hover effects.
func (t *RichText) Links() []TextLink {
	if t.Theme() == nil {
		return nil
	}
	l := t.layoutFor(t.rect.W)
	var out []TextLink
	last := -1 // span of out's last entry
	for _, ln := range l.Lines {
		for _, run := range ln.Runs {
			if run.Span < 0 || run.Span >= len(t.spans) || t.spans[run.Span].Link == nil {
				continue
			}
			r := gfx.Rect{X: ln.X + run.X, Y: ln.Y - ln.Ascent, W: run.Advance, H: ln.Ascent + ln.Descent}
			target := t.spans[run.Span].Link
			if n := len(out); n > 0 && last == run.Span && out[n-1].Rect.Y == r.Y &&
				math.Abs(out[n-1].Rect.X+out[n-1].Rect.W-r.X) < 0.5 {
				out[n-1].Rect.W += r.W
				continue
			}
			out = append(out, TextLink{Rect: r, Target: target})
			last = run.Span
		}
	}
	return out
}

// LineBreaks returns the heights, in the widget's coordinates, between
// its lines of text: where it can be split across pages.
func (t *RichText) LineBreaks() []float64 {
	if t.Theme() == nil {
		return nil
	}
	l := t.layoutFor(t.rect.W)
	var out []float64
	for k := 1; k < len(l.Lines); k++ {
		out = append(out, l.Lines[k-1].Y+l.Lines[k-1].Descent)
	}
	return out
}
