package widget

import (
	"slices"
	"strings"
	"testing"
)

// #311: after an edit, On... is called once, with the widget's value
// after the Value's subscribers ran, and not at all when they put the
// old value back.
func TestOnChangeAfterSubscriberChange(t *testing.T) {
	v := NewValue("")
	v.Subscribe(func(s string) { v.Set(strings.ToUpper(s)) })
	f := NewTextField("")
	var got []string
	f.OnChange = func(s string) { got = append(got, s) }
	f.BindText(v)
	got = nil
	r := bindingRoot(t, f)
	f.Focus()
	typeText(r, "a")
	if f.Text() != "A" || v.Get() != "A" {
		t.Fatalf("field %q value %q", f.Text(), v.Get())
	}
	if !slices.Equal(got, []string{"A"}) {
		t.Errorf("TextField.OnChange calls %q, want [A]", got)
	}

	sl := NewSlider(0, 100, 0, nil)
	var sgot []float64
	sl.OnChange = func(x float64) { sgot = append(sgot, x) }
	fv := NewValue(0.0)
	fv.Subscribe(func(x float64) { // the view-model caps the value at 50
		if x > 50 {
			fv.Set(50)
		}
	})
	sl.BindValue(fv)
	sl.change(80) // a user drag
	if sl.Value() != 50 || fv.Get() != 50 {
		t.Fatalf("slider %v value %v", sl.Value(), fv.Get())
	}
	if !slices.Equal(sgot, []float64{50}) {
		t.Errorf("Slider.OnChange got %v, want [50]", sgot)
	}

	g := NewRadioGroup(nil)
	g.NewRadio("a")
	rb := g.NewRadio("b")
	var rgot []int
	g.OnChange = func(i int) { rgot = append(rgot, i) }
	iv := NewValue(0)
	iv.Subscribe(func(int) { iv.Set(0) }) // option b is refused
	g.BindSelected(iv)
	rb.onClick()
	if g.Selected() != 0 || len(rgot) != 0 {
		t.Errorf("a refused choice: group shows %d, OnChange got %v, want none", g.Selected(), rgot)
	}
}

func TestOnChangeAfterSubscriberChangeMore(t *testing.T) {
	// TextArea and ComboBox report once with the final text.
	v := NewValue("")
	v.Subscribe(func(s string) { v.Set(strings.ToUpper(s)) })
	a := NewTextArea()
	var agot []string
	a.OnChange = func(s string) { agot = append(agot, s) }
	a.BindText(v)
	cb := NewComboBox([]string{"x"}, nil)
	var cgot []string
	cb.OnChange = func(s string) { cgot = append(cgot, s) }
	cv := NewValue("")
	cv.Subscribe(func(s string) { cv.Set(strings.ToUpper(s)) })
	cb.BindText(cv)
	r := bindingRoot(t, a, cb)
	agot = nil
	a.Focus()
	typeText(r, "b")
	if a.Text() != "B" || !slices.Equal(agot, []string{"B"}) {
		t.Errorf("TextArea: text %q OnChange %q, want B, [B]", a.Text(), agot)
	}
	cgot = nil
	cb.field.Focus()
	typeText(r, "c")
	if cb.Text() != "C" || !slices.Equal(cgot, []string{"C"}) {
		t.Errorf("ComboBox: text %q OnChange %q, want C, [C]", cb.Text(), cgot)
	}

	// A refused text edit leaves the field as it was and skips OnChange.
	ro := NewValue("keep")
	ro.Subscribe(func(string) { ro.Set("keep") })
	f := NewTextField("")
	var fgot []string
	f.OnChange = func(s string) { fgot = append(fgot, s) }
	f.BindText(ro)
	bindingRoot(t, f)
	fgot = nil
	f.SetText("other")
	if f.Text() != "keep" || len(fgot) != 0 {
		t.Errorf("refused: field %q OnChange %q, want keep and none", f.Text(), fgot)
	}

	// Without a subscriber that changes it, OnChange is told the edit.
	sp := NewSpinBox(0, 10, 0, 1, nil)
	var spgot []float64
	sp.OnChange = func(x float64) { spgot = append(spgot, x) }
	sp.BindValue(NewValue(0.0))
	sp.change(3)
	if !slices.Equal(spgot, []float64{3}) {
		t.Errorf("SpinBox.OnChange %v, want [3]", spgot)
	}

	// A subscriber that calls the widget's setter itself during the
	// edit: one OnChange, with the final value.
	tv := NewValue(0)
	tb := NewTabs()
	tb.AddTab("a", NewLabel("a"))
	tb.AddTab("b", NewLabel("b"))
	tb.AddTab("c", NewLabel("c"))
	var tgot []int
	tb.OnChange = func(i int) { tgot = append(tgot, i) }
	tb.BindSelected(tv)
	tv.Subscribe(func(i int) {
		if i == 1 {
			tb.change(2) // skip b
		}
	})
	tb.change(1)
	if tb.Selected() != 2 || tv.Get() != 2 || !slices.Equal(tgot, []int{2}) {
		t.Errorf("Tabs: selected %d value %d OnChange %v, want 2, 2, [2]", tb.Selected(), tv.Get(), tgot)
	}
}

// #294: an OnChange that normalizes with the field's own setter while
// the binding applies the Value's change makes a real change: v gets it.
func TestHuntNormalizeViaSetText(t *testing.T) {
	v := NewValue("abc")
	f := NewTextField("")
	f.OnChange = func(s string) {
		if u := strings.ToUpper(s); u != s {
			f.SetText(u)
		}
	}
	bindingRoot(t, f)
	defer f.BindText(v)()
	if v.Get() != f.Text() || v.Get() != "ABC" {
		t.Errorf("after BindText: v %q, field %q", v.Get(), f.Text())
	}
	v.Set("def")
	if v.Get() != f.Text() || v.Get() != "DEF" {
		t.Errorf("after v.Set: v %q, field %q", v.Get(), f.Text())
	}
	f.SetText("ghi") // outside an apply, the same call reaches v
	if v.Get() != f.Text() || v.Get() != "GHI" {
		t.Errorf("after f.SetText: v %q, field %q", v.Get(), f.Text())
	}

	// TextArea too, with other subscribers told.
	av := NewValue("x")
	a := NewTextArea()
	a.OnChange = func(s string) {
		if u := strings.ToUpper(s); u != s {
			a.SetText(u)
		}
	}
	var seen []string
	av.Subscribe(func(s string) { seen = append(seen, s) })
	a.BindText(av)
	av.Set("y")
	if av.Get() != "Y" || a.Text() != "Y" || seen[len(seen)-1] != "Y" {
		t.Errorf("TextArea: v %q area %q subscriber saw %q", av.Get(), a.Text(), seen)
	}
}

// The single-line field's own line-break transform is not an edit,
// even when OnChange sets the same text again.
func TestBindingSanitizeNotAnEdit(t *testing.T) {
	v := NewValue("")
	f := NewTextField("")
	var got []string
	f.OnChange = func(s string) {
		got = append(got, s)
		if t := strings.TrimSpace(s); t != s {
			f.SetText(t)
		}
	}
	bindingRoot(t, f)
	f.BindText(v)
	v.Set("Grace\nHopper")
	if v.Get() != "Grace\nHopper" || f.Text() != "Grace Hopper" {
		t.Errorf("v %q field %q, want v kept", v.Get(), f.Text())
	}
	v.Set(" padded ")
	if v.Get() != "padded" || f.Text() != "padded" {
		t.Errorf("v %q field %q after a normalizing OnChange", v.Get(), f.Text())
	}
}
