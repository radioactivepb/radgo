package widget

import (
	"regexp"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/internal/findword"
)

// MatchStyler is a TextStyler that marks every match of a pattern, as
// find bars highlight all hits. Matches are found a line at a time, so a
// pattern that spans lines marks nothing. After changing Pattern or the
// colours, call TextArea.Restyle. Combine it with other stylers (syntax
// colours) using CombineStylers; put it last so its background wins.
// CodeEditor.Find and ReplaceAll step through the same matches.
type MatchStyler struct {
	// Pattern is what to mark; nil marks nothing.
	Pattern *regexp.Regexp
	// Background fills behind each match; zero uses the theme's
	// Highlight colour given to Theme.
	Background gfx.Color
	// Color, if set, is the text colour of matches.
	Color gfx.Color
	// Theme, if set, supplies Highlight when Background is zero. Set it
	// from Root.OnThemeChange so light and dark both read well.
	Theme *Theme
}

// TextChanged does nothing: matches are found per line when styled.
func (m *MatchStyler) TextChanged(start, end int, text string) {}

// StyleLine returns a style for each match in line.
func (m *MatchStyler) StyleLine(i int, line string) []TextStyle {
	if m.Pattern == nil || line == "" {
		return nil
	}
	bg := m.Background
	if bg.A == 0 {
		bg = DarkPalette.Highlight
		if m.Theme != nil {
			bg = matchBackground(m.Theme)
		}
	}
	var out []TextStyle
	for _, loc := range findword.All(m.Pattern, []byte(line), -1) {
		if loc[0] == loc[1] {
			continue
		}
		out = append(out, TextStyle{Start: loc[0], End: loc[1], Background: bg, Color: m.Color})
	}
	return out
}

// matchBackground is the fill behind a find match in theme t: its
// Highlight colour, or the palette's for its scheme when that is unset.
func matchBackground(t *Theme) gfx.Color {
	if t.Highlight.A != 0 {
		return t.Highlight
	}
	if t.Scheme == Dark {
		return DarkPalette.Highlight
	}
	return LightPalette.Highlight
}

// currentMatchBackground is the fill behind the current find match: the
// theme's Warning colour (amber), softened toward the window.
func currentMatchBackground(t *Theme) gfx.Color {
	return Mix(t.Warning, t.Window, 0.4)
}
