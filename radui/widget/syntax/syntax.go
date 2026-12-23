// Package syntax colours text in radui widgets with TextMate grammars
// and VS Code colour themes, using radlib-go's text/highlight: the same
// grammars and themes VS Code, Sublime Text and GitHub use, so any
// language with a grammar can be highlighted.
//
// Highlighter is a widget.TextStyler for TextArea and CodeEditor: it
// keeps a text/buffer copy of the text and a text/highlight Highlighter
// over it, so an edit re-tokenizes only the lines it affects. It is also
// a widget.LazyStyler, so a CodeEditor tokenizes only up to the lines in
// view, catching up between frames. The copy is its own, not the
// editor's buffer, so the text is held in memory twice.
//
// # Quick start
//
// Grammars for common languages come with radlib-go's
// text/highlight/grammars, and VS Code's and other themes with
// text/highlight/themes. Highlight a TextArea as Markdown:
//
//	g := grammars.ForFile("notes.md", "")
//	editor.SetStyler(syntax.New(g, themes.ForMode(dark)))
//
// CodeBlocks returns a DocView.Highlight function, for colouring the
// code blocks of a Markdown preview by their language.
//
// Highlighting runs on the UI goroutine as the TextArea lays lines out;
// grammars are regular-expression based, so very large code blocks are
// slow to colour (see PLAN.md reviewer notes). It colours text; it does
// not parse code or check it.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package syntax

import (
	"image/color"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/text/highlight"
	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// Highlighter colours a TextArea's or CodeEditor's text with a grammar
// and a theme. It implements widget.TextStyler and widget.LazyStyler;
// give it to TextArea.SetStyler or CodeEditor.SetStyler. Use one
// Highlighter per editor, from the UI goroutine (it is not safe for
// concurrent use). Make one with New; the zero Highlighter is not
// usable.
type Highlighter struct {
	grammar *highlight.Grammar
	theme   *highlight.Theme
	buf     *buffer.Buffer
	hl      *highlight.Highlighter
	plain   highlight.Style // the theme's default: left to the TextArea
	// Style, if set, adjusts or replaces the style of each run, after the
	// theme: return the TextStyle to use. Use it to add search matches,
	// drop backgrounds or tone colours down.
	Style func(line int, run widget.TextStyle, scopes []string) widget.TextStyle
}

// New returns a highlighter for text in grammar g, coloured by theme.
// Neither may be nil.
func New(g *highlight.Grammar, theme *highlight.Theme) *Highlighter {
	h := &Highlighter{grammar: g, buf: buffer.NewString("")}
	h.hl = highlight.NewHighlighter(g, h.buf)
	h.SetTheme(theme)
	return h
}

// SetTheme changes the colours; call TextArea.Restyle afterwards. The
// theme must not be nil.
func (h *Highlighter) SetTheme(theme *highlight.Theme) {
	h.theme = theme
	h.plain = theme.Default()
}

// Theme returns the colour theme.
func (h *Highlighter) Theme() *highlight.Theme { return h.theme }

// Grammar returns the grammar.
func (h *Highlighter) Grammar() *highlight.Grammar { return h.grammar }

// TextChanged keeps the highlighter's copy of the text in step; the
// TextArea calls it.
func (h *Highlighter) TextChanged(start, end int, text string) {
	h.buf.ReplaceString(start, end-start, text)
	h.buf.ClearHistory() // the TextArea keeps the undo history
}

// ResetText replaces the highlighter's copy of the text; SetStyler
// calls it (widget.TextResetter), so a Highlighter can be taken off a
// TextArea and put back.
func (h *Highlighter) ResetText(text string) {
	h.buf.ReplaceString(0, h.buf.Len(), text)
	h.buf.ClearHistory()
}

// StyledLines returns how many leading lines are tokenized and up to
// date (widget.LazyStyler).
func (h *Highlighter) StyledLines() int { return h.hl.ValidLines() }

// Advance tokenizes up to n more lines and reports whether every line
// is now up to date (widget.LazyStyler). A CodeEditor calls it between
// frames.
func (h *Highlighter) Advance(n int) bool { return h.hl.Advance(n) }

// StyleLine returns the theme's styles for line i; the TextArea calls
// it. The theme's default text and background colours are left to the
// TextArea's own, so plain text matches the rest of the UI.
func (h *Highlighter) StyleLine(i int, line string) []widget.TextStyle {
	toks := h.hl.Line(i)
	if len(toks) == 0 {
		return nil
	}
	var out []widget.TextStyle
	for k, sp := range h.theme.Spans(toks) {
		st := convert(sp.Style, h.plain)
		st.Start, st.End = sp.Start, sp.End
		if h.Style != nil {
			st = h.Style(i, st, scopesAt(toks, sp.Start, k))
		}
		if st != (widget.TextStyle{Start: st.Start, End: st.End}) {
			out = append(out, st)
		}
	}
	return out
}

// ScopesAt returns the grammar scopes at byte offset i of line `line`,
// outermost first (such as "text.html.markdown", "markup.inline.raw"),
// or nil past the text. Use it to treat parts of the text differently:
// a spell checker's Ignore hook can skip code and links.
func (h *Highlighter) ScopesAt(line, i int) []string {
	for _, t := range h.hl.Line(line) {
		if i >= t.Start && i < t.End {
			return t.Scopes
		}
	}
	return nil
}

// HasScope reports whether any scope at byte offset i of line `line`
// starts with one of prefixes, matching whole dotted parts:
// "markup.raw" matches "markup.raw.block.markdown" but not
// "markup.rawish".
func (h *Highlighter) HasScope(line, i int, prefixes ...string) bool {
	for _, s := range h.ScopesAt(line, i) {
		for _, p := range prefixes {
			if s == p || strings.HasPrefix(s, p) && s[len(p)] == '.' {
				return true
			}
		}
	}
	return false
}

// scopesAt returns the scopes of the token holding offset at.
func scopesAt(toks []highlight.Token, at, hint int) []string {
	for _, t := range toks {
		if at >= t.Start && at < t.End {
			return t.Scopes
		}
	}
	if hint < len(toks) {
		return toks[hint].Scopes
	}
	return nil
}

// convert maps a theme style to a TextStyle, leaving the theme's
// default colours out so the widget's own colours show there.
func convert(s highlight.Style, plain highlight.Style) widget.TextStyle {
	var st widget.TextStyle
	if s.Foreground != plain.Foreground && s.Foreground.A != 0 {
		st.Color = nrgba(s.Foreground)
	}
	if s.Background != plain.Background && s.Background.A != 0 {
		st.Background = nrgba(s.Background)
	}
	st.Bold = s.FontStyle&highlight.Bold != 0
	st.Italic = s.FontStyle&highlight.Italic != 0
	st.Underline = s.FontStyle&highlight.Underline != 0
	st.Strikethrough = s.FontStyle&highlight.Strikethrough != 0
	return st
}

func nrgba(c color.NRGBA) gfx.Color { return gfx.RGBA(c.R, c.G, c.B, c.A) }

// CodeBlocks returns a function for DocView.Highlight (and so
// MarkdownView) that colours code blocks by their language: the bundled
// grammars of text/highlight/grammars when reg is nil, else the
// grammars in reg, looked up by name or alias ("go", "py", "sh"), file
// extension or scope name suffix ("source.go"). Blocks in other
// languages stay plain.
func CodeBlocks(reg *highlight.Registry, theme *highlight.Theme) func(code, lang string) []widget.Span {
	plain := theme.Default()
	return func(code, lang string) []widget.Span {
		g := grammarFor(reg, lang)
		if g == nil {
			return nil
		}
		code = strings.TrimSuffix(code, "\n") // a block's last line break ends it
		var spans []widget.Span
		toks := g.Tokenize(code)
		for i, line := range strings.Split(code, "\n") {
			if i > 0 {
				spans = append(spans, widget.Span{Text: "\n"})
			}
			if i >= len(toks) {
				spans = append(spans, widget.Span{Text: line})
				continue
			}
			for _, sp := range theme.Spans(toks[i]) {
				st := convert(sp.Style, plain)
				spans = append(spans, widget.Span{Text: line[sp.Start:sp.End], Color: st.Color,
					Background: st.Background, Underline: st.Underline, Strikethrough: st.Strikethrough})
			}
		}
		return spans
	}
}

// grammarFor finds a grammar for a code block's language name.
func grammarFor(reg *highlight.Registry, lang string) *highlight.Grammar {
	lang = strings.ToLower(grammars.FenceLanguage(lang))
	if lang == "" {
		return nil
	}
	if reg == nil {
		return grammars.Grammar(lang)
	}
	if l, ok := grammars.Lookup(lang); ok {
		if g, err := reg.Grammar(l.Scope); err == nil {
			return g
		}
	}
	if g := reg.ForFile("x."+lang, ""); g != nil {
		return g
	}
	for _, prefix := range []string{"source.", "text.", "text.html."} {
		if g, err := reg.Grammar(prefix + lang); err == nil {
			return g
		}
	}
	return nil
}
