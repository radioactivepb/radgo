package lspedit

import (
	"strings"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
)

// Bounds of an info box, in logical pixels.
const (
	infoMaxW = 520
	infoMaxH = 300
	infoPad  = 6
)

// infoBox frames a MarkdownView for ShowInfo, with a bounded size.
type infoBox struct {
	widget.Base
	view *widget.MarkdownView
}

func newInfo(src string) *infoBox {
	if len(src) > maxInfoText {
		src = src[:maxInfoText] + "…"
	}
	b := &infoBox{view: widget.NewMarkdownView(src)}
	b.SetChildren(b.view)
	return b
}

// Measure is the text's size, padded, within the bounds.
func (b *infoBox) Measure(cs widget.Constraints) widget.Size {
	in := cs
	in.MaxW = min(cs.MaxW, infoMaxW) - 2*infoPad
	in.MaxH = min(cs.MaxH, infoMaxH) - 2*infoPad
	in.MinW, in.MinH = 0, 0
	s := widget.MeasureChild(b.view, in)
	return widget.Size{W: s.W + 2*infoPad, H: s.H + 2*infoPad}
}

// Arrange places the text inside the padding.
func (b *infoBox) Arrange() {
	r := b.Bounds()
	r.X, r.Y, r.W, r.H = r.X+infoPad, r.Y+infoPad, max(0, r.W-2*infoPad), max(0, r.H-2*infoPad)
	b.view.WidgetBase().SetRect(r)
}

// Paint draws the frame.
func (b *infoBox) Paint(p *widget.Painter) {
	r := b.Bounds()
	p.FillRound(r, 4, p.Theme.Surface)
	p.StrokeRound(r, 4, 1, p.Theme.BorderStrong)
}

// escape makes s literal text in Markdown.
func escape(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if strings.ContainsRune("\\`*_{}[]()#+-.!<>|~", r) {
			sb.WriteByte('\\')
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// markupMarkdown turns hover or documentation text into Markdown.
func markupMarkdown(m lsp.MarkupContent) string {
	if m.Kind == "markdown" {
		return m.Value
	}
	return escape(m.Value)
}

// diagnosticMarkdown is one diagnostic for the hover box.
func diagnosticMarkdown(d lsp.Diagnostic) string {
	var what string
	switch d.Severity {
	case lsp.SeverityError:
		what = "Error"
	case lsp.SeverityWarning:
		what = "Warning"
	case lsp.SeverityHint:
		what = "Hint"
	default:
		what = "Note"
	}
	s := "**" + what + ":** " + escape(d.Message)
	if d.Source != "" {
		s += " (" + escape(d.Source) + ")"
	}
	return s
}

// signatureMarkdown shows the active signature with its active
// parameter in bold, and its documentation.
func signatureMarkdown(h *lsp.SignatureHelp) string {
	sig := h.Signatures[h.ActiveSignature]
	active := h.ActiveParameter
	if sig.ActiveParameter >= 0 {
		active = sig.ActiveParameter
	}
	label := escape(sig.Label)
	if active >= 0 && active < len(sig.Parameters) {
		p := sig.Parameters[active]
		if p.Start < p.End && p.End <= len(sig.Label) {
			label = escape(sig.Label[:p.Start]) + "**" + escape(sig.Label[p.Start:p.End]) + "**" + escape(sig.Label[p.End:])
		}
		if p.Documentation != nil && p.Documentation.Value != "" {
			label += "\n\n" + markupMarkdown(*p.Documentation)
		}
	}
	if sig.Documentation != nil && sig.Documentation.Value != "" {
		label += "\n\n" + markupMarkdown(*sig.Documentation)
	}
	return label
}
