package main

import (
	"errors"
	"strings"

	"git.radon.win/radon/radlib-go/text/highlight"
	"git.radon.win/radon/radlib-go/text/highlight/grammars"
	"git.radon.win/radon/radlib-go/text/highlight/themes"
	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/widget"
	"git.radon.win/radon/radui-go/widget/syntax"
)

// highlighting holds the grammar and themes for the editor and the
// preview's code blocks: radlib-go's bundled ones.
type highlighting struct {
	markdown    *highlight.Grammar
	light, dark *highlight.Theme
	editor      *syntax.Highlighter
	on          bool             // highlighting applied
	applied     *highlight.Theme // the theme applied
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

// apply colours the editor's Markdown and the preview's code blocks in
// the theme that suits t.
func (a *App) applyHighlighting(t *widget.Theme) {
	h := a.syntax
	if h == nil {
		return
	}
	th := h.theme(t)
	on := a.set.Highlight
	if on == h.on && th == h.applied {
		return
	}
	h.on, h.applied = on, th
	switch {
	case !on:
		a.editor.SetStyler(nil)
		a.preview.Highlight = nil
	case h.editor == nil:
		h.editor = syntax.New(h.markdown, th)
		h.editor.Style = editorStyle
		a.editor.SetStyler(h.editor)
	case a.editor.Styler() == nil:
		h.editor.SetTheme(th)
		a.editor.SetStyler(h.editor)
	default:
		h.editor.SetTheme(th)
		a.editor.Restyle()
	}
	if on {
		a.preview.Highlight = syntax.CodeBlocks(nil, th)
	}
	a.preview.Rebuild()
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
