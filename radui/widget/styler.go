package widget

import (
	"sort"
	"strconv"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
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
	// text. SetStyler reports the whole text as inserted at 0 (or calls
	// ResetText, see TextResetter), and SetText as replacing everything.
	TextChanged(start, end int, text string)
	// StyleLine returns the styles of line i, whose text is line: ranges
	// in order, not overlapping. Parts not covered look plain.
	StyleLine(i int, line string) []TextStyle
}

// A TextResetter is a TextStyler that keeps its own copy of the text.
// SetStyler calls ResetText with the whole text instead of
// TextChanged(0, 0, text), so a styler that was used before (taken off
// a TextArea and put back, or moved to another) starts from the right
// text rather than adding the text to what it held.
type TextResetter interface {
	TextStyler
	// ResetText makes text the whole text, in place of any the styler
	// held.
	ResetText(text string)
}

// resetText tells s that its text is now text.
func resetText(s TextStyler, text string) {
	if r, ok := s.(TextResetter); ok {
		r.ResetText(text)
	} else {
		s.TextChanged(0, 0, text)
	}
}

// SetStyler sets the styler that colours the text, or nil for plain
// text. It is told the current text at once: with ResetText if it is a
// TextResetter, else as inserted at 0.
func (a *TextArea) SetStyler(s TextStyler) {
	a.ed.styler = s
	if s != nil {
		resetText(s, a.ed.text)
	}
	a.Restyle()
}

// Styler returns the styler set with SetStyler.
func (a *TextArea) Styler() TextStyler { return a.ed.styler }

// Restyle asks the styler for every line's styles again, after they
// changed without an edit.
func (a *TextArea) Restyle() {
	a.ed.rev++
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

// paraKey is the key of a paragraph laid out with styles in the
// layout caches, which hold plain and styled paragraphs together. Keys
// never collide: a plain paragraph is its own key unless it starts with
// NUL, every other key starts with NUL and a kind byte, and a styled
// key gives the paragraph's length before it, so the styles after it
// cannot be read as part of it.
func paraKey(para string, styles []TextStyle) string {
	if len(styles) > 0 {
		return styleKey(para, styles)
	}
	if para != "" && para[0] == 0 {
		return "\x00p" + para
	}
	return para
}

// styleKey encodes a paragraph and its styles; see paraKey.
func styleKey(para string, styles []TextStyle) string {
	b := make([]byte, 0, len(para)+16+len(styles)*24)
	b = append(b, 0, 's')
	b = strconv.AppendInt(b, int64(len(para)), 10)
	b = append(b, ':')
	b = append(b, para...)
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
			base := y + b.y + ln.Y + 2
			for _, sp := range lineSpans(&b.lay.Lines[k], s, e, func(i int) float64 { x, _, _ := b.lay.Caret(i); return x }) {
				var pts []gfx.Point
				const step = 2.0
				up := true
				for px := x + sp.lo; px <= x+sp.hi; px += step {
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
}

// CombineStylers returns a TextStyler that applies several in order:
// each hears every edit, and their styles are layered, later ones over
// earlier ones (a colour or background that a later styler sets wins;
// bold, italic, lines and wavy marks add up). Use it to put spelling
// marks over syntax highlighting.
func CombineStylers(stylers ...TextStyler) TextStyler {
	var keep []TextStyler
	for _, s := range stylers {
		if s != nil {
			keep = append(keep, s)
		}
	}
	return combined(keep)
}

type combined []TextStyler

// TextChanged forwards the edit to every styler.
func (c combined) TextChanged(start, end int, text string) {
	for _, s := range c {
		s.TextChanged(start, end, text)
	}
}

// ResetText forwards the new text to every styler.
func (c combined) ResetText(text string) {
	for _, s := range c {
		resetText(s, text)
	}
}

// StyleLine returns the styles of all stylers for the line, layered in order.
func (c combined) StyleLine(i int, line string) []TextStyle {
	var layers [][]TextStyle
	for _, s := range c {
		if st := s.StyleLine(i, line); len(st) > 0 {
			layers = append(layers, st)
		}
	}
	return layerStyles(line, layers)
}

// layerStyles merges layers of styles for line, later layers over
// earlier ones, as CombineStylers does.
func layerStyles(line string, layers [][]TextStyle) []TextStyle {
	switch len(layers) {
	case 0:
		return nil
	case 1:
		return layers[0]
	}
	// Cut the line at every range edge and merge what covers each piece.
	cuts := []int{0, len(line)}
	for _, l := range layers {
		for _, s := range l {
			cuts = append(cuts, max(0, min(s.Start, len(line))), max(0, min(s.End, len(line))))
		}
	}
	sort.Ints(cuts)
	var out []TextStyle
	pos := make([]int, len(layers))
	for k := 0; k+1 < len(cuts); k++ {
		a, b := cuts[k], cuts[k+1]
		if a >= b {
			continue
		}
		var m TextStyle
		any := false
		for li, l := range layers {
			for pos[li] < len(l) && l[pos[li]].End <= a {
				pos[li]++
			}
			if pos[li] < len(l) && l[pos[li]].Start <= a {
				s := l[pos[li]]
				any = true
				if s.Color.A != 0 {
					m.Color = s.Color
				}
				if s.Background.A != 0 {
					m.Background = s.Background
				}
				if s.Wavy.A != 0 {
					m.Wavy = s.Wavy
				}
				m.Bold = m.Bold || s.Bold
				m.Italic = m.Italic || s.Italic
				m.Underline = m.Underline || s.Underline
				m.Strikethrough = m.Strikethrough || s.Strikethrough
			}
		}
		if !any {
			continue
		}
		m.Start, m.End = a, b
		// Join with the previous piece when it looks the same.
		if n := len(out); n > 0 && out[n-1].End == a {
			p := out[n-1]
			p.Start, p.End = m.Start, m.End
			if p == m {
				out[n-1].End = b
				continue
			}
		}
		out = append(out, m)
	}
	return out
}
