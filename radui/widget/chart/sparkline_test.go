package chart

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

func TestSparklineGoldens(t *testing.T) {
	a := NewSparkline(wave("CPU", 60, 0, 30, 20))
	b := NewSparkline(wave("Mem", 60, 1, 20))
	b.SetArea(true)
	c := NewSparkline(wave("Disk", 60, 2, 10))
	c.SetRange(0, 100)
	c.SetColor(gfx.RGB(200, 40, 40))
	th, _ := widgettest.Theme(widget.Light)
	h := widgettest.New(t, widget.Row(a, b, c).WithPadding(widget.Pad(4)), &widgettest.Options{Width: 270, Height: 32, Theme: th})
	h.Golden("testdata/sparkline.png", tol)
	if sz := a.Size(); sz.W != 80 || sz.H != 24 {
		t.Errorf("natural size %v", sz)
	}
}

func TestSparklineAccessAndSpan(t *testing.T) {
	s := NewSeries("CPU", nil)
	for i, v := range []float64{90, 12, 50, 45, math.NaN()} {
		s.Append(float64(i), v)
	}
	l := NewSparkline(s)
	l.SetLabel("CPU trend")
	h := widgettest.New(t, l, nil)
	if d := h.Find(a11y.RoleImage, "CPU trend").Description(); d != "CPU: 12 to 90, latest 45" {
		t.Errorf("description %q", d)
	}
	l.SetSpan(2.5) // x 1.5 to 4: 50 and 45
	h.Frame()
	if d := h.Find(a11y.RoleImage, "CPU trend").Description(); d != "CPU: 45 to 50, latest 45" {
		t.Errorf("description with span %q", d)
	}
	if l.Focusable() {
		t.Error("sparkline is focusable")
	}
	// Watching: one watcher while shown, none after leaving and a change.
	if len(s.watchers) != 1 {
		t.Errorf("%d watchers", len(s.watchers))
	}
	h.Root().SetContent(widget.NewLabel("x"))
	s.Append(10, 1)
	if len(s.watchers) != 0 {
		t.Errorf("%d watchers after leaving", len(s.watchers))
	}
	l.SetSeries(nil)
	if l.Series() != nil {
		t.Error("series not cleared")
	}
	// A flat series keeps its fraction digits.
	f := NewSeries("Load", nil)
	f.SetPoints([]float64{0, 1}, []float64{0.25, 0.25})
	fl := NewSparkline(f)
	fl.SetLabel("flat")
	h.Root().SetContent(fl)
	if d := h.Find(a11y.RoleImage, "flat").Description(); d != "Load: 0.25 to 0.25, latest 0.25" {
		t.Errorf("flat description %q", d)
	}
	// Empty and all-NaN series paint nothing and do not panic.
	e := NewSparkline(NewSeries("E", nil))
	n := NewSeries("N", nil)
	n.Append(0, math.NaN())
	h.Root().SetContent(widget.Row(e, NewSparkline(n), NewSparkline(nil)))
	h.Frame()
}
