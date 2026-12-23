package chart

import (
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
	"testing"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// tol is the golden tolerance widget/terminal uses: arm64 may move
// anti-aliased edges by a level.
var tol = widgettest.Tolerance{Channel: 8, Pixels: 40}

// wave returns a series of n points of a sine with the given phase,
// x from 0, with NaN gaps at the indexes in gaps.
func wave(name string, n int, phase, amp float64, gaps ...int) *Series {
	s := NewSeries(name, nil)
	for i := range n {
		y := 50 + amp*math.Sin(float64(i)/8+phase)
		for _, g := range gaps {
			if i == g {
				y = math.NaN()
			}
		}
		s.Append(float64(i), y)
	}
	return s
}

func harness(t testing.TB, w widget.Widget, width, height int, scheme widget.Scheme, scale float64) *widgettest.Harness {
	t.Helper()
	th, err := widgettest.Theme(scheme)
	if err != nil {
		t.Fatal(err)
	}
	return widgettest.New(t, widget.Column(w).WithPadding(widget.Pad(0)), &widgettest.Options{Width: width, Height: height, Theme: th, Scale: scale})
}

func TestLineChartGoldens(t *testing.T) {
	for _, c := range []struct {
		name   string
		scheme widget.Scheme
		scale  float64
		make   func() *LineChart
	}{
		{"line-one", widget.Light, 1, func() *LineChart { return NewLineChart(wave("CPU", 100, 0, 30)) }},
		{"line-three-gaps", widget.Light, 1, func() *LineChart {
			c := NewLineChart(wave("CPU", 100, 0, 30, 40), wave("Memory", 100, 1, 20, 41, 42, 43), wave("Disk", 100, 2, 40))
			c.SetYAxis(Axis{Title: "Percent"})
			c.SetXAxis(Axis{Title: "Sample"})
			return c
		}},
		{"line-area-dark", widget.Dark, 1, func() *LineChart {
			c := NewLineChart(wave("Net in", 100, 0, 30), wave("Net out", 100, 2, 15))
			c.SetArea(true)
			return c
		}},
		{"line-scale2", widget.Light, 2, func() *LineChart {
			c := NewLineChart(wave("CPU", 100, 0, 30), wave("Memory", 100, 1, 20))
			c.SetLegend(LegendBottom)
			return c
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := harness(t, c.make(), 400, 240, c.scheme, c.scale)
			h.Golden("testdata/"+c.name+".png", tol)
		})
	}
}

func TestLineChartHover(t *testing.T) {
	a, b := wave("CPU", 100, 0, 30), wave("Memory", 50, 1, 20)
	c := NewLineChart(a, b)
	var got []*Hover
	c.OnHover = func(h *Hover) { got = append(got, h) }
	h := harness(t, c, 400, 240, widget.Light, 1)
	f := &c.fr
	x := f.xAt(20) + 1 // just right of x = 20
	h.Move(x, f.plot.Y+f.plot.H/2)
	if len(got) != 1 || got[0] == nil || got[0].X != 20 || len(got[0].Points) != 2 || got[0].Keyboard {
		t.Fatalf("hover %+v", got)
	}
	if p := got[0].Points[1]; p.Series != b || p.Index != 20 || p.X != 20 {
		t.Errorf("second point %+v", p)
	}
	if c.tip.Root() == nil {
		t.Fatal("no tooltip")
	}
	if s := c.tip.text(); !strings.HasPrefix(s, "20\nCPU: ") || !strings.Contains(s, "\nMemory: ") {
		t.Errorf("tooltip %q", s)
	}
	// Moving within the same x does not call OnHover again.
	h.Move(x+0.5, f.plot.Y+10)
	if len(got) != 1 {
		t.Errorf("%d OnHover calls for the same x", len(got))
	}
	// Past the end of Memory only CPU is near.
	h.Move(f.xAt(80), f.plot.Y+10)
	if n := len(got); n != 2 || len(got[1].Points) != 1 || got[1].Points[0].Series != a {
		t.Fatalf("hover at 80: %+v", got[len(got)-1])
	}
	// Leaving the plot ends the hover.
	h.Move(f.xAt(80), f.plot.Y+f.plot.H+5)
	if got[len(got)-1] != nil || c.tip.Root() != nil {
		t.Errorf("hover not ended below the plot: %+v", got[len(got)-1])
	}
	h.Move(f.xAt(30), f.plot.Y+10)
	h.Move(-1, -1)
	if got[len(got)-1] != nil {
		t.Error("hover not ended on leaving")
	}
	// Points outside the range shown are never hovered.
	sp := NewSeries("Sparse", nil)
	sp.SetPoints([]float64{-10, 50, 100}, []float64{1, 2, 3})
	c2 := NewLineChart(sp)
	c2.SetXAxis(Axis{Span: 100})
	var h2 *Hover
	c2.OnHover = func(hv *Hover) { h2 = hv }
	hh := harness(t, c2, 400, 240, widget.Light, 1)
	hh.Move(c2.fr.xAt(10), c2.fr.plot.Y+10)
	if h2 == nil || h2.X != 50 {
		t.Errorf("hover near the left edge: %+v", h2)
	}
	// Tooltip off: OnHover still works.
	c.SetTooltip(false)
	h.Move(f.xAt(30), f.plot.Y+10)
	if c.tip.Root() != nil || got[len(got)-1] == nil {
		t.Error("tooltip shown while off, or no hover")
	}
}

func TestLineChartKeys(t *testing.T) {
	a := NewSeries("A", nil)
	b := NewSeries("B", nil)
	for _, x := range []float64{1, 3, 5} {
		a.Append(x, x)
	}
	for _, x := range []float64{2, 3, 6} {
		b.Append(x, 10*x)
	}
	c := NewLineChart(a, b)
	var said []string
	c.sp.say = func(s string) { said = append(said, s) }
	var hov *Hover
	c.OnHover = func(h *Hover) { hov = h }
	h := harness(t, c, 400, 240, widget.Light, 1)
	h.Find(a11y.RoleImage, "").Focus()
	if !c.Focused() {
		t.Fatal("chart not focused")
	}
	var xs []float64
	for range 6 {
		h.Press(window.KeyRight, 0)
		xs = append(xs, hov.X)
	}
	if got := fmtFloats(xs); got != "1 2 3 5 6 6" {
		t.Errorf("Right steps %s", got)
	}
	if !hov.Keyboard || len(said) != 5 || said[2] != "3, A: 3, B: 30" { // nothing new at the end
		t.Errorf("said %q", said)
	}
	h.Press(window.KeyLeft, 0)
	h.Press(window.KeyHome, 0)
	if hov.X != 1 {
		t.Errorf("Home: %v", hov.X)
	}
	h.Press(window.KeyEnd, 0)
	if hov.X != 6 {
		t.Errorf("End: %v", hov.X)
	}
	if c.tip.Root() == nil {
		t.Error("no tooltip for a key step")
	}
	h.Press(window.KeyEscape, 0)
	if hov != nil || c.tip.Root() != nil {
		t.Error("Escape left the cursor")
	}
	// Left with no cursor starts at the end.
	h.Press(window.KeyLeft, 0)
	if hov == nil || hov.X != 6 {
		t.Errorf("Left from nothing: %+v", hov)
	}
	// PointLabel replaces the point lines.
	c.PointLabel = func(p HoverPoint) string { return p.Series.Name() + " is " + strconv.FormatFloat(p.Y, 'f', 1, 64) }
	h.Press(window.KeyLeft, 0)
	if last := said[len(said)-1]; last != "5, A is 5.0" {
		t.Errorf("PointLabel: %q", last)
	}
}

func fmtFloats(v []float64) string {
	var s []string
	for _, x := range v {
		s = append(s, strconv.FormatFloat(x, 'g', -1, 64))
	}
	return strings.Join(s, " ")
}

func TestLineChartAccess(t *testing.T) {
	a := NewSeries("CPU", nil)
	for i, v := range []float64{12, 88, 45, math.NaN()} {
		a.Append(float64(i), v)
	}
	b := NewSeries("Idle", nil)
	c := NewLineChart(a, b)
	c.SetLabel("Load")
	h := harness(t, c, 400, 240, widget.Light, 1)
	e := h.Find(a11y.RoleImage, "Load")
	if d := e.Description(); d != "Line chart, 2 series. CPU: 12 to 88, latest 45. Idle: no data." {
		t.Errorf("description %q", d)
	}
	c.SetDescription("Load over the last hour")
	h.Frame()
	if d := h.Find(a11y.RoleImage, "Load").Description(); d != "Load over the last hour" {
		t.Errorf("description %q", d)
	}
	if s := NewLineChart().Summary(); s != "Line chart, no data." {
		t.Errorf("empty summary %q", s)
	}
}

func TestLineChartCopyData(t *testing.T) {
	a := NewSeries("A", nil)
	b := NewSeries("B\tx", nil)
	a.SetPoints([]float64{1, 2, 4}, []float64{10, math.NaN(), 40})
	b.SetPoints([]float64{2, 3}, []float64{0.5, 1e21})
	c := NewLineChart(a, b)
	want := "x\tA\tB x\n1\t10\t\n2\t\t0.5\n3\t\t1e+21\n4\t40\t\n"
	if got := c.CopyText(); got != want {
		t.Errorf("CopyText %q\n want %q", got, want)
	}
	h := harness(t, c, 400, 240, widget.Light, 1)
	items := c.ContextMenu()
	if len(items) != 1 || items[0].Label != "Copy data" {
		t.Fatalf("menu %v", items)
	}
	items[0].Action()
	if got := h.Root().Clipboard(); got != want {
		t.Errorf("clipboard %q", got)
	}
	// Time axis: RFC 3339 in the axis's location.
	ts := NewSeries("T", nil)
	ts.AppendTime(time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC), 1)
	tc := NewLineChart(ts)
	tc.SetXAxis(Axis{Time: true, Location: time.UTC})
	if got := tc.CopyText(); got != "x\tT\n2026-12-20T09:30:00Z\t1\n" {
		t.Errorf("time CopyText %q", got)
	}
}

// TestLineChartFollow appends a point a second on a time axis with a
// 60 second Span: the range follows the newest point, and old points
// leave it.
func TestLineChartFollow(t *testing.T) {
	s := NewSeries("Heap", &SeriesOptions{Capacity: 600})
	c := NewLineChart(s)
	c.SetXAxis(Axis{Time: true, Span: 60, Location: time.UTC})
	h := harness(t, c, 400, 240, widget.Light, 1)
	for i := range 120 {
		s.AppendTime(h.Now(), float64(i))
		h.Advance(time.Second)
	}
	lo, hi := c.fr.bottom.lo, c.fr.bottom.hi
	_, newest, _ := lastX(s)
	if hi != newest || lo != newest-60 {
		t.Errorf("range %v to %v, newest %v", lo, hi, newest)
	}
	// The y range is that of the points shown (59 to 119), rounded.
	if c.fr.side.lo < 40 || c.fr.side.lo > 59 || c.fr.side.hi < 119 {
		t.Errorf("y range %v to %v", c.fr.side.lo, c.fr.side.hi)
	}
	for _, l := range c.fr.bottom.labels {
		if !strings.Contains(l.l.Text, ":") {
			t.Errorf("time label %q", l.l.Text)
		}
	}
}

func lastX(s *Series) (x, y float64, ok bool) {
	x, y, ok = s.Last()
	return 0, x, ok
}

// TestLineChartWatch checks that a chart repaints when its series
// changes and stops watching once it leaves its tree.
func TestLineChartWatch(t *testing.T) {
	s := wave("A", 10, 0, 1)
	c := NewLineChart(s)
	h := harness(t, c, 300, 200, widget.Light, 1)
	if len(s.watchers) != 1 {
		t.Fatalf("%d watchers while shown", len(s.watchers))
	}
	h.Root().SetContent(widget.Column(NewSparkline(s), widget.NewLabel("gone")))
	if len(s.watchers) != 1 {
		t.Errorf("%d watchers with only the sparkline shown", len(s.watchers))
	}
	h.Root().SetContent(widget.NewLabel("gone"))
	if len(s.watchers) != 0 {
		t.Errorf("%d watchers after leaving", len(s.watchers))
	}
	h.Root().SetContent(c)
	if len(s.watchers) != 1 {
		t.Errorf("%d watchers after coming back", len(s.watchers))
	}
	n := NewSeries("B", nil)
	c.Add(n)
	c.Add(n)
	if len(n.watchers) != 1 || len(c.Series()) != 2 {
		t.Errorf("Add twice: %d watchers, %d series", len(n.watchers), len(c.Series()))
	}
	c.Remove(n)
	if len(n.watchers) != 0 || len(c.Series()) != 1 || n.slot != 1 {
		t.Errorf("Remove: %d watchers, %d series, slot %d", len(n.watchers), len(c.Series()), n.slot)
	}
}

func TestLineChartLocaleLabels(t *testing.T) {
	s := NewSeries("A", nil)
	s.SetPoints([]float64{0, 1}, []float64{0.5, 2.5})
	c := NewLineChart(s)
	th, _ := widgettest.Theme(widget.Light)
	h := widgettest.New(t, c, &widgettest.Options{Width: 300, Height: 400, Theme: th, Locale: "de-DE"})
	_ = h
	var labels []string
	for _, l := range c.fr.side.labels {
		labels = append(labels, l.l.Text)
	}
	if got := strings.Join(labels, " "); !strings.Contains(got, "0,5") && !strings.Contains(got, "1,5") {
		t.Errorf("German y labels %q", got)
	}
}

// TestLineChartNarrow checks that labels never overlap, however
// narrow or short the chart.
func TestLineChartNarrow(t *testing.T) {
	s := NewSeries("A", nil)
	for i := range 1000 {
		s.Append(float64(i)*1000, float64(i)*1234.5)
	}
	c := NewLineChart(s)
	c.SetXAxis(Axis{Time: true, Location: time.UTC})
	for _, sz := range [][2]int{{60, 40}, {120, 300}, {800, 50}, {30, 30}, {1, 1}} {
		h := harness(t, c, sz[0], sz[1], widget.Light, 1)
		_ = h
		for _, ax := range []*axisLayout{&c.fr.bottom, &c.fr.side} {
			for i := 1; i < len(ax.labels); i++ {
				p, q := ax.labels[i-1], ax.labels[i]
				if ax == &c.fr.bottom && q.x < p.x+p.l.Width || ax == &c.fr.side && q.y+q.l.Height > p.y {
					t.Errorf("size %v: labels %q and %q overlap", sz, p.l.Text, q.l.Text)
				}
			}
		}
	}
}

func TestLineChartHoverGolden(t *testing.T) {
	c := NewLineChart(wave("CPU", 100, 0, 30), wave("Memory", 100, 1, 20))
	h := harness(t, c, 400, 240, widget.Light, 1)
	h.Move(c.fr.xAt(30), c.fr.plot.Y+c.fr.plot.H*0.7)
	h.Golden("testdata/line-hover.png", tol)
}

// BenchmarkLineChartPaint paints 8 series of 10,000 points (random
// walks, like monitoring data) at 1200 by 400 logical pixels and
// scale 2.
func BenchmarkLineChartPaint(b *testing.B) {
	c := NewLineChart()
	rng := rand.New(rand.NewPCG(5, 6))
	for range 8 {
		s := NewSeries("S", nil)
		y := 0.0
		for i := range 10000 {
			y += rng.NormFloat64()
			s.Append(float64(i), y)
		}
		c.Add(s)
	}
	h := harness(b, c, 1200, 400, widget.Light, 2)
	b.ResetTimer()
	for range b.N {
		c.Invalidate()
		h.Frame()
	}
}

// BenchmarkLineChartAppend appends one point to each of 4 series of
// 600 points and repaints, as a live chart does each second.
func BenchmarkLineChartAppend(b *testing.B) {
	var ss []*Series
	for k := range 4 {
		s := NewSeries("S", &SeriesOptions{Capacity: 600})
		for i := range 600 {
			s.Append(float64(i), math.Sin(float64(i+k)/10))
		}
		ss = append(ss, s)
	}
	c := NewLineChart(ss...)
	c.SetXAxis(Axis{Span: 600})
	h := harness(b, c, 800, 300, widget.Light, 1)
	x := 600.0
	b.ResetTimer()
	for range b.N {
		for _, s := range ss {
			s.Append(x, math.Sin(x/10))
		}
		x++
		h.Frame()
	}
}
