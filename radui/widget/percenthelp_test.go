package widget_test

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// ShowPercent takes room at the end of the bar for the share done, and
// writes nothing while that is not known.
func TestProgressBarPercent(t *testing.T) {
	for _, dir := range []widget.Direction{widget.DirLTR, widget.DirRTL} {
		bar := widget.NewProgressBar(1)
		h := widgettest.New(t, widget.Column(bar), &widgettest.Options{Width: 300, Height: 60})
		h.Root().SetDirection(dir)
		h.Frame()
		th := bar.Theme()
		if bar.Rect().H != 6 {
			t.Fatalf("without percent the bar is %v tall", bar.Rect().H)
		}
		bar.ShowPercent = true
		bar.Relayout()
		h.Frame()
		r := bar.Rect()
		if r.H <= 6 {
			t.Fatalf("no room for the text: %v", r)
		}
		accent := func(x float64) bool {
			c := h.Pixel(x, r.Y+r.H/2)
			return c.R == th.Accent.R && c.G == th.Accent.G && c.B == th.Accent.B
		}
		ink := func() bool { // anything drawn in the text's room
			x0 := r.X + r.W - 30
			if dir == widget.DirRTL {
				x0 = r.X
			}
			bg := h.Pixel(r.X+r.W/2, r.Y+r.H+10)
			for y := r.Y; y < r.Y+r.H; y++ {
				for x := x0; x < x0+30; x++ {
					if h.Pixel(x, y) != bg {
						return true
					}
				}
			}
			return false
		}
		// Full: the bar stops short of the text.
		left, textEnd := r.X+10, r.X+r.W-10
		if dir == widget.DirRTL {
			left, textEnd = r.X+r.W-10, r.X+10
		}
		if !accent(left) || accent(textEnd) || !ink() {
			t.Errorf("%v full: bar %v, at the text %v, ink %v", dir, accent(left), accent(textEnd), ink())
		}
		bar.SetValue(-1)
		h.Frame()
		if ink() {
			t.Errorf("%v: indeterminate shows text", dir)
		}
		// A screen reader has the value from the bar itself.
		bar.SetValue(0.4)
		h.Frame()
		if v := h.Find(a11y.RoleProgressBar, "").Node().Value; v == nil || v.Now != 0.4 {
			t.Errorf("value %+v", v)
		}
	}
}

// A Help goes under the field before it, in the field's column, and is
// the field's description for screen readers.
func TestFormHelp(t *testing.T) {
	email := widget.NewTextField("")
	name := widget.NewTextField("")
	form := widget.Form("Email", email, widget.Help("We never share it."), "Name", name)
	h := widgettest.New(t, form, &widgettest.Options{Width: 400, Height: 200})
	help := h.Find(a11y.RoleLabel, "We never share it.").Bounds()
	e, n := h.Find(a11y.RoleTextField, "Email"), h.Find(a11y.RoleTextField, "Name")
	eb, nb := e.Bounds(), n.Bounds()
	if help.X != eb.X || help.Y < eb.Y+eb.H-6 || help.Y > eb.Y+eb.H+12 || nb.Y < help.Y+help.H {
		t.Errorf("email %v, help %v, name %v", eb, help, nb)
	}
	if e.Node().Description != "We never share it." || n.Node().Description != "" {
		t.Errorf("descriptions %q and %q", e.Node().Description, n.Node().Description)
	}
}

// A Help is read with every kind of field: one that has a placeholder
// too, and one whose node is that of a text field inside it.
func TestFormHelpFields(t *testing.T) {
	name := widget.NewTextField("Jane Doe")
	country := widget.NewDropdown([]string{"Chile"}, -1, nil)
	country.Placeholder = "Choose one"
	form := widget.Form(
		"Name", name, widget.Help("As in your passport"),
		"Country", country, widget.Help("Where you live."),
		"Nights", widget.NewSpinBox(0, 10, 1, 1, nil), widget.Help("Ten at most."),
		"City", widget.NewComboBox([]string{"Lima"}, nil), widget.Help("Or type one."),
		"Arrival", widget.NewDateField(time.Time{}, nil), widget.Help("After noon."),
	)
	h := widgettest.New(t, form, &widgettest.Options{Width: 500, Height: 500})
	for _, c := range []struct {
		role       a11y.Role
		name, want string
	}{
		{a11y.RoleTextField, "Name", "As in your passport. Jane Doe"},
		{a11y.RoleComboBox, "Country", "Where you live. Choose one"},
		{a11y.RoleSpinButton, "Nights", "Ten at most."},
		{a11y.RoleComboBox, "City", "Or type one."},
		{a11y.RoleTextField, "Arrival", "After noon."},
	} {
		if got := h.Find(c.role, c.name).Description(); got != c.want {
			t.Errorf("%s is described as %q, want %q", c.name, got, c.want)
		}
	}
}
