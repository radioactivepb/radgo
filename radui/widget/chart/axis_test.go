package chart

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func TestNiceStep(t *testing.T) {
	for _, c := range [][2]float64{{0.7, 1}, {1, 1}, {1.2, 2}, {2.1, 2.5}, {3, 5}, {7, 10}, {0.013, 0.02}, {2400, 2500}, {1e300, 1e300}} {
		if got := niceStep(c[0]); math.Abs(got-c[1]) > c[1]*1e-12 {
			t.Errorf("niceStep(%v) = %v, want %v", c[0], got, c[1])
		}
	}
}

func TestNumTicks(t *testing.T) {
	for _, c := range []struct {
		lo, hi float64
		n      int
		round  bool
		want   string
	}{
		{0, 100, 6, true, "0 100 [0 20 40 60 80 100]"},
		{3, 97, 6, true, "0 100 [0 20 40 60 80 100]"},
		{3, 97, 6, false, "3 97 [20 40 60 80]"},
		{-1, 1, 5, true, "-1 1 [-1 -0.5 0 0.5 1]"},
		{0, 1, 5, true, "0 1 [0 0.25 0.5 0.75 1]"},
		{5, 5, 5, true, "4.5 5.5 [4.5 4.75 5 5.25 5.5]"},
		{0, 0, 5, true, "-1 1 [-1 -0.5 0 0.5 1]"},
		{12000, 61000, 6, true, "0 80000 [0 20000 40000 60000 80000]"},
		{100, 0, 3, true, "0 100 [0 50 100]"},
		{0.1, 0.3, 3, true, "0.1 0.3 [0.1 0.2 0.3]"}, {0.1, 0.7, 4, true, "0 0.75 [0 0.25 0.5 0.75]"},
		{1, 1 + 1e-15, 3, true, "0.9 1.1 [0.9 1 1.1]"},
		{0.05, 0.95, 2, false, "0.05 0.95 [0.5]"},
		{-3, 7, 2, true, "-10 10 [-10 0 10]"},
		{0, 0, 2, false, "-1 1 [-1 0 1]"},
		{0.05, 0.95, 3, false, "0.05 0.95 [0.25 0.5 0.75]"},
		{0.3, 0.45, 2, false, "0.3 0.45 [0.3 0.4]"}, {0.31, 0.45, 2, false, "0.31 0.45 [0.4]"},
	} {
		tk := numTicks(c.lo, c.hi, c.n, c.round)
		if got := fmt.Sprint(tk.lo, " ", tk.hi, " ", tk.vals); got != c.want {
			t.Errorf("numTicks(%v, %v, %d, %v) = %s, want %s", c.lo, c.hi, c.n, c.round, got, c.want)
		}
	}
}

// checkTicks checks what every placement must give: a finite range,
// at most 12 finite ticks inside it, strictly increasing.
func checkTicks(t *testing.T, what string, tk ticks) {
	checkTicksN(t, what, tk, maxTicks)
}

func checkTicksN(t *testing.T, what string, tk ticks, n int) {
	t.Helper()
	if !finite(tk.lo) || !finite(tk.hi) || tk.lo > tk.hi {
		t.Fatalf("%s: range %v to %v", what, tk.lo, tk.hi)
	}
	if len(tk.vals) > max(3, min(n, maxTicks)) {
		t.Fatalf("%s: %d ticks for %d", what, len(tk.vals), n)
	}
	for i, v := range tk.vals {
		if !finite(v) || v < tk.lo || v > tk.hi || i > 0 && v <= tk.vals[i-1] {
			t.Fatalf("%s: tick %d = %v in %v (range %v to %v)", what, i, v, tk.vals, tk.lo, tk.hi)
		}
	}
}

func TestTicksExtremes(t *testing.T) {
	m := math.MaxFloat64
	for _, r := range [][2]float64{
		{-m, m}, {m, m}, {-m, -m}, {m / 2, m}, {0, m}, {math.Inf(-1), math.Inf(1)}, {math.NaN(), 1},
		{5e-324, 1e-323}, {0, 5e-324}, {-1e-300, 1e-300}, {1e15, 1e15 + 1}, {1e300, 1.0000001e300},
		{minTimeX - 1e9, minTimeX}, {maxTimeX, maxTimeX + 1}, {-1e20, 1e20},
	} {
		for _, n := range []int{-1, 2, 5, 12, 100} {
			for _, round := range []bool{false, true} {
				what := fmt.Sprintf("%v n=%d round=%v", r, n, round)
				checkTicksN(t, "num "+what, numTicks(r[0], r[1], n, round), n)
				checkTicks(t, "time "+what, timeTicks(r[0], r[1], n, round, time.UTC))
			}
		}
	}
}

func FuzzTicks(f *testing.F) {
	f.Add(0.0, 100.0, 6, true, false)
	f.Add(1.7e9, 1.7e9+86400, 8, true, true)
	f.Add(-1e308, 1e308, 12, false, false)
	f.Add(1.0, 1.0, 3, true, true)
	f.Fuzz(func(t *testing.T, lo, hi float64, n int, round, tm bool) {
		var tk ticks
		if tm {
			tk = timeTicks(lo, hi, n, round, time.UTC)
		} else {
			tk = numTicks(lo, hi, n, round)
		}
		if tm {
			checkTicks(t, fmt.Sprint(lo, hi, n, round, tm), tk)
		} else {
			checkTicksN(t, fmt.Sprint(lo, hi, n, round, tm), tk, n)
		}
		if len(tk.vals) == 0 && round {
			t.Fatalf("no ticks for a rounded range %v to %v", lo, hi)
		}
	})
}

// timeTickStrings formats tick times in loc for comparison.
func timeTickStrings(tk ticks, loc *time.Location, layout string) []string {
	var s []string
	for _, v := range tk.vals {
		s = append(s, XTime(v).In(loc).Format(layout))
	}
	return s
}

func TestTimeTicksSteps(t *testing.T) {
	base := time.Date(2026, 3, 4, 10, 7, 13, 0, time.UTC)
	for _, c := range []struct {
		span time.Duration
		unit timeUnit
		want string
	}{
		{50 * time.Second, unitSecond, "[10:07:15 10:07:30 10:07:45 10:08:00]"},
		{10 * time.Minute, unitMinute, "[10:10:00 10:15:00]"},
		{5 * time.Hour, unitHour, "[11:00:00 12:00:00 13:00:00 14:00:00 15:00:00]"},
		{4 * 24 * time.Hour, unitDay, "[03-05 03-06 03-07 03-08]"},
		{40 * 24 * time.Hour, unitWeek, "[03-09 03-16 03-23 03-30 04-06 04-13]"},
		{200 * 24 * time.Hour, unitMonth, "[05-01 07-01 09-01]"},
		{6 * 365 * 24 * time.Hour, unitYear, "[2027 2028 2029 2030 2031 2032]"},
	} {
		lo, hi := TimeX(base), TimeX(base.Add(c.span))
		tk := timeTicks(lo, hi, 7, false, time.UTC)
		layout := "15:04:05"
		switch c.unit {
		case unitDay, unitWeek, unitMonth:
			layout = "01-02"
		case unitYear:
			layout = "2006"
		}
		got := fmt.Sprint(timeTickStrings(tk, time.UTC, layout))
		if tk.unit != c.unit || got != c.want {
			t.Errorf("span %v: unit %d ticks %s, want unit %d %s", c.span, tk.unit, got, c.unit, c.want)
		}
		checkTicks(t, c.span.String(), tk)
	}
}

// TestTimeTicksDST checks that day ticks stay on local midnight across
// daylight saving changes, and hour ticks on whole local hours.
func TestTimeTicksDST(t *testing.T) {
	for _, zone := range []string{"America/Chicago", "Europe/Berlin"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Skipf("no zone data: %v", err)
		}
		for _, start := range []time.Time{
			time.Date(2026, 3, 5, 12, 0, 0, 0, loc),   // US spring forward Mar 8
			time.Date(2026, 3, 26, 12, 0, 0, 0, loc),  // EU spring forward Mar 29
			time.Date(2026, 10, 22, 12, 0, 0, 0, loc), // EU fall back Oct 25
			time.Date(2026, 10, 29, 12, 0, 0, 0, loc), // US fall back Nov 1
		} {
			tk := timeTicks(TimeX(start), TimeX(start.AddDate(0, 0, 6)), 8, true, loc)
			if tk.unit != unitDay {
				t.Fatalf("%s %v: unit %d", zone, start, tk.unit)
			}
			for _, v := range tk.vals {
				if lt := XTime(v).In(loc); lt.Hour() != 0 || lt.Minute() != 0 {
					t.Errorf("%s: day tick at %v", zone, lt)
				}
			}
			checkTicks(t, zone, tk)
			// Hours across the change: whole local hours, increasing.
			tk = timeTicks(TimeX(start.AddDate(0, 0, 2)), TimeX(start.AddDate(0, 0, 4)), 12, false, loc)
			if tk.unit != unitHour {
				t.Fatalf("%s: unit %d for two days", zone, tk.unit)
			}
			for _, v := range tk.vals {
				if lt := XTime(v).In(loc); lt.Minute() != 0 || lt.Second() != 0 {
					t.Errorf("%s: hour tick at %v", zone, lt)
				}
			}
			checkTicks(t, zone+" hours", tk)
		}
	}
}

// TestTimeTicksOffsetZone checks a zone with a half-hour offset and
// a zone that is not an IANA name.
func TestTimeTicksOffsetZone(t *testing.T) {
	loc := time.FixedZone("Test+0530", 5*3600+1800)
	start := time.Date(2026, 6, 1, 9, 10, 0, 0, loc)
	tk := timeTicks(TimeX(start), TimeX(start.Add(3*time.Hour)), 7, false, loc)
	for _, v := range tk.vals {
		if lt := XTime(v).In(loc); lt.Minute()%30 != 0 || lt.Second() != 0 {
			t.Errorf("tick at %v", lt)
		}
	}
	var l labeler
	l.setLocale("en-US")
	a := Axis{Time: true, Location: loc}
	if got := l.time(&a, TimeX(time.Date(2026, 6, 1, 14, 30, 0, 0, loc)), unitMinute); got != "2:30\u202fPM" {
		t.Errorf("label %q", got)
	}
}

func nan() float64 { return math.NaN() }
