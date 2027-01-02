package widget_test

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// A card is a group named by its title, with the body under the titles,
// drawn in the theme's colours: it changes with the theme.
func TestCard(t *testing.T) {
	light, err := widgettest.Theme(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	dark, err := widgettest.Theme(widget.Dark)
	if err != nil {
		t.Fatal(err)
	}
	body := widget.NewButton("Buy", nil)
	card := widget.NewCard("Apples", "Sweet and crisp", body)
	h := widgettest.New(t, widget.Column(card), &widgettest.Options{Width: 300, Height: 200, Theme: light})
	g := h.Find(a11y.RoleGroup, "Apples")
	gb, b := g.Bounds(), h.Find(a11y.RoleButton, "Buy").Bounds()
	if b.X != gb.X+14 || b.W != gb.W-28 || b.Y <= h.Find(a11y.RoleLabel, "Sweet and crisp").Bounds().Y {
		t.Errorf("card %v, body %v", gb, b)
	}
	at := func() (r, g, bl uint8) {
		c := h.Pixel(gb.X+gb.W-6, gb.Y+6)
		return c.R, c.G, c.B
	}
	surface := func(name string) {
		h.Frame()
		s := card.Theme().Surface
		if r, g, b := at(); r != s.R || g != s.G || b != s.B {
			t.Errorf("%s: %d,%d,%d, want the surface colour %v", name, r, g, b, s)
		}
	}
	surface("light")
	h.Root().SetTheme(dark)
	surface("dark")

	card.SetTitle("Pears")
	card.SetSubtitle("")
	h.Frame()
	h.Find(a11y.RoleGroup, "Pears")
	if b2 := h.Find(a11y.RoleButton, "Buy").Bounds(); b2.Y >= b.Y {
		t.Errorf("without a subtitle the body is no higher: %v then %v", b, b2)
	}

	// No titles: the body at the padding, no gap above it.
	alone := widget.NewButton("Only", nil)
	bare := widget.NewCard("", "", alone)
	h2 := widgettest.New(t, widget.Column(bare), &widgettest.Options{Width: 300, Height: 200})
	if y := h2.Find(a11y.RoleButton, "Only").Bounds().Y - bare.Rect().Y; y != 14 {
		t.Errorf("body of a bare card %v below its top", y)
	}
}
