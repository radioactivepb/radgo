package chart

import (
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// After the Root closes a chart's tooltip (on a press), a move on the
// same point brings it back.
func TestTipBackAfterPress(t *testing.T) {
	c := NewLineChart(wave("CPU", 10, 0, 30))
	h := harness(t, c, 400, 240, widget.Light, 1)
	x, y := c.fr.xAt(4)+1, c.fr.plot.Y+c.fr.plot.H/2
	h.Move(x, y)
	if c.tip.Root() == nil {
		t.Fatal("no line tooltip")
	}
	h.Click(x, y)
	if c.tip.Root() != nil {
		t.Fatal("line tooltip still up after a press")
	}
	h.Move(x+1, y)
	if c.tip.Root() == nil {
		t.Error("line tooltip not back on the same point")
	}

	b := weekBars()
	hb := harness(t, b, 400, 240, widget.Light, 1)
	r := b.rects[0][1]
	hb.Move(r.X+r.W/2, r.Y+r.H/2)
	hb.Click(r.X+r.W/2, r.Y+r.H/2)
	if b.tip.Root() != nil {
		t.Fatal("bar tooltip still up after a press")
	}
	hb.Move(r.X+r.W/2+1, r.Y+r.H/2)
	if b.tip.Root() == nil {
		t.Error("bar tooltip not back on the same bar")
	}

	d := budget()
	hd := harness(t, d, 280, 160, widget.Light, 1)
	mid := (d.ro + d.ri) / 2
	hd.Move(d.cx+5, d.cy-mid)
	hd.Click(d.cx+5, d.cy-mid)
	if d.tip.Root() != nil {
		t.Fatal("donut tooltip still up after a press")
	}
	hd.Move(d.cx+6, d.cy-mid)
	if d.tip.Root() == nil {
		t.Error("donut tooltip not back on the same slice")
	}
}

// The tooltip is the bubble's accessible name.
func TestTipAccessName(t *testing.T) {
	b := weekBars()
	h := harness(t, b, 400, 240, widget.Light, 1)
	r := b.rects[0][1]
	h.Move(r.X+r.W/2, r.Y+r.H/2)
	if e := h.Find(a11y.RoleTooltip, "Tue\nSales: 19"); !e.Exists() {
		t.Error("no tooltip node named with its text")
	}
}

// A keyboard step to a value far off a Fixed range keeps the tooltip
// on the plot.
func TestKeyTipOnPlot(t *testing.T) {
	s := NewSeries("S", nil)
	s.SetPoints([]float64{1, 2}, []float64{50, 1e300})
	c := NewLineChart(s)
	c.SetYAxis(Axis{Fixed: true, Min: 0, Max: 100})
	h := harness(t, c, 400, 240, widget.Light, 1)
	h.Find(a11y.RoleImage, "").Focus()
	h.Press(window.KeyEnd, 0)
	h.Frame()
	if c.tip.Root() == nil {
		t.Fatal("no tooltip")
	}
	if r := c.tip.WindowRect(); r.Y < 0 || r.Y > 240 {
		t.Errorf("line tooltip at %v, off the window", r)
	}

	b := NewBarChart([]string{"A", "B"}, BarSeries{Name: "S", Values: []float64{5, 1e300}})
	b.SetValueAxis(Axis{Fixed: true, Min: 0, Max: 10})
	hb := harness(t, b, 400, 240, widget.Light, 1)
	hb.Find(a11y.RoleImage, "").Focus()
	hb.Press(window.KeyEnd, 0)
	hb.Frame()
	if r := b.tip.WindowRect(); b.tip.Root() == nil || r.Y < 0 || r.Y > 240 {
		t.Errorf("bar tooltip at %v, off the window", r)
	}
}

// Hovers follow live data: the pointer's point is read again, and a
// keyboard step that scrolls out of view ends.
func TestLineChartHoverFollowsData(t *testing.T) {
	s := NewSeries("S", nil)
	for i := range 11 {
		s.Append(float64(i), float64(i))
	}
	c := NewLineChart(s)
	c.SetXAxis(Axis{Span: 10})
	var said []string
	c.sp.say = func(v string) { said = append(said, v) }
	h := harness(t, c, 400, 240, widget.Light, 1)
	h.Find(a11y.RoleImage, "").Focus()
	h.Press(window.KeyHome, 0)
	if c.hover == nil || c.hover.X != 0 {
		t.Fatalf("Home: %+v", c.hover)
	}
	n := len(said)
	s.Append(11, 11)
	h.Frame()
	if c.hover != nil {
		t.Errorf("keyboard hover kept after its x scrolled out: %+v", c.hover)
	}
	h.Press(window.KeyEnd, 0)
	s.Append(12, 12)
	h.Frame()
	if c.hover == nil || c.hover.X != 11 || len(said) != n+1 {
		t.Errorf("keyboard hover after an append: %+v, said %q", c.hover, said[n:])
	}
	h.Press(window.KeyEscape, 0)

	// The pointer stays; the points move under it.
	px, py := c.fr.xAt(12)-1, c.fr.plot.Y+10
	h.Move(px, py)
	if c.hover == nil || c.hover.X != 12 {
		t.Fatalf("pointer hover %+v", c.hover)
	}
	for i := 13; i < 16; i++ {
		s.Append(float64(i), float64(i)*100)
		h.Frame()
	}
	if c.hover == nil || c.hover.X == 12 {
		t.Errorf("pointer hover not updated: %+v", c.hover)
	}
	if txt := c.tip.text(); !strings.Contains(txt, "00") {
		t.Errorf("tooltip not updated: %q", txt)
	}
}

// Tooltip values of 10,000 and more keep the digits that tell points
// apart.
func TestLabelsLargeValues(t *testing.T) {
	var l labeler
	l.setLocale("en-US")
	if a, b := l.value(&Axis{}, 100004, 2, unitNone), l.value(&Axis{}, 100006, 2, unitNone); a == b {
		t.Errorf("100004 and 100006 both read %q", a)
	}
	if got := l.value(&Axis{}, 123456, 50000, unitNone); got != "123K" {
		t.Errorf("value compact %q", got)
	}
}

// A flat sparkline of large values still draws.
func TestSparklineFlatLarge(t *testing.T) {
	for _, v := range []float64{1e20, -1e300, math.MaxFloat64, 1.5e-323} {
		s := NewSeries("S", nil)
		s.Append(1e17, v)
		s.Append(1e17, v)
		l := NewSparkline(s)
		harness(t, l, 80, 24, widget.Light, 1)
		_, _, x0, x1, y0, y1, ok := l.view()
		if !ok || !(x1/2-x0/2 > 0) || !(y1/2-y0/2 > 0) || !finite(y0) || !finite(y1) {
			t.Errorf("%g: view x %g..%g y %g..%g ok %v", v, x0, x1, y0, y1, ok)
		}
	}
}

// Updates after series changes keep a closed tooltip closed, call
// OnHover only for a new hover, and do not loop when OnHover changes a
// series.
func TestLineChartRehoverQuiet(t *testing.T) {
	s := NewSeries("S", nil)
	for i := range 11 {
		s.Append(float64(i), float64(i))
	}
	c := NewLineChart(s)
	calls := 0
	c.OnHover = func(*Hover) { calls++ }
	h := harness(t, c, 400, 240, widget.Light, 1)
	h.Find(a11y.RoleImage, "").Focus()
	h.Press(window.KeyHome, 0)
	n := calls
	s.Append(11, 11) // no Span: x = 0 stays, same values
	h.Frame()
	if calls != n {
		t.Errorf("OnHover called %d times for an unchanged hover", calls-n)
	}
	// The Root closes the tip on a key the chart does not use.
	h.Press(window.KeyA, 0)
	if c.tip.Root() != nil {
		t.Fatal("tooltip still up after a key")
	}
	s.Append(12, 12)
	h.Frame()
	if c.tip.Root() != nil {
		t.Error("closed tooltip came back on a series change")
	}

	// OnHover that changes a shown series: no update loop.
	m := NewSeries("Marks", nil)
	c.Add(m)
	h.Frame()
	c.OnHover = func(hv *Hover) {
		calls++
		if hv != nil {
			m.Append(float64(calls), hv.X)
		}
	}
	h.Press(window.KeyEnd, 0)
	n = calls
	s.Append(13, 13)
	for range 10 {
		h.Frame()
	}
	if calls-n > 2 {
		t.Errorf("OnHover called %d times after one append", calls-n)
	}

	// A full series drops its oldest point: the same x has a new index,
	// and OnHover hears of it.
	f := NewSeries("F", &SeriesOptions{Capacity: 5})
	for i := range 5 {
		f.Append(float64(i), 1)
	}
	c2 := NewLineChart(f)
	var got *Hover
	c2.OnHover = func(hv *Hover) { got = hv }
	h2 := harness(t, c2, 400, 240, widget.Light, 1)
	h2.Find(a11y.RoleImage, "").Focus()
	h2.Press(window.KeyEnd, 0)
	f.Append(5, 1)
	h2.Frame()
	if got == nil || got.X != 4 || got.Points[0].Index != 3 {
		t.Errorf("after the oldest point went: %+v", got)
	}
	// A step on the oldest point ends when that point goes, even with
	// its x still in the span.
	c2.SetXAxis(Axis{Span: 100})
	h2.Frame()
	h2.Press(window.KeyHome, 0)
	if got == nil || got.X != 1 {
		t.Fatalf("Home: %+v", got)
	}
	f.Append(6, 1)
	h2.Frame()
	if got != nil || c2.hover != nil {
		t.Errorf("step kept after its point went: %+v", got)
	}
}

// A chart that leaves its tree with a hover and comes back has none.
func TestLineChartHoverAfterReattach(t *testing.T) {
	s := wave("S", 20, 0, 10)
	c := NewLineChart(s)
	var last *Hover
	c.OnHover = func(hv *Hover) { last = hv }
	box := widget.Column(c)
	h := harness(t, box, 400, 240, widget.Light, 1)
	h.Find(a11y.RoleImage, "").Focus()
	h.Press(window.KeyHome, 0)
	if last == nil {
		t.Fatal("no hover")
	}
	box.SetChildren()
	h.Frame()
	box.SetChildren(c)
	h.Frame()
	s.Append(20, 1)
	h.Frame()
	if c.hover != nil || last != nil || c.tip.Root() != nil {
		t.Errorf("hover %+v, OnHover %+v, tip shown %v after re-adding", c.hover, last, c.tip.Root() != nil)
	}

	// An update posted to a Root that never runs it does not stop the
	// next ones.
	h.Press(window.KeyEnd, 0)
	c.refresh = true // as if posted to a Root that went away
	box.SetChildren()
	h.Frame()
	box.SetChildren(c)
	h.Frame()
	h.Find(a11y.RoleImage, "").Focus()
	h.Press(window.KeyEnd, 0)
	s.Append(21, 1)
	h.Frame()
	if c.hover == nil || c.refresh {
		t.Fatalf("hover %+v, refresh %v", c.hover, c.refresh)
	}
	c.SetXAxis(Axis{Span: 0.5})
	s.Append(22, 1) // the step at 21 scrolls out
	h.Frame()
	if c.hover != nil {
		t.Errorf("hover %+v not updated after re-adding", c.hover)
	}
}

// A step whose point went ends even when another series still has
// earlier points; a change OnHover makes still reaches the hover.
func TestLineChartStepPointGone(t *testing.T) {
	a := NewSeries("A", &SeriesOptions{Capacity: 5})
	for x := 10; x < 15; x++ {
		a.Append(float64(x), 1)
	}
	b := NewSeries("B", nil)
	b.SetPoints([]float64{0, 5, 11, 15}, []float64{2, 2, 2, 2})
	c := NewLineChart(a, b)
	h := harness(t, c, 400, 240, widget.Light, 1)
	h.Find(a11y.RoleImage, "").Focus()
	h.Press(window.KeyHome, 0)  // 0
	h.Press(window.KeyRight, 0) // 5
	h.Press(window.KeyRight, 0) // 10
	if c.hover == nil || c.hover.X != 10 {
		t.Fatalf("step at %+v, want 10", c.hover)
	}
	a.Append(15, 1) // drops 10
	h.Frame()
	if c.hover != nil {
		t.Errorf("step kept after its point went: %+v", c.hover)
	}

	// OnHover drops the hovered point of a full series itself: the
	// hover still ends, and OnHover is not called in a loop.
	h.Press(window.KeyHome, 0)  // 0
	h.Press(window.KeyRight, 0) // 5
	h.Press(window.KeyRight, 0) // 11, A's oldest and one of B's
	if c.hover == nil || c.hover.X != 11 {
		t.Fatalf("step at %+v, want 11", c.hover)
	}
	calls := 0
	c.OnHover = func(hv *Hover) {
		calls++
		if hv != nil {
			last, _, _ := a.Last()
			a.Append(last+1, 1)
		}
	}
	b.SetPoints([]float64{0, 5, 11, 15}, []float64{2, 2, 3, 2}) // B's 11 changes; OnHover drops A's
	for range 5 {
		h.Frame()
	}
	if c.hover != nil {
		t.Errorf("step kept after OnHover dropped its point: %+v", c.hover)
	}
	if calls != 2 { // the new hover, then nil
		t.Errorf("OnHover called %d times, want 2", calls)
	}
}

// Keyboard tooltips are announced, so the bubble has no name then.
func TestKeyTipUnnamed(t *testing.T) {
	b := weekBars()
	b.SetLabel("Week")
	h := harness(t, b, 400, 240, widget.Light, 1)
	h.Find(a11y.RoleImage, "Week").Focus()
	h.Press(window.KeyRight, 0)
	if b.tip.Root() == nil {
		t.Fatal("no tooltip")
	}
	for _, n := range h.Tree().Nodes {
		if n.Role == a11y.RoleTooltip && n.Name != "" {
			t.Errorf("keyboard tooltip named %q", n.Name)
		}
	}
}
