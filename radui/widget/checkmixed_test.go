package widget_test

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// A partly checked box shows a mark of its own, is read as mixed, and
// becomes checked when the user clicks it.
func TestCheckboxMixed(t *testing.T) {
	var got []bool
	c := widget.NewCheckbox("All files", func(on bool) { got = append(got, on) })
	h := widgettest.New(t, widget.Column(c), nil)
	e := h.Find(a11y.RoleCheckBox, "All files")
	off := h.Image()
	c.SetChecked(true)
	h.Frame()
	on := h.Image()

	c.SetState(widget.CheckMixed)
	h.Frame()
	if c.State() != widget.CheckMixed || c.Checked() {
		t.Fatalf("State %v, Checked %v after SetState(CheckMixed)", c.State(), c.Checked())
	}
	if !e.Has(a11y.Mixed) || e.Has(a11y.Checked) {
		t.Errorf("states %v: want mixed and not checked", e.Node().States)
	}
	mixed := h.Image()
	for name, img := range map[string]error{"unchecked": widgettest.Compare(off, mixed, widgettest.Tolerance{}), "checked": widgettest.Compare(on, mixed, widgettest.Tolerance{})} {
		if img == nil {
			t.Errorf("a mixed box looks like a %s one", name)
		}
	}

	c.SetState(widget.CheckState(9)) // not a state: ignored
	if c.State() != widget.CheckMixed {
		t.Errorf("State %v after an unknown state", c.State())
	}
	e.Click()
	if c.State() != widget.CheckOn || len(got) != 1 || !got[0] {
		t.Errorf("State %v, OnChange %v after a click on a mixed box; want checked, [true]", c.State(), got)
	}
	if e.Has(a11y.Mixed) {
		t.Error("still read as mixed after the click")
	}

	// Unchecking clears the mark too, though the box is already not checked.
	c.SetState(widget.CheckMixed)
	c.SetChecked(false)
	if c.State() != widget.CheckOff {
		t.Errorf("State %v after SetChecked(false) on a mixed box", c.State())
	}
	c.SetState(widget.CheckOn)
	if !c.Checked() || len(got) != 1 {
		t.Errorf("SetState(CheckOn): Checked %v, OnChange %v", c.Checked(), got)
	}
}

// A bound Value holds only checked or not: SetState leaves it alone,
// and its next change replaces the mixed state.
func TestCheckboxMixedBound(t *testing.T) {
	v := widget.NewValue(false)
	c := widget.NewCheckbox("All", nil)
	c.BindChecked(v)
	c.SetState(widget.CheckMixed)
	if v.Get() || c.State() != widget.CheckMixed {
		t.Fatalf("Value %v, State %v", v.Get(), c.State())
	}
	v.Set(true)
	if c.State() != widget.CheckOn {
		t.Errorf("State %v after the Value changed", c.State())
	}
}

func TestDropdownPlaceholder(t *testing.T) {
	d := widget.NewDropdown([]string{"A", "B"}, -1, nil)
	h := widgettest.New(t, widget.Column(d), nil)
	blank := h.Image()
	d.Placeholder = "Choose a country"
	d.Relayout()
	h.Frame()
	if err := widgettest.Compare(blank, h.Image(), widgettest.Tolerance{}); err == nil {
		t.Error("the placeholder is not drawn")
	}
	// Unnamed, the box is named by its placeholder.
	e := h.Find(a11y.RoleComboBox, "Choose a country")
	d.Label = "Country"
	d.Invalidate()
	h.Frame()
	e = h.Find(a11y.RoleComboBox, "Country")
	if got := e.Description(); got != "Choose a country" {
		t.Errorf("description %q", got)
	}
	d.Tooltip = "Where you live"
	d.Invalidate()
	h.Frame()
	if got := e.Description(); got != "Where you live" {
		t.Errorf("description %q: a tooltip goes first", got)
	}

	// With a choice, neither drawn nor read.
	d.Tooltip = ""
	d.Select(1)
	d.Invalidate()
	h.Frame()
	chosen := h.Image()
	d.Placeholder = ""
	d.Invalidate()
	h.Frame()
	if err := widgettest.Compare(chosen, h.Image(), widgettest.Tolerance{}); err != nil {
		t.Errorf("the placeholder shows with a choice made: %v", err)
	}
	d.Placeholder = "Choose a country"
	d.Invalidate()
	h.Frame()
	if got := e.Description(); got != "" {
		t.Errorf("description %q with a choice made", got)
	}
}

// The box is as wide as its placeholder, and an empty string chosen is
// a choice.
func TestDropdownPlaceholderMeasure(t *testing.T) {
	d := widget.NewDropdown([]string{""}, -1, nil)
	d.Placeholder = "A rather long placeholder"
	h := widgettest.New(t, widget.Column(d), nil)
	c := widget.Constraints{MaxW: 1000, MaxH: 1000}
	wide := d.Measure(c).W
	short := widget.NewDropdown([]string{""}, -1, nil)
	h.Root().SetContent(widget.Column(short))
	h.Frame()
	if narrow := short.Measure(c).W; wide <= narrow+50 {
		t.Errorf("width %v with a long placeholder, %v without", wide, narrow)
	}
}
