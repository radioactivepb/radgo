package gfx

import (
	"math"
	"runtime"
	"testing"
)

func dashedLine(st StrokeStyle, scale float64) *Surface {
	s := NewSurface(200, 10)
	s.Scale(scale, scale)
	var p Path
	p.MoveTo(0, 5/scale)
	p.LineTo(200/scale, 5/scale)
	s.Stroke(&p, st, RGB(0, 0, 0))
	return s
}

// onRuns returns the covered runs along row y as [start, end) pairs.
func onRuns(s *Surface, y int) [][2]int {
	var runs [][2]int
	for x := 0; x < s.W; x++ {
		if alphaAt(s, x, y) > 127 {
			if len(runs) == 0 || runs[len(runs)-1][1] != x {
				runs = append(runs, [2]int{x, x + 1})
			} else {
				runs[len(runs)-1][1]++
			}
		}
	}
	return runs
}

func TestDash(t *testing.T) {
	for _, c := range []struct {
		name  string
		st    StrokeStyle
		scale float64
		first [][2]int
	}{
		{"even", StrokeStyle{Width: 2, Dash: []float64{10, 10}}, 1, [][2]int{{0, 10}, {20, 30}, {40, 50}}},
		{"odd repeats", StrokeStyle{Width: 2, Dash: []float64{10}}, 1, [][2]int{{0, 10}, {20, 30}, {40, 50}}},
		{"three", StrokeStyle{Width: 2, Dash: []float64{6, 2, 4}}, 1, [][2]int{{0, 6}, {8, 12}, {18, 20}, {24, 30}}},
		{"offset", StrokeStyle{Width: 2, Dash: []float64{10, 10}, DashOffset: 5}, 1, [][2]int{{0, 5}, {15, 25}}},
		{"negative offset", StrokeStyle{Width: 2, Dash: []float64{10, 10}, DashOffset: -5}, 1, [][2]int{{5, 15}, {25, 35}}},
		{"square caps", StrokeStyle{Width: 2, Cap: SquareCap, Dash: []float64{10, 10}}, 1, [][2]int{{0, 11}, {19, 31}}},
		{"scaled", StrokeStyle{Width: 1, Dash: []float64{5, 5}}, 2, [][2]int{{0, 10}, {20, 30}}},
	} {
		got := onRuns(dashedLine(c.st, c.scale), 5)
		if len(got) < len(c.first) {
			t.Errorf("%s: runs %v", c.name, got)
			continue
		}
		for i, r := range c.first {
			if got[i] != r {
				t.Errorf("%s: runs %v, want to start %v", c.name, got[:len(c.first)], c.first)
				break
			}
		}
	}
	// Patterns the canvas ignores draw solid lines; so does a pattern
	// that would make too many dashes.
	for _, d := range [][]float64{nil, {0, 0}, {5, -1}, {math.NaN(), 3}, {math.Inf(1), 2}, {1e-9}} {
		if got := onRuns(dashedLine(StrokeStyle{Width: 2, Dash: d}, 1), 5); len(got) != 1 || got[0] != [2]int{0, 200} {
			t.Errorf("dash %v: runs %v, want solid", d, got)
		}
	}
	// Zero-length dashes with round caps are dots.
	s := dashedLine(StrokeStyle{Width: 4, Cap: RoundCap, Dash: []float64{0, 20}}, 1)
	if got := onRuns(s, 5); len(got) != 10 || got[0] != [2]int{0, 2} || got[1] != [2]int{18, 22} {
		t.Errorf("dots: runs %v", got)
	}
}

// The pattern runs on around corners of a closed path, and restarts at
// each subpath.
func TestDashClosedAndSubpaths(t *testing.T) {
	s := NewSurface(40, 40)
	var p Path
	p.Rect(Rect{X: 5, Y: 5, W: 20, H: 20})
	s.Stroke(&p, StrokeStyle{Width: 2, Dash: []float64{15, 10}}, RGB(0, 0, 0))
	// Top edge: on 5..20, off 20..25(+); right edge from y=5: off until
	// y=10, then on 10..25.
	if alphaAt(s, 10, 5) < 200 || alphaAt(s, 22, 5) > 50 {
		t.Error("top edge dash wrong")
	}
	if alphaAt(s, 25, 7) > 50 || alphaAt(s, 25, 15) < 200 {
		t.Error("dash did not continue round the corner")
	}
	s = NewSurface(40, 20)
	var q Path
	q.MoveTo(0, 5)
	q.LineTo(15, 5)
	q.MoveTo(0, 15)
	q.LineTo(15, 15)
	s.Stroke(&q, StrokeStyle{Width: 2, Dash: []float64{10, 10}}, RGB(0, 0, 0))
	if a, b := onRuns(s, 5), onRuns(s, 15); len(a) != 1 || len(b) != 1 || a[0] != b[0] {
		t.Errorf("subpaths dashed differently: %v %v", a, b)
	}
}

// TestStrokeManyRoundCapsMemory strokes the largest dash count allowed
// with wide round caps. Every cap is a circle of hundreds of points, which
// used to take three quarters of a gigabyte for this stroke.
func TestStrokeManyRoundCapsMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates")
	}
	s := NewSurface(200, 200)
	var p Path
	p.MoveTo(0, 100).LineTo(2.6e5, 100)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	s.Stroke(&p, StrokeStyle{Width: 1000, Cap: RoundCap, Dash: []float64{1, 1}}, RGB(1, 2, 3))
	runtime.ReadMemStats(&after)
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 400 {
		t.Errorf("stroke allocated %d MB", mb)
	}
	if s.Pixel(100, 100).A == 0 {
		t.Error("nothing drawn")
	}
}
