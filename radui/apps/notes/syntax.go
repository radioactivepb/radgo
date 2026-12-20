package main

import (
	"errors"
	"strings"

	"git.radon.win/radon/radlib-go/v2/text/highlight"
	"git.radon.win/radon/radlib-go/v2/text/highlight/grammars"
	"git.radon.win/radon/radlib-go/v2/text/highlight/themes"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/syntax"
)

// highlighting holds the grammar and themes for the editor and the
// preview's code blocks: radlib-go's bundled ones.
type highlighting struct {
	markdown    *highlight.Grammar
	light, dark *highlight.Theme
	editor      *syntax.Highlighter
}

func loadHighlighting() (*highlighting, error) {
	g := grammars.Grammar("markdown")
	if g == nil {
		return nil, errors.New("no Markdown grammar")
	}
	return &highlighting{markdown: g, light: themes.LightPlus(), dark: themes.DarkPlus()}, nil
}

// theme returns the syntax theme for a UI theme.
func (h *highlighting) theme(t *widget.Theme) *highlight.Theme {
	if t != nil && t.Scheme == widget.Dark {
		return h.dark
	}
	return h.light
}

// styling is what applyStyling last set up.
type styling struct {
	highlight, spell bool
	theme            *highlight.Theme
}

// applyStyling sets the editor's stylers (Markdown colours, spelling
// marks) and the preview's code colours to match the settings and the
// UI theme t.
func (a *App) applyStyling(t *widget.Theme) {
	h := a.syntax
	want := styling{
		highlight: a.set.Highlight && h != nil,
		spell:     a.set.SpellCheck && a.spell != nil,
	}
	if h != nil {
		want.theme = h.theme(t)
	}
	if want == a.styled {
		return
	}
	was := a.styled
	a.styled = want

	var list []widget.TextStyler
	// The spell checker asks the highlighter where code and links are,
	// so it runs (without colours) when only spelling is on.
	if h != nil && (want.highlight || want.spell) {
		if h.editor == nil {
			h.editor = syntax.New(h.markdown, want.theme)
		} else {
			h.editor.SetTheme(want.theme)
		}
		h.editor.Style = editorStyle
		if !want.highlight {
			h.editor.Style = noStyle
		}
		list = append(list, h.editor)
	}
	if want.spell {
		list = append(list, a.spell.check)
	}
	switch len(list) {
	case 0:
		a.editor.SetStyler(nil)
	case 1:
		a.editor.SetStyler(list[0])
	default:
		a.editor.SetStyler(widget.CombineStylers(list...))
	}

	if want.highlight != was.highlight || want.highlight && want.theme != was.theme {
		a.preview.Highlight = nil
		if want.highlight {
			a.preview.Highlight = syntax.CodeBlocks(nil, want.theme)
		}
		a.preview.Rebuild()
	}
}

// noStyle drops the colours, keeping the highlighter for its scopes.
func noStyle(_ int, run widget.TextStyle, _ []string) widget.TextStyle {
	return widget.TextStyle{Start: run.Start, End: run.End}
}

// editorStyle keeps the editor calm: headings bold, no backgrounds, and
// the body text size throughout.
func editorStyle(_ int, run widget.TextStyle, scopes []string) widget.TextStyle {
	run.Background = gfx.Color{}
	for _, s := range scopes {
		if strings.HasPrefix(s, "markup.heading") {
			run.Bold = true
		}
	}
	return run
}
