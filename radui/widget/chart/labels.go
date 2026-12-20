package chart

import (
	"math"
	"strconv"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/datetime"
	"git.radon.win/radon/radgo/radlib/intl/number"
)

// labeler makes axis labels and tooltip values in one locale. It keeps
// the formatters it made until the locale changes. Charts own one each
// and call setLocale with the Root's locale before every layout.
type labeler struct {
	tag    string
	nums   map[numKey]*number.Formatter
	custom map[*number.Options]*number.Formatter
	dates  map[timeUnit]*datetime.Formatter
}

// numKey names a default number format: compact or not, and the
// digits.
type numKey struct {
	compact bool
	digits  int  // fraction digits, or significant digits when compact
	trim    bool // no trailing fraction zeros: digits is the most
}

// setLocale switches to locale tag, dropping the formatters when it
// changes.
func (l *labeler) setLocale(tag string) {
	if tag == "" {
		tag = "en-US"
	}
	if tag != l.tag {
		l.tag, l.nums, l.custom, l.dates = tag, nil, nil, nil
	}
}

// valueStep is the step to format values of the range lo to hi with:
// a tenth of the range, or of the values' size when the range is flat,
// so 0.25 to 0.25 reads "0.25", not "0".
func valueStep(lo, hi float64) float64 {
	if d := (hi - lo) / 10; d > 0 && finite(d) {
		return d
	}
	if m := max(math.Abs(lo), math.Abs(hi)) / 100; m > 0 && finite(m) {
		return m
	}
	return 1
}

// fracDigits is how many fraction digits labels need to tell multiples
// of step apart: 0 for steps of 1 and up, 1 for 0.5, 2 for 0.25.
func fracDigits(step float64) int {
	if !(step > 0) || step >= 1 || !finite(step) {
		return 0
	}
	d := 0
	for v := step; d < 20 && math.Abs(v-math.Round(v)) > v*1e-9; v *= 10 {
		d++
	}
	return d
}

// sigDigits is how many significant digits tell multiples of step
// apart for values up to big in size.
func sigDigits(big, step float64) int {
	if !(big > 0) || !(step > 0) || !finite(big) || !finite(step) {
		return 2
	}
	d := int(math.Floor(math.Log10(big))) - int(math.Floor(math.Log10(step))) + 1
	if m := step / math.Pow(10, math.Floor(math.Log10(step))); math.Abs(m-math.Round(m)) > 1e-9 {
		d++ // 2.5
	}
	return max(2, min(21, d))
}

// maxCustom bounds the formatters kept for Axis.Number values. Each
// set axis has its own copy, so an app that sets axes again and again
// would otherwise grow the cache without end.
const maxCustom = 8

// compactFrom is where default labels switch to compact notation.
const compactFrom = 10_000

// number formats v as a label of an axis a whose ticks are step apart
// and reach big in size (the largest absolute tick).
func (l *labeler) number(a *Axis, v, step, big float64) string {
	if a != nil && a.Format != nil {
		return a.Format(v)
	}
	if !finite(v) {
		return "-"
	}
	if a != nil && a.Number != nil {
		if f := l.customFormatter(a.Number); f != nil {
			return f.Format(v)
		}
		return strconv.FormatFloat(v, 'g', 6, 64)
	}
	k := numKey{digits: fracDigits(step)}
	if big >= compactFrom {
		k = numKey{compact: true, digits: sigDigits(big, step)}
	}
	if f := l.defaultFormatter(k); f != nil {
		return f.Format(v)
	}
	return strconv.FormatFloat(v, 'g', 6, 64)
}

// value formats a single data value v (a tooltip or spoken value) on
// axis a, whose ticks are step apart in unit: up to one more fraction
// digit than the labels, without trailing zeros, and on a time axis the time with the date when ticks are a
// day or more apart.
func (l *labeler) value(a *Axis, v, step float64, unit timeUnit) string {
	if a != nil && a.Time {
		switch {
		case unit >= unitMonth:
			unit = unitDate
		case unit >= unitDay:
			unit = unitDateTime
		default:
			unit = unitSecond
		}
		return l.time(a, v, unit)
	}
	if a != nil && (a.Format != nil || a.Number != nil) {
		return l.number(a, v, step, 0)
	}
	if !finite(v) {
		return "-"
	}
	k := numKey{digits: min(20, fracDigits(step/10)), trim: true}
	if math.Abs(v) >= compactFrom {
		// One digit more than the labels need, as above.
		k = numKey{compact: true, digits: max(3, sigDigits(math.Abs(v), step/10))}
	}
	if f := l.defaultFormatter(k); f != nil {
		return f.Format(v)
	}
	return strconv.FormatFloat(v, 'g', 6, 64)
}

func (l *labeler) defaultFormatter(k numKey) *number.Formatter {
	if f, ok := l.nums[k]; ok {
		return f
	}
	o := number.Options{MinimumFractionDigits: number.Int(k.digits), MaximumFractionDigits: number.Int(k.digits)}
	if k.trim {
		o.MinimumFractionDigits = number.Int(0)
	}
	if k.compact {
		o = number.Options{Notation: "compact", MaximumSignificantDigits: number.Int(k.digits)}
	}
	f, err := number.New(l.tag, o)
	if err != nil {
		f = nil
	}
	if l.nums == nil {
		l.nums = map[numKey]*number.Formatter{}
	}
	l.nums[k] = f
	return f
}

func (l *labeler) customFormatter(o *number.Options) *number.Formatter {
	if f, ok := l.custom[o]; ok {
		return f
	}
	if len(l.custom) >= maxCustom {
		l.custom = nil // axes set again and again: old copies are gone
	}
	f, err := number.New(l.tag, *o)
	if err != nil {
		f = nil
	}
	if l.custom == nil {
		l.custom = map[*number.Options]*number.Formatter{}
	}
	l.custom[o] = f
	return f
}

// time formats x (TimeX seconds) on time axis a at the precision of
// unit: seconds show hour, minute and second; minutes and hours hour
// and minute; days and weeks month and day; months month and year;
// years the year.
func (l *labeler) time(a *Axis, x float64, unit timeUnit) string {
	if a != nil && a.Format != nil {
		return a.Format(x)
	}
	if !timeOK(x, x) {
		return l.number(nil, x, 1, 0)
	}
	f := l.dateFormatter(unit)
	if f == nil {
		return XTime(x).In(a.location()).Format(time.DateTime)
	}
	// The formatter works in UTC on the wall clock of the axis's zone,
	// so any *time.Location works, not only IANA names.
	t := XTime(x).In(a.location())
	y, mo, d := t.Date()
	h, mi, s := t.Clock()
	return f.Format(time.Date(y, mo, d, h, mi, s, 0, time.UTC))
}

func (l *labeler) dateFormatter(unit timeUnit) *datetime.Formatter {
	if f, ok := l.dates[unit]; ok {
		return f
	}
	o := datetime.Options{TimeZone: "UTC"}
	switch unit {
	case unitSecond:
		o.Hour, o.Minute, o.Second = "numeric", "2-digit", "2-digit"
	case unitMinute, unitHour:
		o.Hour, o.Minute = "numeric", "2-digit"
	case unitDay, unitWeek:
		o.Month, o.Day = "short", "numeric"
	case unitMonth:
		o.Month, o.Year = "short", "numeric"
	case unitDateTime:
		o.Month, o.Day, o.Hour, o.Minute = "short", "numeric", "numeric", "2-digit"
	case unitDate:
		o.Year, o.Month, o.Day = "numeric", "short", "numeric"
	default:
		o.Year = "numeric"
	}
	f, err := datetime.New(l.tag, o)
	if err != nil {
		f = nil
	}
	if l.dates == nil {
		l.dates = map[timeUnit]*datetime.Formatter{}
	}
	l.dates[unit] = f
	return f
}

// label formats tick v of axis a placed as t.
func (l *labeler) label(a *Axis, t *ticks, v float64) string {
	if a.Time && t.unit != unitNone {
		return l.time(a, v, t.unit)
	}
	big := 0.0
	if n := len(t.vals); n > 0 {
		big = max(math.Abs(t.vals[0]), math.Abs(t.vals[n-1]))
	}
	return l.number(a, v, t.step, big)
}
