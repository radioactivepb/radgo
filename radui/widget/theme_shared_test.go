package widget

import (
	"slices"
	"testing"
)

// Themes of one program have the same fonts, not a copy each.
func TestThemesShareFonts(t *testing.T) {
	a, err := NewTheme(Light)
	if err != nil {
		t.Skip(err)
	}
	b, err := NewTheme(Dark)
	if err != nil {
		t.Fatal(err)
	}
	for s := Regular; s <= BoldItalic; s++ {
		if !slices.Equal(a.Face(s, 0).Fonts, b.Face(s, 0).Fonts) {
			t.Errorf("style %d: a second theme has other Fonts", s)
		}
	}
}
