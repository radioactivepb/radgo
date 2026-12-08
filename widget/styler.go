package widget

import (
	"strconv"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/text"
)

// TextStyle is how a range of one line of a TextArea's text looks: the
// colours, weight and marks a TextStyler gives it.
type TextStyle struct {
	// Start and End are byte offsets into the line.
	Start, End int
	// Color is the text colour; zero keeps the theme's.
	Color gfx.Color
	// Background, if not transparent, fills behind the range.
	Background gfx.Color
	// Bold and Italic choose the face. Monospace editors ignore them,
	// so that columns stay aligned.
	Bold, Italic bool
	// Underline and Strikethrough draw lines in the text colour.
	Underline, Strikethrough bool
	// Wavy, if not transparent, draws a wavy underline in this colour,
	// as spelling and grammar checkers mark words.
	Wavy gfx.Color
}

// TextStyler styles the text of a TextArea a line at a time: syntax
// highlighting, spelling marks, search matches, or anything else that
// depends on the text. A line runs to a '\n' (not a wrapped line).
//
// The TextArea reports every change to the text through TextChanged,
// so a styler can keep its own copy (radlib-go's text/buffer and
// text/highlight do this well), and asks StyleLine for the lines it
// lays out. StyleLine should be quick: it is called for every line
// after each edit, and only the lines whose styles changed are laid out
// again. When styles change without an edit (a background spelling
// check finished, the theme changed), call TextArea.Restyle.
//
// Package widget/syntax is a TextStyler for TextMate grammars.
type TextStyler interface {
	// TextChanged reports that bytes [start, end) of the old text became
	// text. SetStyler reports the whole text as inserted at 0, and
	// SetText as replacing everything.
	TextChanged(start, end int, text string)
	// StyleLine returns the styles of line i, whose text is line: ranges
	// in order, not overlapping. Parts not covered look plain.
	StyleLine(i int, line string) []TextStyle
}

// SetStyler sets the styler that colours the text, or nil for plain
// text. It is told the current text at once.
func (a *TextArea) SetStyler(s TextStyler) {
	a.ed.styler = s
	if s != nil {
		s.TextChanged(0, 0, a.ed.text)
	}
	a.Restyle()
}

// Styler returns the styler set with SetStyler.
func (a *TextArea) Styler() TextStyler { return a.ed.styler }

// Restyle asks the styler for every line's styles again, after they
// changed without an edit.
func (a *TextArea) Restyle() {
	a.ed.layOK = false
	a.ed.pcache.m = nil
	a.Invalidate()
	a.sync(false)
}

// wavyMark is a wavy underline over bytes [start, end) of a paragraph.
type wavyMark struct {
	start, end int
	color      gfx.Color
}

// styleKey encodes styles for the paragraph cache.
func styleKey(para string, styles []TextStyle) string {
	b := make([]byte, 0, len(para)+1+len(styles)*24)
	b = append(b, para...)
	b = append(b, 0)
	for _, s := range styles {
		b = strconv.AppendInt(b, int64(s.Start), 36)
		b = append(b, ',')
		b = strconv.AppendInt(b, int64(s.End), 36)
		b = append(b, ',')
		for _, c := range []gfx.Color{s.Color, s.Background, s.Wavy} {
			b = append(b, c.R, c.G, c.B, c.A)
		}
		var f byte
		if s.Bold {
			f |= 1
		}
		if s.Italic {
			f |= 2
		}
		if s.Underline {
			f |= 4
		}
		if s.Strikethrough {
			f |= 8
		}
		b = append(b, f, ';')
	}
	return string(b)
}

// styledSpans turns a paragraph and its styles into rich text spans in
// faces from face (plain) and faceFor (bold, italic), and collects the
// wavy marks.
func styledSpans(para string, styles []TextStyle, face *text.Face, faceFor func(bold, italic bool) *text.Face) ([]text.Span, []wavyMark) {
	var spans []text.Span
	var marks []wavyMark
	at := 0
	plain := func(end int) {
		if end > at {
			spans = append(spans, text.Span{Text: para[at:end], Style: text.Style{Face: face}})
			at = end
		}
	}
	for _, s := range styles {
		st, en := max(s.Start, at), min(s.End, len(para))
		if st >= en {
			continue
		}
		plain(st)
		f := face
		if s.Bold || s.Italic {
			f = faceFor(s.Bold, s.Italic)
		}
		spans = append(spans, text.Span{Text: para[st:en], Style: text.Style{
			Face: f, Color: s.Color, Background: s.Background,
			Underline: s.Underline, Strikethrough: s.Strikethrough,
		}})
		if s.Wavy.A != 0 {
			marks = append(marks, wavyMark{st, en, s.Wavy})
		}
		at = en
	}
	plain(len(para))
	if len(spans) == 0 {
		spans = []text.Span{{Style: text.Style{Face: face}}}
	}
	return spans, marks
}

// drawWavy draws the wavy marks of paragraph p with the layout's top
// left at (x, y).
func (l *paraLayout) drawWavy(pt *Painter, x, y float64, p int) {
	b := l.paras[p]
	for _, m := range b.marks {
		for k, ln := range b.lay.Lines {
			s, e := max(m.start, ln.Start), min(m.end, b.lay.LineEnd(k))
			if s >= e {
				continue
			}
			x0, _, _ := b.lay.Caret(s)
			x1, _, _ := b.lay.Caret(e)
			if x1 < x0 {
				x0, x1 = x1, x0
			}
			base := y + b.y + ln.Y + 2
			var pts []gfx.Point
			const step = 2.0
			up := true
			for px := x + x0; px <= x+x1; px += step {
				dy := 1.0
				if up {
					dy = -1
				}
				pts = append(pts, gfx.Point{X: px, Y: base + dy})
				up = !up
			}
			if len(pts) > 1 {
				pt.Polyline(pts, 1, m.color)
			}
		}
	}
}
