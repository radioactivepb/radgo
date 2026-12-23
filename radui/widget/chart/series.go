package chart

import (
	"errors"
	"math"
	"sort"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Limits of a Series.
const (
	// DefaultCapacity is how many points a Series keeps when
	// SeriesOptions.Capacity is zero or negative.
	DefaultCapacity = 10_000
	// MaxCapacity is the most points a Series keeps; a larger
	// SeriesOptions.Capacity is cut to it. It is 16 MiB of points.
	MaxCapacity = 1 << 20
)

// Errors of Series.SetPoints.
var (
	// ErrLength is returned when xs and ys differ in length.
	ErrLength = errors.New("chart: xs and ys differ in length")
	// ErrOrder is returned when an x is less than the one before it,
	// or is not finite.
	ErrOrder = errors.New("chart: x values must not decrease")
)

// TimeX returns t as an x value: seconds since the Unix epoch, to the
// microsecond. Use it with an Axis whose Time field is set. XTime is
// its inverse.
func TimeX(t time.Time) float64 {
	return float64(t.Unix()) + float64(t.Nanosecond()/1000)/1e6
}

// XTime returns the time of x value x (seconds since the Unix epoch),
// rounded to the microsecond. It is the inverse of TimeX. An x that is
// not finite gives the zero Time.
func XTime(x float64) time.Time {
	if math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > 1<<62 {
		return time.Time{}
	}
	s := math.Floor(x)
	us := math.Round((x - s) * 1e6)
	return time.Unix(int64(s), int64(us)*1000)
}

// SeriesOptions configure a Series. A nil *SeriesOptions means the
// zero SeriesOptions.
type SeriesOptions struct {
	// Color is the series colour. Zero means a palette colour, given
	// the first time the series is added to a chart (the first palette
	// slot no other series of that chart holds) and kept for the life
	// of the series, so a series keeps its colour as others come and
	// go. A series added when all eight slots are taken is drawn in the
	// theme's TextMuted colour.
	Color gfx.Color
	// Capacity is how many points the series keeps; older points are
	// dropped. Zero or negative means DefaultCapacity; values over
	// MaxCapacity mean MaxCapacity.
	Capacity int
}

// Series is a named, bounded sequence of (x, y) points in
// non-decreasing x order. One Series may be shown by several charts at
// once; each repaints when it changes. Memory grows with the points
// held, up to the capacity.
//
// Use NewSeries. A Series is not safe for concurrent use: change it on
// the UI goroutine (widget.Root.Post hands values over).
type Series struct {
	name  string
	color gfx.Color
	slot  int // palette slot, -1 for none yet
	cap   int

	// xs and ys hold the points as a ring: point i is at (head+i) %
	// len(xs). While the series is under capacity, head is 0 and the
	// slices grow by append.
	xs, ys []float64
	head   int

	watchers []*watcher
}

type watcher struct{ f func() }

// NewSeries returns an empty series called name. opt may be nil.
func NewSeries(name string, opt *SeriesOptions) *Series {
	var o SeriesOptions
	if opt != nil {
		o = *opt
	}
	c := o.Capacity
	if c <= 0 {
		c = DefaultCapacity
	}
	c = min(c, MaxCapacity)
	return &Series{name: name, color: o.Color, slot: -1, cap: c}
}

// Name returns the series' name, as legends, tooltips and screen
// readers show it.
func (s *Series) Name() string { return s.name }

// SetName changes the series' name.
func (s *Series) SetName(name string) {
	if s.name != name {
		s.name = name
		s.changed()
	}
}

// Capacity returns how many points the series keeps.
func (s *Series) Capacity() int { return s.cap }

// Len returns the number of points held.
func (s *Series) Len() int { return len(s.xs) }

// At returns point i, counting from 0 at the oldest. It panics if i is
// out of range.
func (s *Series) At(i int) (x, y float64) {
	if i < 0 || i >= len(s.xs) {
		panic("chart: Series.At index out of range")
	}
	j := s.index(i)
	return s.xs[j], s.ys[j]
}

func (s *Series) index(i int) int {
	j := s.head + i
	if j >= len(s.xs) {
		j -= len(s.xs)
	}
	return j
}

// Last returns the newest point, and false when the series is empty.
func (s *Series) Last() (x, y float64, ok bool) {
	if len(s.xs) == 0 {
		return 0, 0, false
	}
	x, y = s.At(len(s.xs) - 1)
	return x, y, true
}

// Append adds a point after the newest, dropping the oldest when the
// series is full. It returns false, and adds nothing, when x is not
// finite or is less than the newest x (a clock that stepped back). A
// NaN or infinite y is kept, and drawn as a gap.
func (s *Series) Append(x, y float64) bool {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return false
	}
	if lx, _, ok := s.Last(); ok && x < lx {
		return false
	}
	if len(s.xs) < s.cap {
		s.xs = append(s.xs, x)
		s.ys = append(s.ys, y)
	} else {
		s.xs[s.head], s.ys[s.head] = x, y
		s.head++
		if s.head == len(s.xs) {
			s.head = 0
		}
	}
	s.changed()
	return true
}

// AppendTime is Append(TimeX(t), y).
func (s *Series) AppendTime(t time.Time, y float64) bool { return s.Append(TimeX(t), y) }

// SetPoints replaces all points with copies of xs and ys, keeping the
// newest Capacity of them. It returns ErrLength or ErrOrder, and
// changes nothing, when the lengths differ, an x is not finite, or the
// xs decrease anywhere. It does not keep xs or ys.
func (s *Series) SetPoints(xs, ys []float64) error {
	if len(xs) != len(ys) {
		return ErrLength
	}
	for i, x := range xs {
		if math.IsNaN(x) || math.IsInf(x, 0) || i > 0 && x < xs[i-1] {
			return ErrOrder
		}
	}
	if n := len(xs); n > s.cap {
		xs, ys = xs[n-s.cap:], ys[n-s.cap:]
	}
	s.xs = append(s.xs[:0:0], xs...)
	s.ys = append(s.ys[:0:0], ys...)
	s.head = 0
	s.changed()
	return nil
}

// Clear removes every point.
func (s *Series) Clear() {
	if len(s.xs) == 0 {
		return
	}
	s.xs, s.ys, s.head = nil, nil, 0
	s.changed()
}

// search returns the index of the first point with x >= v (Len when
// there is none).
func (s *Series) search(v float64) int {
	return sort.Search(len(s.xs), func(i int) bool { return s.xs[s.index(i)] >= v })
}

// searchAfter returns the index of the first point with x > v (Len
// when there is none).
func (s *Series) searchAfter(v float64) int {
	return sort.Search(len(s.xs), func(i int) bool { return s.xs[s.index(i)] > v })
}

// nearestIn returns the index in [i0, i1) of the point whose x is
// nearest v, or -1 when the range is empty. Of two equally near, the
// older wins.
func (s *Series) nearestIn(v float64, i0, i1 int) int {
	i0, i1 = max(0, i0), min(len(s.xs), i1)
	if i0 >= i1 {
		return -1
	}
	i := max(i0, min(i1-1, s.search(v)))
	if i > i0 {
		xa, _ := s.At(i - 1)
		xb, _ := s.At(i)
		if v-xa <= xb-v {
			return i - 1
		}
	}
	return i
}

// nearest returns the index of the point whose x is nearest v, or -1
// for an empty series. Of two equally near, the older wins.
func (s *Series) nearest(v float64) int {
	n := len(s.xs)
	if n == 0 {
		return -1
	}
	i := s.search(v)
	if i == n {
		return n - 1
	}
	if i > 0 {
		xa, _ := s.At(i - 1)
		xb, _ := s.At(i)
		if v-xa <= xb-v {
			return i - 1
		}
	}
	return i
}

// yRange returns the smallest and largest finite y of points [i0, i1),
// and false when there is none.
func (s *Series) yRange(i0, i1 int) (lo, hi float64, ok bool) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for i := i0; i < i1; i++ {
		y := s.ys[s.index(i)]
		if math.IsNaN(y) || math.IsInf(y, 0) {
			continue
		}
		lo, hi, ok = min(lo, y), max(hi, y), true
	}
	return lo, hi, ok
}

// watch calls f after every change to the series until cancel is
// called. Charts watch the series they show while they are in a tree.
func (s *Series) watch(f func()) (cancel func()) {
	w := &watcher{f}
	s.watchers = append(s.watchers, w)
	return func() {
		for i, x := range s.watchers {
			if x == w {
				s.watchers = append(s.watchers[:i:i], s.watchers[i+1:]...)
				return
			}
		}
	}
}

func (s *Series) changed() {
	if len(s.watchers) == 0 {
		return
	}
	// A watcher may cancel itself or others: call each one of a copy.
	for _, w := range append([]*watcher(nil), s.watchers...) {
		w.f()
	}
}

// colorIn returns the series' colour in palette p, or fallback when it
// has neither a colour nor a slot.
func (s *Series) colorIn(p *Palette, fallback gfx.Color) gfx.Color {
	if s.color != (gfx.Color{}) {
		return s.color
	}
	if s.slot >= 0 && s.slot < len(p) {
		return p[s.slot]
	}
	return fallback
}

// takeSlot gives s the first palette slot that none of others holds,
// if it has no colour and no slot yet.
func (s *Series) takeSlot(others []*Series) {
	if s.color != (gfx.Color{}) || s.slot >= 0 {
		return
	}
	var used [len(Palette{})]bool
	for _, o := range others {
		if o != s && o.color == (gfx.Color{}) && o.slot >= 0 && o.slot < len(used) {
			used[o.slot] = true
		}
	}
	for i, u := range used {
		if !u {
			s.slot = i
			return
		}
	}
}
