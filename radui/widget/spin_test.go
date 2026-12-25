package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// Enter in a SpinBox takes the typed number and goes on to the dialog's
// default button.
func TestSpinBoxEnterClicksDialogDefault(t *testing.T) {
	r, _ := newTestRoot(t, 600, 500, Column())
	sp := NewSpinBox(0, 10, 3, 1, nil)
	d := NewDialog("Copies", sp)
	var got []float64
	d.AddCancelButton("", nil)
	d.AddButton("Print", ButtonPrimary, func() bool { got = append(got, sp.Value()); return false })
	r.ShowDialog(d)
	r.Frame()
	r.SetFocus(sp.Field())
	sp.Field().Select(0, 1)
	typeText(r, "7")
	press(r, window.KeyEnter, 0)
	press(r, window.KeyKPEnter, 0)
	if len(got) != 2 || got[0] != 7 || got[1] != 7 {
		t.Errorf("Default saw %v, want [7 7]", got)
	}
}

// A composition that ends because the focus moves is taken as the
// number, as typed text is.
func TestSpinBoxTakesLateComposition(t *testing.T) {
	host := &imeLogHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	var changed []float64
	sp := NewSpinBox(0, 1000, 3, 1, func(v float64) { changed = append(changed, v) })
	b := NewTextField("")
	r.SetContent(Column(sp, b).WithPadding(Pad(10)))
	r.Frame()
	f := sp.Field()
	f.Focus()
	f.Select(1, 1)
	r.Frame()
	r.Handle(window.IMEEvent{Preedit: "5", CursorBegin: -1, CursorEnd: -1})
	r.Frame()
	b.Focus()
	r.Frame()
	if f.Text() != "35" || sp.Value() != 35 || len(changed) != 1 || changed[0] != 35 {
		t.Errorf("box shows %q, Value %v, OnChange %v; want 35", f.Text(), sp.Value(), changed)
	}
}

// A value that rounds to zero from below shows "0".
func TestSpinBoxNoMinusZero(t *testing.T) {
	sp := NewSpinBox(-10, 10, 5, 1, nil)
	r, _ := newTestRoot(t, 400, 300, Column(sp))
	r.SetFocus(sp.Field())
	sp.Field().Select(0, 1)
	typeText(r, "-0.4")
	press(r, window.KeyEnter, 0)
	if sp.Field().Text() != "0" {
		t.Errorf("typing -0.4 with Decimals 0 shows %q", sp.Field().Text())
	}
}
