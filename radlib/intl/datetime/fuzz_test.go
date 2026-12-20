package datetime

import (
	"math"
	"strings"
	"testing"
)

// FuzzNew drives New and FormatMillisToParts with arbitrary locale tags,
// option values and instants. It checks that nothing panics or hangs and
// that the parts always join to the formatted string.
func FuzzNew(f *testing.F) {
	f.Add("en-US", "numeric", "long", "2-digit", "short", "full", "", "America/New_York", uint8(3), 1.7e12)
	f.Add("de-u-hc-h12", "", "", "", "", "", "medium", "EST5EDT", uint8(0), 0.0)
	f.Add("ar-EG-u-nu-latn", "2-digit", "narrow", "numeric", "longGeneric", "", "", "+05:30", uint8(1), -8.64e15)
	f.Add("ja-JP-u-ca-gregory-rg-uszzzz", "numeric", "short", "numeric", "shortOffset", "long", "short", "Asia/Tokyo", uint8(2), 8.64e15)
	f.Fuzz(func(t *testing.T, tag, year, month, day, tzName, dateStyle, timeStyle, zone string, flags uint8, ms float64) {
		o := Options{
			Year: year, Month: month, Day: day, TimeZone: zone,
			DateStyle: dateStyle, TimeStyle: timeStyle,
		}
		if dateStyle == "" && timeStyle == "" {
			o.TimeZoneName = tzName
			o.Weekday = month
			o.Hour = day
			o.Minute = year
			o.Second = day
			o.Era = month
			o.DayPeriod = month
			o.FractionalSecondDigits = int(flags>>5) & 3
		}
		switch flags & 3 {
		case 1:
			o.Hour12 = Bool(true)
		case 2:
			o.Hour12 = Bool(false)
		case 3:
			o.HourCycle = [...]string{"h11", "h12", "h23", "h24"}[(flags>>2)&3]
		}
		fm, err := New(tag, o)
		if err != nil {
			return
		}
		parts, err := fm.FormatMillisToParts(ms)
		if err != nil {
			if !math.IsNaN(ms) && math.Abs(ms) <= 8.64e15 {
				t.Fatalf("FormatMillisToParts(%v): %v", ms, err)
			}
			return
		}
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Value)
		}
		s, _ := fm.FormatMillis(ms)
		if b.String() != s {
			t.Fatalf("parts %q != %q", b.String(), s)
		}
		_ = fm.Resolved()
	})
}

// FuzzPattern runs the skeleton matcher and the pattern formatter on
// arbitrary skeletons, which reach code paths the option model never
// produces.
func FuzzPattern(f *testing.F) {
	for _, s := range []string{"yMMMdjms", "GGGGGyyyyQQQQwWDFEEEEEEcccccaaaaabbbbBBBBhhKKkkHHmmssSSSSvvvvzzzzOOOOVVVVXXXXxxxx", "'a''b'", "jjmm", "CCCC", "''"} {
		f.Add("en", s)
	}
	f.Fuzz(func(t *testing.T, loc, skel string) {
		if len(skel) > 200 {
			return
		}
		fm, err := New(loc, Options{TimeZone: "UTC"})
		if err != nil {
			return
		}
		g := newGenerator(fm.loc, 'h', ".", false)
		p := g.bestPattern(skel)
		fm.setPattern(p)
		fm.Format(corpusTimes[0])
		fm.setPattern(skel)
		fm.Format(corpusTimes[1])
	})
}
