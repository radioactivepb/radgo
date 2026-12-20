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
