package cron

import (
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // fixed zone data, whatever the machine has
)

func cronLoc(t testing.TB, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%q): %v", name, err)
	}
	return loc
}

func cronParse(t testing.TB, spec string, loc *time.Location) *Schedule {
	t.Helper()
	s, err := Parse(spec, &ParseOptions{Location: loc})
	if err != nil {
		t.Fatalf("Parse(%q): %v", spec, err)
	}
	return s
}

func TestParseValid(t *testing.T) {
	cases := []struct {
		spec string
		want string // String()
	}{
		{"* * * * *", "* * * * *"},
		{"  0   0 * * *  ", "0 0 * * *"},
		{"*/15 9-17 * * MON-FRI", "*/15 9-17 * * MON-FRI"},
		{"0 0 1,15 * *", "0 0 1,15 * *"},
		{"0 0 ? jan,Jul sun", "0 0 ? jan,Jul sun"},
		{"30 */2 * * * *", "30 */2 * * * *"},
		{"0 0 * * 7", "0 0 * * 7"},
		{"5/10 * * * *", "5/10 * * * *"},
		{"0 0 1-31/2 * *", "0 0 1-31/2 * *"},
		{"@daily", "@daily"},
		{"@MIDNIGHT", "@MIDNIGHT"},
		{"@every 90m", "@every 90m"},
		{"@every 1s", "@every 1s"},
		{"0 0 29 2 *", "0 0 29 2 *"},
	}
	for _, c := range cases {
		s, err := Parse(c.spec, &ParseOptions{Location: time.UTC})
		if err != nil {
			t.Errorf("Parse(%q): %v", c.spec, err)
			continue
		}
		if s.String() != c.want {
			t.Errorf("Parse(%q).String() = %q, want %q", c.spec, s.String(), c.want)
		}
	}
}

func TestParseInvalid(t *testing.T) {
	for _, spec := range []string{
		"", "   ", "* * * *", "* * * * * * *", "60 * * * *", "* 24 * * *",
		"* * 0 * *", "* * 32 * *", "* * * 0 *", "* * * 13 *", "* * * * 8",
		"5-1 * * * *", "*/0 * * * *", "*/x * * * *", "a * * * *", "1,,2 * * * *",
		"- * * * *", "1- * * * *", "? * * * *", "* * ?/2 * *", "* * * FOO *",
		"* * * * FRI-MON", "0 0 30 2 *", "0 0 31 4,6,9,11 *", "@reboot",
		"@daily extra", "@every", "@every 0s", "@every 1500ms", "@every -1m",
		"@every x", "+1 * * * *", "99999 * * * *", "1-2-3 * * * *",
	} {
		_, err := Parse(spec, nil)
		var pe *ParseError
		if !errors.As(err, &pe) {
			t.Errorf("Parse(%q) = %v, want a *ParseError", spec, err)
		}
	}
	_, err := Parse(strings.Repeat("1,", 600)+"1 * * * *", nil)
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("long spec: %v, want ErrTooLarge", err)
	}
	if _, err := Parse("0 0 * * *", &ParseOptions{MaxLength: 5}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxLength 5: %v, want ErrTooLarge", err)
	}
}

func TestMustParsePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("MustParse of a bad spec did not panic")
		}
	}()
	MustParse("bad")
}

func TestNextUTC(t *testing.T) {
	base := time.Date(2026, 12, 18, 10, 17, 30, 500, time.UTC) // a Friday
	cases := []struct {
		spec string
		want []string
	}{
		{"* * * * *", []string{"2026-12-18T10:18:00Z", "2026-12-18T10:19:00Z"}},
		{"*/15 * * * *", []string{"2026-12-18T10:30:00Z", "2026-12-18T10:45:00Z", "2026-12-18T11:00:00Z"}},
		{"0 9 * * MON-FRI", []string{"2026-12-21T09:00:00Z", "2026-12-22T09:00:00Z"}},
		{"0 0 1 * *", []string{"2027-01-01T00:00:00Z", "2027-02-01T00:00:00Z"}},
		{"@yearly", []string{"2027-01-01T00:00:00Z", "2028-01-01T00:00:00Z"}},
		{"@weekly", []string{"2026-12-20T00:00:00Z", "2026-12-27T00:00:00Z"}},
		{"0 0 29 2 *", []string{"2028-02-29T00:00:00Z", "2032-02-29T00:00:00Z"}},
		// Both day fields restricted: either matches (13th or Friday).
		{"0 0 13 * 5", []string{"2026-12-25T00:00:00Z", "2027-01-01T00:00:00Z", "2027-01-08T00:00:00Z", "2027-01-13T00:00:00Z"}},
		// "*/..." in day of week counts as "*": both must match.
		{"0 0 13 * */5", []string{"2027-06-13T00:00:00Z"}},
		{"0 0 * * 7", []string{"2026-12-20T00:00:00Z"}},
		{"0 0 * * 5-7", []string{"2026-12-19T00:00:00Z", "2026-12-20T00:00:00Z", "2026-12-25T00:00:00Z"}},
		{"45 17 10 * * *", []string{"2026-12-18T10:17:45Z", "2026-12-19T10:17:45Z"}},
		{"*/20 * * * * *", []string{"2026-12-18T10:17:40Z", "2026-12-18T10:18:00Z"}},
		{"@every 1h", []string{"2026-12-18T11:00:00Z", "2026-12-18T12:00:00Z"}},
		{"@every 7s", []string{"2026-12-18T10:17:32Z", "2026-12-18T10:17:39Z"}},
	}
	for _, c := range cases {
		s := cronParse(t, c.spec, time.UTC)
		got := base
		for i, w := range c.want {
			got = s.Next(got)
			if g := got.Format(time.RFC3339); g != w {
				t.Errorf("%q: run %d = %s, want %s", c.spec, i, g, w)
				break
			}
		}
	}
}

func TestNextPrevDST(t *testing.T) {
	ny := cronLoc(t, "America/New_York")
	lh := cronLoc(t, "Australia/Lord_Howe")
	sp := cronLoc(t, "America/Sao_Paulo")
	apia := cronLoc(t, "Pacific/Apia")
	cases := []struct {
		name string
		loc  *time.Location
		spec string
		from time.Time
		want []string // successive Next times, in UTC
	}{
		// New York: 2026-03-08 02:00 EST jumps to 03:00 EDT (07:00Z).
		{"ny gap fixed", ny, "30 2 * * *", time.Date(2026, 3, 7, 12, 0, 0, 0, ny),
			[]string{"2026-03-08T07:00:00Z", "2026-03-09T06:30:00Z"}},
		{"ny gap fixed on the hour", ny, "0 2 * * *", time.Date(2026, 3, 7, 12, 0, 0, 0, ny),
			[]string{"2026-03-08T07:00:00Z", "2026-03-09T06:00:00Z"}},
		{"ny gap two fixed times", ny, "15,45 2 * * *", time.Date(2026, 3, 7, 12, 0, 0, 0, ny),
			[]string{"2026-03-08T07:00:00Z", "2026-03-09T06:15:00Z"}},
		{"ny gap wildcard", ny, "*/30 * * * *", time.Date(2026, 3, 8, 1, 0, 0, 0, ny),
			[]string{"2026-03-08T06:30:00Z", "2026-03-08T07:00:00Z", "2026-03-08T07:30:00Z"}},
		{"ny gap hourly skips", ny, "30 * * * *", time.Date(2026, 3, 8, 1, 0, 0, 0, ny),
			[]string{"2026-03-08T06:30:00Z", "2026-03-08T07:30:00Z"}},
		// New York: 2026-11-01 02:00 EDT falls back to 01:00 EST (06:00Z).
		{"ny overlap fixed", ny, "30 1 * * *", time.Date(2026, 11, 1, 0, 0, 0, 0, ny),
			[]string{"2026-11-01T05:30:00Z", "2026-11-02T06:30:00Z"}},
		{"ny overlap hourly", ny, "@hourly", time.Date(2026, 11, 1, 0, 30, 0, 0, ny),
			[]string{"2026-11-01T05:00:00Z", "2026-11-01T06:00:00Z", "2026-11-01T07:00:00Z"}},
		{"ny overlap fixed from second pass", ny, "45 1 * * *", time.Date(2026, 11, 1, 6, 10, 0, 0, time.UTC),
			[]string{"2026-11-02T06:45:00Z"}},
		{"ny overlap wildcard from second pass", ny, "45 * * * *", time.Date(2026, 11, 1, 6, 10, 0, 0, time.UTC),
			[]string{"2026-11-01T06:45:00Z", "2026-11-01T07:45:00Z"}},
		{"ny daily", ny, "@daily", time.Date(2026, 3, 7, 12, 0, 0, 0, ny),
			[]string{"2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z"}},
		// Lord Howe: 2026-10-04 02:00 +10:30 jumps to 02:30 +11 (15:30Z).
		{"lord howe gap", lh, "15 2 * * *", time.Date(2026, 10, 3, 12, 0, 0, 0, lh),
			[]string{"2026-10-03T15:30:00Z", "2026-10-04T15:15:00Z"}},
		// Lord Howe: 2026-04-05 02:00 +11 falls back to 01:30 +10:30.
		{"lord howe overlap", lh, "45 1 * * *", time.Date(2026, 4, 4, 12, 0, 0, 0, lh),
			[]string{"2026-04-04T14:45:00Z", "2026-04-05T15:15:00Z"}},
		// São Paulo 2018: midnight 2018-11-04 jumps to 01:00 (03:00Z).
		{"sao paulo midnight gap", sp, "@daily", time.Date(2018, 11, 3, 12, 0, 0, 0, sp),
			[]string{"2018-11-04T03:00:00Z", "2018-11-05T02:00:00Z"}},
		// São Paulo 2019: midnight 2019-02-17 falls back to 23:00 on the 16th.
		{"sao paulo midnight overlap", sp, "30 23 * * *", time.Date(2019, 2, 16, 12, 0, 0, 0, sp),
			[]string{"2019-02-17T01:30:00Z", "2019-02-18T02:30:00Z"}},
		// Apia skipped 2011-12-30 entirely: a job on the 30th runs at the jump.
		{"apia skipped day", apia, "0 12 30 12 *", time.Date(2011, 12, 29, 12, 0, 0, 0, apia),
			[]string{"2011-12-30T10:00:00Z", "2012-12-29T22:00:00Z"}},
		{"apia skipped day wildcard", apia, "0 * 30 12 *", time.Date(2011, 12, 29, 12, 0, 0, 0, apia),
			[]string{"2012-12-29T10:00:00Z"}},
	}
	for _, c := range cases {
		s := cronParse(t, c.spec, c.loc)
		got := c.from
		var runs []time.Time
		for i, w := range c.want {
			got = s.Next(got)
			runs = append(runs, got)
			if got.Location() != c.loc {
				t.Errorf("%s: run %d in %v, want %v", c.name, i, got.Location(), c.loc)
			}
			if g := got.UTC().Format(time.RFC3339); g != w {
				t.Errorf("%s: %q run %d = %s (%s), want %s", c.name, c.spec, i, g, got, w)
				break
			}
		}
		// Prev walks the same runs backwards.
		for i := len(runs) - 1; i > 0; i-- {
			if p := s.Prev(runs[i]); !p.Equal(runs[i-1]) {
				t.Errorf("%s: Prev(%s) = %s, want %s", c.name, runs[i], p, runs[i-1])
			}
		}
	}
}

func TestEveryPrev(t *testing.T) {
	s := cronParse(t, "@every 90m", time.UTC)
	at := time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)
	if p := s.Prev(at); !p.Equal(time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)) {
		t.Errorf("Prev(on grid) = %s", p)
	}
	if p := s.Prev(at.Add(1)); !p.Equal(at) {
		t.Errorf("Prev(just after grid) = %s", p)
	}
	before := time.Date(1969, 12, 31, 23, 0, 0, 0, time.UTC)
	if n := s.Next(before); !n.Equal(time.Unix(0, 0)) {
		t.Errorf("Next before the epoch = %s", n.UTC())
	}
}

// cronRefRuns models Vixie cron minute by minute: it lists the run
// instants of a five-field schedule in [from, to), independently of
// Next and Prev's period-based search.
func cronRefRuns(s *Schedule, from, to time.Time) []time.Time {
	var out []time.Time
	seen := map[time.Time]bool{}
	matches := func(w time.Time) bool {
		_, ok := s.nextCivil(w, w.Add(time.Second))
		return ok
	}
	for i := from; i.Before(to); i = i.Add(time.Minute) {
		_, off := i.Zone()
		w := civil(i, off)
		fire := matches(w) && !(s.fixed && seen[w])
		seen[w] = true
		prev := i.Add(-time.Minute)
		_, prevOff := prev.Zone()
		if !fire && s.fixed && off > prevOff {
			for g := civil(prev, prevOff).Add(time.Minute); g.Before(w); g = g.Add(time.Minute) {
				if matches(g) {
					fire = true
					break
				}
			}
		}
		if fire {
			out = append(out, i)
		}
	}
	return out
}

func TestNextPrevAgainstModel(t *testing.T) {
	zones := []struct {
		name string
		year int
	}{
		{"America/New_York", 2026}, {"Europe/London", 2026}, {"Australia/Lord_Howe", 2026},
		{"America/Sao_Paulo", 2018}, {"Pacific/Apia", 2011}, {"Europe/Moscow", 2014},
		{"Asia/Kolkata", 2026}, {"Pacific/Chatham", 2026},
	}
	specs := []string{
		"* * * * *", "*/15 * * * *", "0 * * * *", "30 2 * * *", "30 1 * * *",
		"0 0 * * *", "45 23 * * *", "0,30 1-3 * * *", "15 2 * * 0", "*/20 2 * * *",
		"0 2 30 12 *", "5 0,1,2,3 * * 1-5", "59 * * * *",
	}
	for _, z := range zones {
		loc := cronLoc(t, z.name)
		// Windows of three days around each zone change in the year, plus one plain week.
		var windows [][2]time.Time
		t0 := time.Date(z.year, 1, 1, 0, 0, 0, 0, loc)
		for x := t0; x.Year() == z.year; {
			_, end := x.ZoneBounds()
			if end.IsZero() || end.Year() != z.year {
				break
			}
			windows = append(windows, [2]time.Time{end.Add(-36 * time.Hour), end.Add(36 * time.Hour)})
			x = end
		}
		windows = append(windows, [2]time.Time{t0.AddDate(0, 6, 0), t0.AddDate(0, 6, 7)})
		for _, spec := range specs {
			s := cronParse(t, spec, loc)
			for _, w := range windows {
				from := w[0].Truncate(time.Minute).In(loc)
				want := cronRefRuns(s, from, w[1])
				var got []time.Time
				for n := s.Next(from.Add(-1)); n.Before(w[1]); n = s.Next(n) {
					got = append(got, n)
				}
				if !cronSameTimes(got, want) {
					t.Errorf("%s %q from %s: Next gives %d runs, model %d\n got  %v\n want %v",
						z.name, spec, from, len(got), len(want), cronShort(got), cronShort(want))
					continue
				}
				var back []time.Time
				for p := s.Prev(w[1]); !p.Before(from); p = s.Prev(p) {
					back = append(back, p)
				}
				slices.Reverse(back)
				if !cronSameTimes(back, want) {
					t.Errorf("%s %q from %s: Prev gives %d runs, model %d", z.name, spec, from, len(back), len(want))
				}
			}
		}
	}
}

func cronSameTimes(a, b []time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

func cronShort(ts []time.Time) []string {
	var out []string
	for i, t := range ts {
		if i == 12 {
			out = append(out, "...")
			break
		}
		out = append(out, t.Format("01-02T15:04Z07:00"))
	}
	return out
}

// cronMustEnd stops the test run with every goroutine's stack if the test
// is not done in a minute: a search that never ends would otherwise hold
// up the package until go test's own limit.
func cronMustEnd(t *testing.T) {
	t.Helper()
	name := t.Name()
	timer := time.AfterFunc(time.Minute, func() {
		debug.SetTraceback("all")
		panic(name + ": Next or Prev does not end")
	})
	t.Cleanup(func() { timer.Stop() })
}

// TestNextPrevProperties checks, at random times in zones with DST,
// that no run lies between t and Next(t) or between Prev(t) and t.
func TestNextPrevProperties(t *testing.T) {
	cronMustEnd(t)
	rng := rand.New(rand.NewPCG(1, 2))
	locs := []*time.Location{cronLoc(t, "America/New_York"), cronLoc(t, "Australia/Lord_Howe"), cronLoc(t, "Europe/Berlin"), time.UTC}
	specs := []string{"30 2 * * *", "*/7 * * * * *", "0 0 29 2 *", "0 9 * * MON-FRI", "@hourly", "15 1 1 * *", "@every 45m", "0 0 13 * 5"}
	n := 3000
	if testing.Short() {
		n = 500
	}
	for i := 0; i < n; i++ {
		loc := locs[rng.IntN(len(locs))]
		s := cronParse(t, specs[rng.IntN(len(specs))], loc)
		at := time.Unix(rng.Int64N(4e9), rng.Int64N(1e9)).In(loc)
		nx := s.Next(at)
		if !nx.After(at) {
			t.Fatalf("%q in %v: Next(%s) = %s, not after", s, loc, at, nx)
		}
		if p := s.Prev(nx); p.After(at) {
			t.Fatalf("%q in %v: Prev(Next(%s)) = %s, after it (next %s)", s, loc, at, p, nx)
		}
		pv := s.Prev(at)
		if !pv.Before(at) {
			t.Fatalf("%q in %v: Prev(%s) = %s, not before", s, loc, at, pv)
		}
		if nn := s.Next(pv); nn.Before(at) {
			t.Fatalf("%q in %v: Next(Prev(%s)) = %s, before it (prev %s)", s, loc, at, nn, pv)
		}
	}
}

// TestLeapYearEnd checks Next and Prev around the last UTC day of a leap
// year, where Time.ZoneBounds of many Go releases gives an end that is not
// after the time (golang.org/issue/81583) and Next looped forever. 2048
// lies past the changes any zone database lists one by one, so the zone's
// rule for later years, which has the bug, gives them.
func TestLeapYearEnd(t *testing.T) {
	cronMustEnd(t)
	for _, name := range []string{"America/New_York", "Europe/Berlin", "Australia/Lord_Howe", "Pacific/Auckland", "UTC", "Asia/Kolkata"} {
		loc := cronLoc(t, name)
		for _, year := range []int{2028, 2047, 2048} {
			from := time.Date(year, 12, 29, 12, 0, 0, 0, time.UTC).In(loc)
			to := from.AddDate(0, 0, 5)
			for _, spec := range []string{"* * * * *", "*/15 * * * *", "30 2 * * *", "0 0 * * *", "0 19 31 12 *", "0 0 1 1 *", "0 9 * * 1-5"} {
				s := cronParse(t, spec, loc)
				want := cronRefRuns(s, from, to)
				var got, back []time.Time
				for n := s.Next(from.Add(-1)); n.Before(to); n = s.Next(n) {
					got = append(got, n)
				}
				if !cronSameTimes(got, want) {
					t.Errorf("%s %d %q: Next gives %v, model %v", name, year, spec, cronShort(got), cronShort(want))
				}
				for p := s.Prev(to); !p.Before(from); p = s.Prev(p) {
					back = append(back, p)
				}
				slices.Reverse(back)
				if !cronSameTimes(back, want) {
					t.Errorf("%s %d %q: Prev gives %v, model %v", name, year, spec, cronShort(back), cronShort(want))
				}
			}
			// A search that goes past the year's end.
			s := cronParse(t, "30 2 29 2 *", loc)
			if n, w := s.Next(from), time.Date(year/4*4+4, 2, 29, 2, 30, 0, 0, loc); !n.Equal(w) {
				t.Errorf("%s: next 29 February after %s = %s, want %s", name, from, n, w)
			}
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"* * * * *", "*/15 9-17 * * MON-FRI", "0 0 1,15 * *", "@every 90m",
		"30 */2 * * * *", "0 0 ? JAN sun", "5/10 * * * *", "@daily", "0 0 29 2 *", "0 0 13 * 5"} {
		f.Add(s, int64(1766000000))
	}
	ny := cronLoc(f, "America/New_York")
	f.Fuzz(func(t *testing.T, spec string, at int64) {
		s, err := Parse(spec, &ParseOptions{Location: ny})
		if err != nil {
			return
		}
		if s.String() == "" {
			t.Fatalf("empty String for %q", spec)
		}
		ts := time.Unix(at%(1<<35), 0)
		if nx := s.Next(ts); !nx.IsZero() && !nx.After(ts) {
			t.Fatalf("%q: Next(%s) = %s", spec, ts, nx)
		}
		if pv := s.Prev(ts); !pv.IsZero() && !pv.Before(ts) {
			t.Fatalf("%q: Prev(%s) = %s", spec, ts, pv)
		}
	})
}

func BenchmarkNext(b *testing.B) {
	s := cronParse(b, "30 2 * * MON-FRI", cronLoc(b, "America/New_York"))
	t := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for b.Loop() {
		t = s.Next(t)
	}
}

// cronRuleZone is a zone with one change, at trans, whose times after that
// all come from the rule footer. No zone in Go's data is like it.
func cronRuleZone(t *testing.T, footer string, trans int64, off int32) *time.Location {
	t.Helper()
	var b []byte
	block := func(trans []byte) {
		b = append(b, "TZif2"...)
		b = append(b, make([]byte, 15)...)
		for _, n := range []uint32{0, 0, 0, 1, 1, 4} {
			b = binary.BigEndian.AppendUint32(b, n)
		}
		b = append(b, trans...)
		b = append(b, 0)
		b = binary.BigEndian.AppendUint32(b, uint32(off))
		b = append(b, 0, 0, 'S', 'T', 'D', 0)
	}
	block(binary.BigEndian.AppendUint32(nil, 1<<31))
	block(binary.BigEndian.AppendUint64(nil, uint64(trans)))
	b = append(b, "\n"+footer+"\n"...)
	loc, err := time.LoadLocationFromTZData("Test/Rule", b)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// TestPrevRuleZoneBefore1970 checks Prev where Time.ZoneBounds gives a
// start after the time, around each new year before 1970 (#117): it looped
// forever.
func TestPrevRuleZoneBefore1970(t *testing.T) {
	cronMustEnd(t)
	for _, z := range []struct {
		footer string
		off    int32
	}{
		{"EST5EDT,M3.2.0,M11.1.0", -5 * 3600},
		{"CET-1CEST,M3.5.0,M10.5.0/3", 3600},
		{"NZST-12NZDT,M9.5.0,M4.1.0/3", 12 * 3600},
	} {
		loc := cronRuleZone(t, z.footer, -5e9, z.off)
		for _, year := range []int{1960, 1961, 1969, 1970, 1971} {
			from := time.Date(year-1, 12, 30, 0, 0, 0, 0, loc)
			to := time.Date(year, 1, 4, 0, 0, 0, 0, loc)
			for _, spec := range []string{"*/15 * * * *", "30 2 * * *", "0 0 1 1 *"} {
				s := cronParse(t, spec, loc)
				var back []time.Time
				for p := s.Prev(to); !p.Before(from); p = s.Prev(p) {
					back = append(back, p)
				}
				slices.Reverse(back)
				if want := cronRefRuns(s, from, to); !cronSameTimes(back, want) {
					t.Errorf("%s %d %q: Prev gives %v, model %v", z.footer, year, spec, cronShort(back), cronShort(want))
				}
			}
		}
		// Across several years.
		s := cronParse(t, "30 2 29 2 *", loc)
		p := time.Date(1970, 1, 1, 0, 0, 0, 0, loc)
		for _, year := range []int{1968, 1964, 1960, 1956} {
			if p = s.Prev(p); p.Year() != year || p.Month() != 2 || p.Day() != 29 {
				t.Errorf("%s: 29 February before that of %d = %s", z.footer, year+4, p)
			}
		}
	}
}
