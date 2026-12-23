package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/image/colorspace"
	"git.radon.win/radon/radgo/radui/gfx"
)

func TestLinkColor(t *testing.T) {
	accents := []gfx.Color{
		gfx.RGB(0, 0, 0), gfx.RGB(255, 255, 255), gfx.RGB(20, 40, 110), gfx.RGB(90, 30, 120),
		gfx.RGB(255, 235, 60), gfx.RGB(76, 146, 245), gfx.RGB(38, 112, 222), gfx.RGB(128, 128, 128),
	}
	contrast := func(a, b gfx.Color) float64 {
		return colorspace.Contrast(colorspace.FromColor(a), colorspace.FromColor(b))
	}
	for _, s := range []Scheme{Light, Dark} {
		base, err := NewTheme(s)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range accents {
			th := base.WithAccent(a)
			for _, bg := range []gfx.Color{th.Field, th.Window, th.Surface, codeTint(th), th.pageColor()} {
				got := th.linkColor(bg)
				if c := contrast(got, bg); c < linkContrast {
					t.Errorf("scheme %v accent %v on %v: link %v has contrast %.2f", s, a, bg, got, c)
				}
				if contrast(a, bg) >= linkContrast && got != a {
					t.Errorf("scheme %v on %v: accent %v reads and was changed to %v", s, bg, a, got)
				}
			}
		}
	}
}

// A link keeps the hue of the accent.
func TestLinkColorHue(t *testing.T) {
	th, err := NewTheme(Dark)
	if err != nil {
		t.Fatal(err)
	}
	a := gfx.RGB(90, 30, 120)
	got := th.WithAccent(a).linkColor(th.Field)
	want, have := colorspace.FromColor(a).OKLCH(), colorspace.FromColor(got).OKLCH()
	if d := want.H - have.H; d > 3 || d < -3 {
		t.Errorf("hue %.1f became %.1f (%v)", want.H, have.H, got)
	}
}
