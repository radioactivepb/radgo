package chart

import (
	"errors"
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

func points(s *Series) (xs, ys []float64) {
	for i := range s.Len() {
		x, y := s.At(i)
		xs, ys = append(xs, x), append(ys, y)
	}
	return
}

func TestSeriesRing(t *testing.T) {
	s := NewSeries("a", &SeriesOptions{Capacity: 3})
	if s.Capacity() != 3 || s.Len() != 0 {
		t.Fatalf("new: cap %d len %d", s.Capacity(), s.Len())
	}
	if _, _, ok := s.Last(); ok {
		t.Error("Last of empty series is ok")
	}
	for i := range 5 {
		if !s.Append(float64(i), float64(10*i)) {
			t.Fatalf("Append %d refused", i)
		}
	}
	xs, ys := points(s)
	if len(xs) != 3 || xs[0] != 2 || xs[2] != 4 || ys[0] != 20 || ys[2] != 40 {
		t.Errorf("after 5 appends: %v %v", xs, ys)
	}
	if x, y, ok := s.Last(); !ok || x != 4 || y != 40 {
		t.Errorf("Last %v %v %v", x, y, ok)
	}
	if s.Append(3, 0) || s.Append(math.NaN(), 0) || s.Append(math.Inf(1), 0) {
		t.Error("bad x accepted")
	}
	if !s.Append(4, math.NaN()) || !s.Append(5, math.Inf(-1)) {
		t.Error("equal x or bad y refused")
	}
	if xs, _ := points(s); xs[0] != 4 || xs[2] != 5 {
		t.Errorf("ring order %v", xs)
	}
	s.Clear()
	if s.Len() != 0 {
		t.Error("Clear left points")
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("At out of range did not panic")
			}
		}()
		s.At(0)
	}()
}

func TestSeriesCapacityLimits(t *testing.T) {
	if c := NewSeries("", nil).Capacity(); c != DefaultCapacity {
		t.Errorf("default capacity %d", c)
	}
	if c := NewSeries("", &SeriesOptions{Capacity: MaxCapacity * 4}).Capacity(); c != MaxCapacity {
		t.Errorf("huge capacity %d", c)
	}
	if c := NewSeries("", &SeriesOptions{Capacity: -5}).Capacity(); c != DefaultCapacity {
		t.Errorf("negative capacity %d", c)
	}
}

func TestSeriesSetPoints(t *testing.T) {
	s := NewSeries("a", &SeriesOptions{Capacity: 4})
	s.Append(100, 1)
	calls := 0
	cancel := s.watch(func() { calls++ })
	if err := s.SetPoints([]float64{1, 2}, []float64{1}); !errors.Is(err, ErrLength) {
		t.Errorf("lengths: %v", err)
	}
	if err := s.SetPoints([]float64{1, 3, 2}, []float64{1, 2, 3}); !errors.Is(err, ErrOrder) {
		t.Errorf("order: %v", err)
	}
	if err := s.SetPoints([]float64{1, math.NaN()}, []float64{1, 2}); !errors.Is(err, ErrOrder) {
		t.Errorf("NaN x: %v", err)
	}
	if calls != 0 || s.Len() != 1 {
		t.Errorf("refused input changed the series: %d calls, len %d", calls, s.Len())
	}
	in := []float64{1, 2, 2, 3, 4, 5}
	if err := s.SetPoints(in, in); err != nil {
		t.Fatal(err)
	}
	in[5] = 99 // not kept
	xs, _ := points(s)
	if len(xs) != 4 || xs[0] != 2 || xs[3] != 5 || calls != 1 {
		t.Errorf("SetPoints kept %v, %d calls", xs, calls)
	}
	s.Append(6, 6)
	if xs, _ := points(s); xs[0] != 3 || xs[3] != 6 || len(xs) != 4 {
		t.Errorf("append after SetPoints: %v", xs)
	}
	cancel()
	s.Append(7, 7)
	if calls != 2 {
		t.Errorf("calls after cancel %d", calls)
	}
}

func TestSeriesWatchCancelInCallback(t *testing.T) {
	s := NewSeries("a", nil)
	var c1, c2 func()
	n1, n2 := 0, 0
	c1 = s.watch(func() { n1++; c1() })
	c2 = s.watch(func() { n2++ })
	s.Append(1, 1)
	s.Append(2, 2)
	c2()
	s.Append(3, 3)
	if n1 != 1 || n2 != 2 || len(s.watchers) != 0 {
		t.Errorf("n1 %d n2 %d watchers %d", n1, n2, len(s.watchers))
	}
	s.SetName("b")
	if s.Name() != "b" {
		t.Error(s.Name())
	}
}

func TestSeriesNearestAndSearch(t *testing.T) {
	s := NewSeries("a", &SeriesOptions{Capacity: 4})
	if s.nearest(1) != -1 {
		t.Error("nearest in empty series")
	}
	for _, x := range []float64{0, 1, 2, 3, 4, 6} { // keeps 2, 3, 4, 6
		s.Append(x, x)
	}
	for _, c := range []struct {
		v    float64
		want int
	}{{-10, 0}, {2.4, 0}, {2.5, 0}, {2.6, 1}, {5, 2}, {5.1, 3}, {100, 3}} {
		if got := s.nearest(c.v); got != c.want {
			t.Errorf("nearest(%v) = %d, want %d", c.v, got, c.want)
		}
	}
	if i := s.search(4); i != 2 {
		t.Errorf("search(4) = %d", i)
	}
	if lo, hi, ok := s.yRange(0, 4); !ok || lo != 2 || hi != 6 {
		t.Errorf("yRange %v %v %v", lo, hi, ok)
	}
}

func TestTimeX(t *testing.T) {
	tm := time.Date(2026, 12, 20, 15, 4, 5, 123456789, time.UTC)
	x := TimeX(tm)
	if got := XTime(x); !got.Equal(tm.Truncate(time.Microsecond)) {
		t.Errorf("XTime(TimeX) = %v", got)
	}
	if !XTime(math.NaN()).IsZero() || !XTime(math.Inf(1)).IsZero() {
		t.Error("XTime of bad x is not zero")
	}
	neg := time.Date(1960, 1, 1, 0, 0, 0, 500000000, time.UTC)
	if got := XTime(TimeX(neg)); !got.Equal(neg) {
		t.Errorf("before 1970: %v", got)
	}
}

func TestSeriesSlots(t *testing.T) {
	a, b, c := NewSeries("a", nil), NewSeries("b", nil), NewSeries("c", &SeriesOptions{Color: gfx.RGB(1, 2, 3)})
	a.takeSlot(nil)
	b.takeSlot([]*Series{a, b})
	c.takeSlot([]*Series{a, b})
	if a.slot != 0 || b.slot != 1 || c.slot != -1 {
		t.Errorf("slots %d %d %d", a.slot, b.slot, c.slot)
	}
	// a leaves; a new series takes its slot, b keeps its own.
	d := NewSeries("d", nil)
	d.takeSlot([]*Series{b, c})
	if d.slot != 0 || b.colorIn(&LightPalette, gfx.Color{}) != LightPalette[1] {
		t.Errorf("d slot %d", d.slot)
	}
	if c.colorIn(&LightPalette, gfx.Color{}) != gfx.RGB(1, 2, 3) {
		t.Error("own colour not used")
	}
	var full []*Series
	for range 8 {
		s := NewSeries("", nil)
		s.takeSlot(full)
		full = append(full, s)
	}
	n := NewSeries("ninth", nil)
	n.takeSlot(full)
	muted := gfx.RGB(9, 9, 9)
	if n.slot != -1 || n.colorIn(&LightPalette, muted) != muted {
		t.Errorf("ninth series slot %d", n.slot)
	}
}
