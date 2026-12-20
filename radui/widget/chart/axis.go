package chart

import (
	"math"
	"strconv"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/number"
)

// Axis describes one axis of a chart. The zero Axis is a numeric axis
// whose range comes from the data, with labels and grid lines.
//
// Charts copy an Axis when it is set (LineChart.SetXAxis and the
// like), including the number.Options that Number points to, so
// changing the value afterwards changes nothing until it is set again.
type Axis struct {
	// Title is drawn beside the axis. Empty means none.
	Title string
	// Min and Max are the range when Fixed is set. A Fixed range with
	// Min >= Max, or with a bound that is not finite, is ignored.
	Min, Max float64
	// Fixed says to use Min and Max as the range. Otherwise the range
	// is the data's, widened to round tick values.
	Fixed bool
	// IncludeZero adds 0 to a range that comes from the data.
	IncludeZero bool
	// Time says the values are TimeX seconds. Ticks then fall on
	// calendar steps (1, 5, 15 and 30 seconds and minutes; 1, 3, 6 and
	// 12 hours; days, weeks, months and years) in Location, and labels
	// show the step's precision in the Root's locale. Values before
	// year 1 or after year 9999 are labelled as numbers.
	Time bool
	// Location is the time zone of a time axis. Nil means time.Local.
	Location *time.Location
	// Span, on an x axis, shows only the newest Span x units (seconds
	// on a time axis), ending at the newest point of any series: a
	// live chart that scrolls. Zero, a negative or a non-finite Span
	// shows all points. A Fixed range wins over Span.
	Span float64
	// Number formats numeric labels with intl/number in the Root's
	// locale. Nil means decimal with as many fraction digits as the
	// tick step needs, and compact notation ("12K") from 10,000 up.
	Number *number.Options
	// Format, if set, makes the labels of both kinds of axis, and the
	// values in tooltips and spoken text, in place of Number and the
	// time formats.
	Format func(v float64) string
	// NoGrid leaves out the grid lines across the plot for this axis.
	NoGrid bool
	// Hidden leaves out the axis line, ticks, labels and title. The
	// range still applies.
	Hidden bool
}

// copied returns a with its own copy of *a.Number.
func (a Axis) copied() Axis {
	if a.Number != nil {
		n := *a.Number
		a.Number = &n
	}
	return a
}

// fixedRange returns the axis's fixed range, and false when it has
// none that can be used.
func (a *Axis) fixedRange() (lo, hi float64, ok bool) {
	if !a.Fixed || !finite(a.Min) || !finite(a.Max) || a.Min >= a.Max {
		return 0, 0, false
	}
	return a.Min, a.Max, true
}

func (a *Axis) location() *time.Location {
	if a.Location != nil {
		return a.Location
	}
	return time.Local
}

// Bounds of the time axis: the x values of 0001-01-01 and 9999-12-31
// UTC, with a day to spare for time zones.
const (
	minTimeX = -62135596800 + 86400
	maxTimeX = 253402300799 - 86400
)

// timeOK reports whether lo and hi can be shown on a time axis.
func timeOK(lo, hi float64) bool { return lo >= minTimeX && hi <= maxTimeX }

// maxTicks is the most ticks on an axis.
const maxTicks = 12

// ticks is the result of tick placement: the range, the step, and the
// tick values in increasing order.
type ticks struct {
	lo, hi float64
	step   float64 // numeric step, or the time step's length in seconds
	unit   timeUnit
	vals   []float64
}

// niceStep returns the smallest step at or above rough that is 1, 2,
// 2.5 or 5 times a power of ten. rough must be positive and finite.
func niceStep(rough float64) float64 {
	e := math.Floor(math.Log10(rough))
	p := math.Pow(10, e)
	if p == 0 || math.IsInf(p, 0) {
		return rough
	}
	m := rough / p * (1 - 1e-9) // log10 and division round
	switch {
	case m <= 1:
		m = 1
	case m <= 2:
		m = 2
	case m <= 2.5:
		m = 2.5
	case m <= 5:
		m = 5
	default:
		m = 10
	}
	s := m * p
	if math.IsInf(s, 0) {
		return math.MaxFloat64
	}
	return s
}

// sanitize returns lo and hi as a usable range: both finite, lo <= hi.
// Infinite bounds become ±MaxFloat64; NaN gives 0 to 1.
func sanitize(lo, hi float64) (float64, float64) {
	if math.IsNaN(lo) || math.IsNaN(hi) {
		return 0, 1
	}
	lo = max(-math.MaxFloat64, min(math.MaxFloat64, lo))
	hi = max(-math.MaxFloat64, min(math.MaxFloat64, hi))
	if lo > hi {
		lo, hi = hi, lo
	}
	return lo, hi
}

// numTicks places at most n (2 to 12) numeric ticks over lo to hi, or
// 3 when a rounded range spans zero.
// When round is set the range widens to whole steps; otherwise the
// range is kept and the ticks are the multiples of the step inside it.
// A range of zero width (or too narrow for float64 to step through)
// becomes one step either side of its value.
func numTicks(lo, hi float64, n int, round bool) ticks {
	lo, hi = sanitize(lo, hi)
	n = max(2, min(maxTicks, n))
	if hi-lo <= max(math.Abs(lo), math.Abs(hi))*1e-12 || hi-lo < 1e-300 {
		c := tidy(lo/2 + hi/2)
		d := 1.0
		if c != 0 {
			d = niceStep(math.Abs(c) / 10)
		}
		lo, hi = sanitize(c-d, c+d)
		round = true
	}
	if round && lo < 0 && hi > 0 {
		n = max(n, 3) // rounded around zero there are always lo, 0 and hi
	}
	// Halves keep the span finite for ranges near ±MaxFloat64.
	step := niceStep((hi/2 - lo/2) * 2 / float64(n-1))
	if math.IsInf(step, 0) || step <= 0 {
		step = math.MaxFloat64
	}
	t := placeTicks(lo, hi, step, round)
	for range 16 {
		if len(t.vals) <= n || step == math.MaxFloat64 {
			break
		}
		step = niceStep(step * 1.01)
		t = placeTicks(lo, hi, step, round)
	}
	// A kept range narrower than the step may hold one tick or none
	// (0.05 to 0.95 with a step of 1): smaller steps while they keep
	// to n ticks, until two fit.
	for range 4 {
		if round || len(t.vals) >= 2 {
			break
		}
		s := placeTicks(lo, hi, prevNice(t.step), round)
		if len(s.vals) > n || s.step >= t.step {
			break
		}
		t = s
	}
	if len(t.vals) > n {
		t.vals = t.vals[:n]
	}
	return t
}

// placeTicks places ticks step apart over lo to hi (see numTicks), at
// most maxTicks of them.
func placeTicks(lo, hi, step float64, round bool) ticks {
	t := ticks{lo: lo, hi: hi, step: step}
	first := math.Ceil(lo/step-1e-9) * step
	if round {
		t.lo = math.Floor(lo/step+1e-9) * step
		t.hi = math.Ceil(hi/step-1e-9) * step
		if !finite(t.lo) {
			t.lo = lo
		}
		if !finite(t.hi) {
			t.hi = hi
		}
		t.lo, t.hi = tidy(t.lo), tidy(t.hi)
		first = t.lo
	}
	if !finite(first) {
		first = t.lo
	}
	for i := 0; i <= maxTicks+2; i++ {
		v := first + float64(i)*step
		if math.Abs(v) < step*1e-9 {
			v = 0 // no -0 or 1e-17 for zero
		}
		v = tidy(v)
		if !finite(v) || v > t.hi+step*1e-9 || len(t.vals) > 0 && v <= t.vals[len(t.vals)-1] {
			break
		}
		if v >= t.lo-step*1e-9 {
			t.vals = append(t.vals, min(max(v, t.lo), t.hi))
		}
	}
	if len(t.vals) > maxTicks {
		t.vals = t.vals[:maxTicks]
	}
	return t
}

// prevNice returns the nice step below step: 5 → 2.5 → 2 → 1 → 0.5.
func prevNice(step float64) float64 {
	p := math.Pow(10, math.Floor(math.Log10(step)))
	if p == 0 || !finite(p) {
		return step / 2
	}
	switch m := step / p; {
	case m > 4.9:
		return 2.5 * p
	case m > 2.4:
		return 2 * p
	case m > 1.9:
		return p
	default:
		return p / 2
	}
}

// tidy rounds v to 15 significant digits, so that 3 × 0.1 is 0.3.
func tidy(v float64) float64 {
	if !finite(v) || v == 0 {
		return v
	}
	r, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 15, 64), 64)
	if err != nil || !finite(r) {
		return v
	}
	return r
}

// timeUnit is the unit of a time step.
type timeUnit uint8

const (
	unitNone timeUnit = iota // numeric
	unitSecond
	unitMinute
	unitHour
	unitDay
	unitWeek
	unitMonth
	unitYear
	// Not tick units: how values are shown on time axes with long steps.
	unitDateTime // month, day, hour and minute
	unitDate     // year, month and day
)

// timeStep is one calendar step.
type timeStep struct {
	unit timeUnit
	n    int
	secs float64 // about how long it is
}

var timeSteps = []timeStep{
	{unitSecond, 1, 1}, {unitSecond, 5, 5}, {unitSecond, 15, 15}, {unitSecond, 30, 30},
	{unitMinute, 1, 60}, {unitMinute, 5, 300}, {unitMinute, 15, 900}, {unitMinute, 30, 1800},
	{unitHour, 1, 3600}, {unitHour, 3, 3 * 3600}, {unitHour, 6, 6 * 3600}, {unitHour, 12, 12 * 3600},
	{unitDay, 1, 86400}, {unitWeek, 1, 7 * 86400}, {unitMonth, 1, 30.44 * 86400}, {unitMonth, 2, 60.9 * 86400},
	{unitMonth, 3, 91.3 * 86400}, {unitMonth, 6, 182.6 * 86400},
	{unitYear, 1, 365.25 * 86400},
}

// timeTicks places at most n calendar ticks over lo to hi (TimeX
// seconds) in loc. When round is set the range widens to whole steps.
// Ranges outside the years 1 to 9999 get numeric ticks.
func timeTicks(lo, hi float64, n int, round bool, loc *time.Location) ticks {
	lo, hi = sanitize(lo, hi)
	n = max(2, min(maxTicks, n))
	if !timeOK(lo, hi) {
		return numTicks(lo, hi, n, round)
	}
	if hi-lo < 1 {
		c := math.Floor(lo/2 + hi/2)
		lo, hi = c-1, c+2
		round = true
	}
	span := hi - lo
	st := timeSteps[len(timeSteps)-1]
	for _, s := range timeSteps {
		if span/s.secs <= float64(n-1) {
			st = s
			break
		}
	}
	if st.unit == unitYear {
		k := niceStep(max(1, span/st.secs/float64(n-1)))
		if k == 2.5 {
			k = 5
		}
		st.n = int(min(k, 5000))
		st.secs *= float64(st.n)
	}
	for range 4 {
		t := ticks{lo: lo, hi: hi, step: st.secs, unit: st.unit}
		start := floorTime(XTime(lo), st, loc)
		if round {
			t.lo = TimeX(start)
			end := floorTime(XTime(hi), st, loc)
			if TimeX(end) < hi {
				end = nextTime(end, st, loc)
			}
			t.hi = TimeX(end)
		} else if TimeX(start) < lo {
			start = nextTime(start, st, loc)
		}
		for v := start; len(t.vals) <= n+2; v = nextTime(v, st, loc) {
			x := TimeX(v)
			if x < minTimeX {
				continue // a step of 2000 years floors to year 0
			}
			if x > t.hi || x > maxTimeX {
				break
			}
			t.vals = append(t.vals, x)
		}
		if len(t.vals) <= n {
			return t
		}
		// Calendar months and DST make counts uneven: one step up.
		st.n *= 2
		st.secs *= 2
	}
	return numTicks(lo, hi, n, round)
}

// floorTime returns the last step boundary at or before t, in loc.
func floorTime(t time.Time, st timeStep, loc *time.Location) time.Time {
	t = t.In(loc)
	y, mo, d := t.Date()
	h, mi, s := t.Clock()
	switch st.unit {
	case unitSecond:
		return time.Date(y, mo, d, h, mi, s-s%st.n, 0, loc)
	case unitMinute:
		return time.Date(y, mo, d, h, mi-mi%st.n, 0, 0, loc)
	case unitHour:
		return time.Date(y, mo, d, h-h%st.n, 0, 0, 0, loc)
	case unitDay:
		return time.Date(y, mo, d, 0, 0, 0, 0, loc)
	case unitWeek: // weeks start on Monday (ISO 8601)
		back := (int(t.Weekday()) + 6) % 7
		return time.Date(y, mo, d-back, 0, 0, 0, 0, loc)
	case unitMonth:
		m := int(mo) - 1
		return time.Date(y, time.Month(m-m%st.n+1), 1, 0, 0, 0, 0, loc)
	default: // years
		yy := y - ((y%st.n)+st.n)%st.n
		return time.Date(yy, 1, 1, 0, 0, 0, 0, loc)
	}
}

// nextTime returns the step boundary after t, in loc. Seconds and
// minutes add real time; hours and longer steps add wall-clock time,
// so days start at midnight across daylight saving changes. The result
// is always later than t.
func nextTime(t time.Time, st timeStep, loc *time.Location) time.Time {
	t = t.In(loc)
	var n time.Time
	switch st.unit {
	case unitSecond:
		n = t.Add(time.Duration(st.n) * time.Second)
	case unitMinute:
		n = t.Add(time.Duration(st.n) * time.Minute)
	case unitHour:
		y, mo, d := t.Date()
		n = time.Date(y, mo, d, t.Hour()+st.n, 0, 0, 0, loc)
	case unitDay:
		n = t.AddDate(0, 0, st.n)
	case unitWeek:
		n = t.AddDate(0, 0, 7*st.n)
	case unitMonth:
		y, mo, _ := t.Date()
		n = time.Date(y, mo+time.Month(st.n), 1, 0, 0, 0, 0, loc)
	default:
		n = time.Date(t.Year()+st.n, 1, 1, 0, 0, 0, 0, loc)
	}
	if !n.After(t) {
		n = t.Add(time.Duration(st.secs * float64(time.Second)))
	}
	return n
}
