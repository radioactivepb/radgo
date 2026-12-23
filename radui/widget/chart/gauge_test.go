package chart

import (
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/number"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

var levels = []Threshold{{From: 90, Level: LevelDanger, Label: "High"}, {From: 70, Level: LevelWarning, Label: "Busy"}, {From: 0, Level: LevelGood}}

func TestGaugeGoldens(t *testing.T) {
	a := NewGauge(0, 100, 45)
	a.SetThresholds(levels)
	b := NewGauge(0, 100, 95)
	b.SetThresholds(levels)
	c := NewGauge(0, 1, 0.3)
	c.SetStyle(GaugeRing)
	c.SetNumber(&number.Options{Style: "percent"})
	d := NewGauge(0, 100, math.NaN())
	th, _ := widgettest.Theme(widget.Light)
	h := widgettest.New(t, widget.Row(a, b, c, d).WithPadding(widget.Pad(4)), &widgettest.Options{Width: 520, Height: 130, Theme: th})
	h.Golden("testdata/gauge.png", tol)
}

func TestGaugeValues(t *testing.T) {
	g := NewGauge(10, 20, 50)
	if g.Value() != 20 {
		t.Errorf("clamped %v", g.Value())
	}
	g.SetValue(-5)
	if g.Value() != 10 {
		t.Errorf("clamped low %v", g.Value())
	}
	g.SetValue(math.NaN())
	if !math.IsNaN(g.Value()) || g.text() != "-" {
		t.Errorf("NaN: %v %q", g.Value(), g.text())
	}
	g.SetValue(15)
	g.SetRange(0, 12)
	if g.Value() != 12 {
		t.Errorf("after SetRange %v", g.Value())
	}
	for _, r := range [][2]float64{{1, 1}, {2, 1}, {math.NaN(), 1}, {0, math.Inf(1)}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("SetRange%v did not panic", r)
				}
			}()
			g.SetRange(r[0], r[1])
		}()
	}
	g.SetFormat(func(v float64) string { return "v=" + formatG(v) })
	if g.text() != "v=12" {
		t.Errorf("format %q", g.text())
	}
}

func formatG(v float64) string { return fmtFloats([]float64{v}) }

func TestGaugeThresholds(t *testing.T) {
	g := NewGauge(0, 100, 0)
	g.SetThresholds(levels)
	for _, c := range []struct {
		v     float64
		level Level
		label string
	}{{0, LevelGood, ""}, {69.99, LevelGood, ""}, {70, LevelWarning, "Busy"}, {89.9, LevelWarning, "Busy"}, {90, LevelDanger, "High"}, {100, LevelDanger, "High"}} {
		th, ok := g.threshold(c.v)
		if !ok || th.Level != c.level || th.Label != c.label {
			t.Errorf("threshold(%v) = %+v %v", c.v, th, ok)
		}
	}
	if _, ok := g.threshold(math.NaN()); ok {
		t.Error("NaN reaches a threshold")
	}
	g.SetThresholds([]Threshold{{From: 50, Level: LevelDanger}})
	if _, ok := g.threshold(10); ok {
		t.Error("below the lowest threshold")
	}
}

func TestGaugeEaseAndReducedMotion(t *testing.T) {
	g := NewGauge(0, 100, 0)
	g.SetLabel("CPU")
	h := widgettest.New(t, g, nil)
	g.SetValue(100)
	h.Advance(100 * time.Millisecond)
	if g.shown <= 0 || g.shown >= 100 {
		t.Errorf("half way: shown %v", g.shown)
	}
	h.Advance(200 * time.Millisecond)
	if g.shown != 100 {
		t.Errorf("after the ease: shown %v", g.shown)
	}
	h.Root().ReduceMotion = true
	g.SetValue(20)
	if g.shown != 20 {
		t.Errorf("reduced motion did not jump: %v", g.shown)
	}
	e := h.Find(a11y.RoleProgressBar, "CPU")
	if v := e.Value(); v != 20 {
		t.Errorf("a11y value %v", v)
	}
	g.SetThresholds(levels)
	g.SetValue(95)
	h.Frame()
	n := h.Find(a11y.RoleProgressBar, "CPU").Node()
	if n.Description != "High" || n.Value == nil || n.Value.Text != "95, High" || n.Value.Max != 100 {
		t.Errorf("node %+v %+v", n, n.Value)
	}
	if g.Focusable() {
		t.Error("gauge is focusable")
	}
}

// TestGaugeMovesRoots leaves a Root during an ease and joins another:
// the next change still shows.
func TestGaugeMovesRoots(t *testing.T) {
	g := NewGauge(0, 100, 0)
	h1 := widgettest.New(t, g, nil)
	g.SetValue(100)
	h1.Advance(50 * time.Millisecond)
	h1.Root().SetContent(widget.NewLabel("x"))
	h2 := widgettest.New(t, g, nil)
	if g.shown != 100 {
		t.Errorf("shown %v after moving roots mid-ease", g.shown)
	}
	g.SetValue(30)
	h2.Advance(400 * time.Millisecond)
	if g.shown != 30 {
		t.Errorf("shown %v after moving roots", g.shown)
	}
}

func TestGaugeBindValue(t *testing.T) {
	g := NewGauge(0, 10, 0)
	v := widget.NewValue(3.0)
	unbind := g.BindValue(v)
	if g.Value() != 3 {
		t.Errorf("bound value %v", g.Value())
	}
	v.Set(7)
	if g.Value() != 7 {
		t.Errorf("after Set %v", g.Value())
	}
	unbind()
	v.Set(1)
	if g.Value() != 7 || v.Get() != 1 {
		t.Errorf("after unbind %v, value %v", g.Value(), v.Get())
	}
}
