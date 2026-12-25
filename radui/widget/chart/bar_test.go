package chart

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

var week = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

func weekBars() *BarChart {
	return NewBarChart(week,
		BarSeries{Name: "Sales", Values: []float64{12, 19, 3, 5, 2, 3, 9}},
		BarSeries{Name: "Returns", Values: []float64{-2, -3, math.NaN(), -1, 4, -2}},
	)
}

func TestBarChartGoldens(t *testing.T) {
	for _, c := range []struct {
		name string
		make func() *BarChart
	}{
		{"bar-grouped", weekBars},
		{"bar-stacked", func() *BarChart { b := weekBars(); b.SetStacked(true); return b }},
		{"bar-horizontal", func() *BarChart {
			b := weekBars()
			b.SetHorizontal(true)
			b.SetValueAxis(Axis{Title: "Units"})
			return b
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := harness(t, c.make(), 400, 240, widget.Light, 1)
			h.Golden("testdata/"+c.name+".png", tol)
		})
	}
	h := harness(t, weekBars(), 400, 240, widget.Dark, 2)
	h.Golden("testdata/bar-dark-scale2.png", tol)
}

func TestBarChartGeometry(t *testing.T) {
	b := weekBars()
	b.SetStacked(true)
	harness(t, b, 400, 240, widget.Light, 1)
	z := b.fr.yAt(0)
	// Fri: +2 and +4 stack up from zero; Mon: +12 up, -2 down.
	fri0, fri1 := b.rects[0][4], b.rects[1][4]
	if math.Abs(fri0.Y+fri0.H-z) > 0.01 || math.Abs(fri1.Y+fri1.H-fri0.Y) > 0.01 {
		t.Errorf("Fri stack %v %v, zero at %v", fri0, fri1, z)
	}
	mon1 := b.rects[1][0]
	if math.Abs(mon1.Y-z) > 0.01 || mon1.H <= 0 {
		t.Errorf("Mon negative bar %v, zero at %v", mon1, z)
	}
	if r := b.rects[1][2]; r.W != 0 || r.H != 0 {
		t.Errorf("NaN bar has a rectangle %v", r)
	}
	if r := b.rects[1][6]; r.W != 0 || r.H != 0 {
		t.Errorf("missing value has a bar %v", r)
	}
	lo, hi := b.valueRange()
	if lo != -3 || hi != 19 {
		t.Errorf("stacked range %v to %v", lo, hi)
	}
}

func TestBarChartSetValue(t *testing.T) {
	b := weekBars()
	h := harness(t, b, 400, 240, widget.Light, 1)
	before := b.rects[0][0]
	b.SetValue(0, 0, 1)
	h.Frame()
	if after := b.rects[0][0]; after.H >= before.H {
		t.Errorf("bar did not shrink: %v then %v", before, after)
	}
	b.SetValue(1, 6, 7) // past the end of Values
	if v := b.Value(1, 6); v != 7 {
		t.Errorf("Value %v", v)
	}
	if v := b.Value(1, 2); !math.IsNaN(v) {
		t.Errorf("NaN value %v", v)
	}
	for _, f := range []func(){func() { b.SetValue(2, 0, 1) }, func() { b.SetValue(0, 7, 1) }, func() { b.Value(-1, 0) }} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("out of range did not panic")
				}
			}()
			f()
		}()
	}
	// A Fixed range without 0 is widened to include it.
	b.SetValueAxis(Axis{Fixed: true, Min: 5, Max: 30})
	h.Frame()
	if b.fr.side.lo != 0 || b.fr.side.hi != 30 {
		t.Errorf("fixed range %v to %v", b.fr.side.lo, b.fr.side.hi)
	}
	// A fixed range that Axis ignores stays ignored.
	b.SetValueAxis(Axis{Fixed: true, Min: 10, Max: 5})
	h.Frame()
	if b.fr.side.hi < 19 {
		t.Errorf("bad fixed range used: %v to %v", b.fr.side.lo, b.fr.side.hi)
	}
	// A bar past a fixed top is not hovered over the legend.
	b.SetValueAxis(Axis{Fixed: true, Min: 0, Max: 5})
	h.Frame()
	r := b.rects[0][1] // 19, far above 5
	if s, c := b.barAt(gfx.Point{X: r.X + r.W/2, Y: b.fr.plot.Y - 10}); s >= 0 {
		t.Errorf("bar %d %d hovered above the plot", s, c)
	}
	b.SetValueAxis(Axis{})
	// Data changed before a paint: hit tests and keys use the new data.
	pr := b.fr.plot
	b.Focus()
	b.SetData([]string{"a"}, BarSeries{Name: "one", Values: []float64{1}})
	h.Move(pr.X+pr.W*0.9, pr.Y+pr.H*0.9)
	b.SetData([]string{"a", "b"}, BarSeries{Name: "one", Values: []float64{1, 2}})
	h.Press(window.KeyEnd, 0)
	h.Frame()
	b.SetData(week, BarSeries{Name: "Sales", Values: []float64{12, 19, 3, 5, 2, 3, 9}})
	// SetData copies.
	vals := []float64{1, 2}
	b.SetData([]string{"a", "b"}, BarSeries{Name: "x", Values: vals})
	vals[0] = 100
	if b.Value(0, 0) != 1 {
		t.Error("SetData kept the slice")
	}
}

// TestBarChartManyCategories puts 200 categories in a narrow chart:
// labels are thinned and never overlap.
func TestBarChartManyCategories(t *testing.T) {
	var cats []string
	var vals []float64
	for i := range 200 {
		cats = append(cats, fmt.Sprintf("Category %d", i))
		vals = append(vals, float64(i%17))
	}
	for _, horiz := range []bool{false, true} {
		b := NewBarChart(cats, BarSeries{Name: "v", Values: vals})
		b.SetHorizontal(horiz)
		harness(t, b, 160, 200, widget.Light, 1)
		ax := &b.fr.bottom
		if horiz {
			ax = &b.fr.side
		}
		if len(ax.labels) == 0 || len(ax.labels) >= 200 {
			t.Errorf("horizontal %v: %d labels", horiz, len(ax.labels))
		}
		for i := 1; i < len(ax.labels); i++ {
			p, q := ax.labels[i-1], ax.labels[i]
			if !horiz && q.x < p.x+p.l.Width || horiz && q.y < p.y+p.l.Height {
				t.Errorf("horizontal %v: labels %q and %q overlap", horiz, p.l.Text, q.l.Text)
			}
		}
		for _, l := range ax.labels {
			if l.x < 0 || l.x+l.l.Width > 160.5 {
				t.Errorf("horizontal %v: label %q outside the chart at %v", horiz, l.l.Text, l.x)
			}
		}
	}
}

func TestBarChartHoverAndKeys(t *testing.T) {
	b := weekBars()
	var hov [][2]int
	b.OnHover = func(s, c int) { hov = append(hov, [2]int{s, c}) }
	var said []string
	b.sp.say = func(s string) { said = append(said, s) }
	b.SetLabel("Week")
	h := harness(t, b, 400, 240, widget.Light, 1)
	r := b.rects[0][1]
	h.Move(r.X+r.W/2, r.Y+r.H/2)
	if len(hov) != 1 || hov[0] != [2]int{0, 1} {
		t.Fatalf("hover %v", hov)
	}
	if s := b.tip.text(); s != "Tue\nSales: 19" {
		t.Errorf("tooltip %q", s)
	}
	h.Move(1, 1)
	if hov[len(hov)-1] != [2]int{-1, -1} {
		t.Errorf("hover not ended: %v", hov)
	}
	h.Find(a11y.RoleImage, "Week").Focus()
	h.Press(window.KeyRight, 0)
	h.Press(window.KeyRight, 0)
	h.Press(window.KeyRight, 0)
	if got := strings.Join(said, " | "); got != "Mon, Sales: 12 | Mon, Returns: -2 | Tue, Sales: 19" {
		t.Errorf("said %q", got)
	}
	h.Press(window.KeyEnd, 0)
	if last := hov[len(hov)-1]; last != [2]int{0, 6} {
		t.Errorf("End: %v", last)
	}
	h.Press(window.KeyRight, 0) // at the end: stays
	if last := hov[len(hov)-1]; last != [2]int{0, 6} {
		t.Errorf("past End: %v", last)
	}
	h.Press(window.KeyEscape, 0)
	if last := hov[len(hov)-1]; last != [2]int{-1, -1} {
		t.Errorf("Escape: %v", last)
	}
	b.SetHorizontal(true)
	h.Frame()
	if h.Press(window.KeyDown, 0); hov[len(hov)-1] != [2]int{0, 0} {
		t.Errorf("Down on horizontal bars: %v", hov[len(hov)-1])
	}
}

func TestBarChartTextAndAccess(t *testing.T) {
	b := weekBars()
	b.SetLabel("Week")
	h := harness(t, b, 400, 240, widget.Light, 1)
	want := "Bar chart, 7 categories, 2 series. Sales: highest Tue, 19; lowest Fri, 2. Returns: highest Fri, 4; lowest Tue, -3."
	if d := h.Find(a11y.RoleImage, "Week").Description(); d != want {
		t.Errorf("description %q", d)
	}
	if got := b.CopyText(); got != "category\tSales\tReturns\nMon\t12\t-2\nTue\t19\t-3\nWed\t3\t\nThu\t5\t-1\nFri\t2\t4\nSat\t3\t-2\nSun\t9\t\n" {
		t.Errorf("CopyText %q", got)
	}
	if s := NewBarChart(nil).Summary(); s != "Bar chart, no data." {
		t.Errorf("empty %q", s)
	}
	// Empty charts paint without panicking.
	h.Root().SetContent(widget.Column(NewBarChart(nil), NewBarChart([]string{"a"}), NewBarChart(nil, BarSeries{Name: "x"})))
	h.Frame()
}

// BenchmarkBarChartPaint paints 50 categories by 4 series.
func BenchmarkBarChartPaint(b *testing.B) {
	var cats []string
	series := make([]BarSeries, 4)
	for i := range 50 {
		cats = append(cats, fmt.Sprint("C", i))
		for s := range series {
			series[s].Values = append(series[s].Values, float64((i*7+s*3)%23))
		}
	}
	c := NewBarChart(cats, series...)
	h := harness(b, c, 1200, 400, widget.Light, 2)
	b.ResetTimer()
	for range b.N {
		c.Invalidate()
		h.Frame()
	}
}

// The tooltip of the bar under the pointer follows SetValue.
func TestBarTooltipFollowsSetValue(t *testing.T) {
	b := NewBarChart([]string{"A", "B"}, BarSeries{Name: "CPU", Values: []float64{10, 80}})
	h := harness(t, b, 400, 240, widget.Light, 1)
	r := b.rects[0][1]
	h.Move(r.X+r.W/2, r.Y+r.H-5)
	b.SetValue(0, 1, 30)
	h.Frame()
	if got := b.tip.text(); got != "B\nCPU: 30" || !tipShown(b) {
		t.Errorf("tooltip after SetValue: %q, shown %v", got, tipShown(b))
	}
	b.SetValue(0, 1, math.NaN())
	h.Frame()
	if tipShown(b) {
		t.Error("tooltip of a bar with no value is still shown")
	}
}
