package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Text on every coloured label reads well in both schemes, and is white on
// a dark fill rather than black on a middling one.
func TestLabelColors(t *testing.T) {
	for _, s := range []Scheme{Light, Dark} {
		base := testTheme(t, s)
		for name, th := range map[string]*Theme{
			"built in": base,
			"teal":     base.WithAccent(gfx.RGB(0, 150, 136)),
			"yellow":   base.WithAccent(gfx.RGB(250, 215, 50)), // bright, so its text is dark
			"tokens":   base.WithTokens(Tokens{Danger: gfx.RGB(255, 80, 160), Warning: gfx.RGB(255, 230, 0), Success: gfx.RGB(150, 255, 0)}),
		} {
			for k := BadgeNeutral; k <= BadgeSuccess; k++ {
				face, fg := badgeColors(th, k)
				if c := contrast(face, fg); c < labelContrast {
					t.Errorf("scheme %v, %s, badge %d: contrast %.2f, %v on %v", s, name, k, c, fg, face)
				}
				if k >= BadgeDanger && fg != labelWhite {
					t.Errorf("scheme %v, %s, badge %d: text %v, want white", s, name, k, fg)
				}
			}
			for _, k := range []ButtonKind{ButtonPrimary, ButtonDanger, ButtonWarning} {
				face, fg := (&Button{Kind: k}).fill(th)
				if c := contrast(face, fg); c < labelContrast {
					t.Errorf("scheme %v, %s, button %d: contrast %.2f, %v on %v", s, name, k, c, fg, face)
				}
			}
		}
	}
	for _, c := range avatarPalette {
		face, fg := statusLabel(c)
		if got := contrast(face, fg); got < labelContrast {
			t.Errorf("avatar %v: contrast %.2f on %v", c, got, face)
		}
	}
	// A fill that is dark enough keeps its colour.
	if c, _ := statusLabel(LightPalette.Danger); c != LightPalette.Danger {
		t.Errorf("light Danger changed to %v", c)
	}
	// Darkened amber stays orange: red well above green.
	for _, p := range []Palette{LightPalette, DarkPalette} {
		if c, _ := statusLabel(p.Warning); int(c.R) < int(c.G)*17/10 {
			t.Errorf("amber %v deepens to olive %v", p.Warning, c)
		}
	}
}
