// Command charts shows the widgets of package widget/chart on one
// dashboard: a live line chart of this program's own Go heap and
// goroutine count (sampled once a second, the last 60 seconds), a row
// of sparklines of the same series, a weekly bar chart, a gauge driven
// by a slider, and a donut. A switch flips light and dark, and Export
// PDF writes the dashboard to a new PDF file in the temporary directory
// through widget/pdfexport.
//
//	go run ./radui/examples/charts
//	go run ./radui/examples/charts -gpu   # drawn by the graphics card, where that works
//
// It is the program the 0.3 smoke items for radgo #40 run.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"runtime"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/chart"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
	"git.radon.win/radon/radgo/radui/window"
)

// data is what the dashboard shows; the charts of the window and of an
// exported PDF share it.
type data struct {
	heap, routines, gcs *chart.Series
	load                float64
}

// garbage is kept so the heap has something to show.
var garbage [][]byte

// sample appends one reading of the runtime's numbers, and makes some
// garbage so the lines move.
func (d *data) sample(now time.Time) {
	for range 1 + now.Second()%7 {
		garbage = append(garbage, make([]byte, 256<<10))
	}
	if len(garbage) > 40 {
		garbage = garbage[:0]
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	d.heap.AppendTime(now, float64(m.HeapAlloc)/(1<<20))
	d.routines.AppendTime(now, float64(runtime.NumGoroutine()))
	d.gcs.AppendTime(now, float64(m.NumGC))
}

var week = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

// dashboard builds the charts over d. load is the gauge's value; the
// slider, if set, drives it.
func dashboard(d *data, withSlider bool) widget.Widget {
	live := chart.NewLineChart(d.heap, d.routines)
	live.SetLabel("Heap and goroutines")
	live.SetXAxis(chart.Axis{Time: true, Span: 60})
	live.SetYAxis(chart.Axis{IncludeZero: true})
	live.SetArea(true)

	spark := func(s *chart.Series, title string) widget.Widget {
		l := chart.NewSparkline(s)
		l.SetLabel(title)
		l.SetSpan(60)
		return widget.Row(widget.WithSize(widget.NewLabel(title), 90, 0), l).WithGap(8)
	}
	sparks := widget.Column(
		spark(d.heap, "Heap MB"),
		spark(d.routines, "Goroutines"),
		spark(d.gcs, "GC cycles"),
	).WithGap(6)

	bars := chart.NewBarChart(week,
		chart.BarSeries{Name: "Builds", Values: []float64{12, 19, 14, 22, 17, 4, 2}},
		chart.BarSeries{Name: "Failures", Values: []float64{2, 3, 1, 5, 2, 0, 1}},
	)
	bars.SetLabel("Builds this week")
	bars.SetValueAxis(chart.Axis{Title: "Builds"})

	gauge := chart.NewGauge(0, 100, d.load)
	gauge.SetLabel("Load")
	gauge.SetThresholds([]chart.Threshold{
		{From: 70, Level: chart.LevelWarning, Label: "Busy"},
		{From: 90, Level: chart.LevelDanger, Label: "High"},
	})
	gaugeBox := widget.Column(gauge).WithGap(6)
	if withSlider {
		slider := widget.NewSlider(0, 100, d.load, func(v float64) {
			d.load = v
			gauge.SetValue(v)
		})
		slider.SetLabel("Load")
		gaugeBox.Add(slider)
	}

	donut := chart.NewDonut(
		chart.Slice{Label: "Rent", Value: 1200},
		chart.Slice{Label: "Food", Value: 450},
		chart.Slice{Label: "Travel", Value: 300},
		chart.Slice{Label: "Books", Value: 80},
		chart.Slice{Label: "Other bills", Value: 260},
	)
	donut.SetLabel("Spending")
	donut.SetCenterText("$2,290")
	donut.Shrink = 1 // narrower than its 280 in a window that is

	return widget.Column(
		widget.NewHeading("Live: this program"),
		widget.WithSize(live, 0, 240),
		sparks,
		widget.NewHeading("This week"),
		// Wrap: in a narrow window the charts go under each other.
		// Without it the bars get what the other two leave, down to
		// nothing.
		widget.Row(widget.Grow(bars, 1), gaugeBox, widget.WithSize(donut, 0, 180)).WithGap(16).WithWrap(true),
	).WithGap(10).WithPadding(widget.Pad(16))
}

// newData returns empty series that keep an hour of samples.
func newData() *data {
	return &data{
		heap:     chart.NewSeries("Heap (MB)", &chart.SeriesOptions{Capacity: 3600}),
		routines: chart.NewSeries("Goroutines", &chart.SeriesOptions{Capacity: 3600}),
		gcs:      chart.NewSeries("GC cycles", &chart.SeriesOptions{Capacity: 3600}),
		load:     42,
	}
}

// snapshot returns a copy of d with the series as they are now. The
// PDF export draws charts over it: a chart watches its series for as
// long as it has a Root, and the Root pdfexport makes is never taken
// down, so charts over the live series would stay in memory and be
// repainted at every sample.
func (d *data) snapshot() *data {
	c := newData()
	c.load = d.load
	for _, p := range [][2]*chart.Series{{d.heap, c.heap}, {d.routines, c.routines}, {d.gcs, c.gcs}} {
		n := p[0].Len()
		xs, ys := make([]float64, n), make([]float64, n)
		for i := range n {
			xs[i], ys[i] = p[0].At(i)
		}
		if err := p[1].SetPoints(xs, ys); err != nil {
			panic(err) // the live series are in order
		}
	}
	return c
}

// darkSwitch returns a switch that shows whether r's theme is dark. The
// window follows the system until the user works the switch.
func darkSwitch(r *widget.Root) *widget.Switch {
	dark := widget.NewSwitch("Dark", func(on bool) {
		r.SetFollowSystem(false)
		s := widget.Light
		if on {
			s = widget.Dark
		}
		r.SetTheme(r.Theme().WithScheme(s))
	})
	show := func(t *widget.Theme) { dark.SetOn(t.Scheme == widget.Dark) }
	show(r.Theme())
	r.OnThemeChange = show
	return dark
}

func main() {
	useCard := flag.Bool("gpu", false, "draw with the graphics card, where that works")
	flag.Parse()
	var card *gpu.Renderer // nil: the CPU draws
	if *useCard {
		card = gpu.New(gpu.Options{})
	}
	d := newData()
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Charts", Width: 1000, Height: 760, Renderer: card},
	}, func(r *widget.Root) widget.Widget {
		status := widget.NewLabel("")
		dark := darkSwitch(r)
		export := widget.NewButton("Export PDF", func() {
			f, err := os.CreateTemp("", "radgo-charts-*.pdf")
			path := ""
			if err == nil {
				path = f.Name()
				err = pdfexport.Write(f, dashboard(d.snapshot(), false), &pdfexport.Options{
					Theme: r.Theme().WithScheme(widget.Light),
					Info:  pdf.Info{Title: "radgo charts"},
				})
				if cerr := f.Close(); err == nil {
					err = cerr
				}
			}
			if err != nil {
				status.SetText("Export failed: " + err.Error())
				return
			}
			status.SetText("Wrote " + path)
		})
		bar := widget.Row(dark, export, widget.Grow(status, 1)).WithGap(12).WithPadding(widget.Pad(8))

		// Sample once a second on the UI goroutine. A sampler on another
		// goroutine would hand values over with r.Post.
		var tick func()
		tick = func() {
			d.sample(time.Now())
			r.After(time.Second, tick)
		}
		tick()
		return widget.Column(bar, widget.Grow(widget.NewScrollView(dashboard(d, true)), 1))
	})
	if err != nil {
		log.Fatal(err)
	}
}
