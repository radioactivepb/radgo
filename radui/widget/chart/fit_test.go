package chart

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

func inBox(r gfx.Rect, w, h float64) bool {
	const slack = 0.5
	return r.X >= -slack && r.Y >= -slack && r.X+r.W <= w+slack && r.Y+r.H <= h+slack
}

// In any box the ring stays visible and nothing of the donut leaves the
// box: the legend moves under the ring or is dropped (#174).
func TestDonutFits(t *testing.T) {
	var slices []Slice
	for i := range 8 {
		slices = append(slices, Slice{Label: fmt.Sprint("A long slice name ", i), Value: float64(i + 1)})
	}
	for _, n := range []int{5, 8} {
		for _, w := range []int{5, 40, 70, 100, 130, 160, 190, 220, 250, 280, 310, 340, 370, 400} {
			for h := 40; h <= 300; h += 20 {
				d := NewDonut(slices[:n]...)
				widgettest.New(t, d, &widgettest.Options{Width: w, Height: h})
				sz := d.Size()
				if want := min(64, sz.W-2*framePad, sz.H-2*framePad); 2*d.ro < want-0.5 {
					t.Errorf("%d slices in %dx%d: ring %v across, want %v", n, w, h, 2*d.ro, want)
				}
				for i, l := range d.legend {
					r := gfx.Rect{X: l.x, Y: l.y, W: l.l.Width, H: l.l.Height}
					if !inBox(r, sz.W, sz.H) || !inBox(d.swatch[i], sz.W, sz.H) {
						t.Errorf("%d slices in %dx%d: legend line %d at %v leaves the box", n, w, h, i, r)
						break
					}
				}
				// Keys step through the slices with or without a legend.
				if !d.ready() {
					t.Errorf("%d slices in %dx%d: not ready", n, w, h)
				}
				if t.Failed() {
					return
				}
			}
		}
	}
}

// A legend of many rows is dropped rather than squeeze the plot away,
// and no label leaves the box (#174).
func TestBarChartFits(t *testing.T) {
	var series []BarSeries
	for i := range 8 {
		series = append(series, BarSeries{Name: fmt.Sprint("A long series name ", i), Values: []float64{1, 2, 3}})
	}
	for _, horizontal := range []bool{false, true} {
		for _, w := range []int{40, 60, 100, 160, 330} {
			for _, h := range []int{100, 150, 240} {
				b := NewBarChart([]string{"Monday", "Tuesday", "Wednesday"}, series...)
				b.SetHorizontal(horizontal)
				widgettest.New(t, b, &widgettest.Options{Width: w, Height: h})
				f := &b.fr
				if f.plot.H < 40 || f.plot.W < float64(w)/3 || !inBox(f.plot, float64(w), float64(h)) {
					t.Errorf("horizontal %v, %dx%d: plot %v", horizontal, w, h, f.plot)
				}
				for _, list := range [][]placedText{f.legend, f.side.labels, f.bottom.labels} {
					for _, l := range list {
						r := gfx.Rect{X: l.x, Y: l.y, W: l.l.Width, H: l.l.Height}
						if !inBox(r, float64(w), float64(h)) {
							t.Errorf("horizontal %v, %dx%d: %q at %v leaves the box", horizontal, w, h, l.l.Text, r)
						}
					}
				}
			}
		}
	}
}
