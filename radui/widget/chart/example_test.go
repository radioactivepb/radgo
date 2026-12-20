package chart_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radui/widget/chart"
)

// A Series keeps its newest points up to its capacity.
func ExampleSeries() {
	s := chart.NewSeries("Requests", &chart.SeriesOptions{Capacity: 3})
	start := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	for i, v := range []float64{12, 15, 9, 20} {
		s.AppendTime(start.Add(time.Duration(i)*time.Second), v)
	}
	fmt.Println(s.Append(chart.TimeX(start), 1)) // older than the newest: refused
	for i := range s.Len() {
		x, y := s.At(i)
		fmt.Println(chart.XTime(x).UTC().Format(time.TimeOnly), y)
	}
	// Output:
	// false
	// 09:00:01 15
	// 09:00:02 9
	// 09:00:03 20
}

// A live chart of the last minute: a sampler on another goroutine
// hands each value to the UI goroutine with Root.Post.
func ExampleLineChart() {
	cpu := chart.NewSeries("CPU", nil)
	mem := chart.NewSeries("Memory", nil)
	c := chart.NewLineChart(cpu, mem)
	c.SetLabel("Load")
	c.SetXAxis(chart.Axis{Time: true, Span: 60, Location: time.UTC})
	c.SetYAxis(chart.Axis{Title: "Percent", Fixed: true, Min: 0, Max: 100})
	c.SetArea(true)

	sample := func(now time.Time, cpuPct, memPct float64) {
		cpu.AppendTime(now, cpuPct)
		mem.AppendTime(now, memPct)
	}
	// In an app: root.Post(func() { sample(time.Now(), readCPU(), readMem()) })
	sample(time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC), 12, 40)
	sample(time.Date(2026, 12, 20, 9, 0, 1, 0, time.UTC), 30, 41)
	fmt.Print(c.CopyText())
	// Output:
	// x	CPU	Memory
	// 2026-12-20T09:00:00Z	12	40
	// 2026-12-20T09:00:01Z	30	41
}

// A sparkline of the same series in a table cell or a status bar.
func ExampleSparkline() {
	s := chart.NewSeries("Requests", &chart.SeriesOptions{Capacity: 120})
	l := chart.NewSparkline(s)
	l.SetArea(true)
	l.SetLabel("Requests per second")
	_ = l // add it to a layout
}

// A weekly bar chart, stacked, with a live update of one bar.
func ExampleBarChart() {
	b := chart.NewBarChart([]string{"Mon", "Tue", "Wed"},
		chart.BarSeries{Name: "Done", Values: []float64{5, 8, 2}},
		chart.BarSeries{Name: "Failed", Values: []float64{1, 0, 3}},
	)
	b.SetLabel("Jobs this week")
	b.SetStacked(true)
	b.SetValue(0, 2, 4) // Wednesday: one more job done
	fmt.Print(b.CopyText())
	// Output:
	// category	Done	Failed
	// Mon	5	1
	// Tue	8	0
	// Wed	4	3
}

// A gauge with levels that change its colour and add a word.
func ExampleGauge() {
	g := chart.NewGauge(0, 100, 42)
	g.SetLabel("CPU")
	g.SetThresholds([]chart.Threshold{
		{From: 70, Level: chart.LevelWarning, Label: "Busy"},
		{From: 90, Level: chart.LevelDanger, Label: "High"},
	})
	g.SetValue(95) // red, with "High" under the value
	fmt.Println(g.Value())
	// Output: 95
}

// A donut folds slices past MaxSlices into "Other".
func ExampleDonut() {
	d := chart.NewDonut(
		chart.Slice{Label: "Rent", Value: 1200},
		chart.Slice{Label: "Food", Value: 450},
		chart.Slice{Label: "Travel", Value: 150},
	)
	d.SetLabel("Spending")
	d.SetCenterText("$1,800")
	for _, s := range d.Shown() {
		fmt.Println(s.Label, s.Value)
	}
	// Output:
	// Rent 1200
	// Food 450
	// Travel 150
}
