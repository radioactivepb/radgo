package datetime

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

var corpusTimes = []time.Time{
	time.Date(2024, 1, 5, 15, 4, 5, 123e6, time.UTC),
	time.Date(2023, 7, 9, 0, 7, 9, 5e6, time.UTC),
	time.Date(-49, 12, 31, 12, 0, 0, 0, time.UTC),
}

var partCode = map[string]string{"weekday": "w", "era": "G", "year": "y", "month": "M", "day": "d", "dayPeriod": "B",
	"hour": "h", "minute": "m", "second": "s", "fractionalSecond": "S", "timeZoneName": "z", "literal": "l",
	"relatedYear": "r", "yearName": "Y", "unknown": "u"}

func loadOptions(t *testing.T) []Options {
	b, err := os.ReadFile("testdata/options.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw []map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	var out []Options
	for _, m := range raw {
		out = append(out, optionsFromMap(m))
	}
	return out
}

func optionsFromMap(m map[string]any) Options {
	{
		var o Options
		s := func(k string) string { v, _ := m[k].(string); return v }
		o.Weekday, o.Era, o.Year, o.Month, o.Day = s("weekday"), s("era"), s("year"), s("month"), s("day")
		o.DayPeriod, o.Hour, o.Minute, o.Second = s("dayPeriod"), s("hour"), s("minute"), s("second")
		o.TimeZoneName, o.DateStyle, o.TimeStyle = s("timeZoneName"), s("dateStyle"), s("timeStyle")
		o.HourCycle, o.TimeZone, o.Calendar = s("hourCycle"), s("timeZone"), s("calendar")
		if v, ok := m["fractionalSecondDigits"].(float64); ok {
			o.FractionalSecondDigits = int(v)
		}
		if v, ok := m["hour12"].(bool); ok {
			o.Hour12 = Bool(v)
		}
		o.NumberingSystem = s("numberingSystem")
		return o
	}
}

func readGz(t *testing.T, path string) [][]string {
	fh, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	zr, err := gzip.NewReader(fh)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	sc := bufio.NewScanner(zr)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		out = append(out, strings.Split(sc.Text(), "\t"))
	}
	return out
}

// knownDiff lists cases where ICU 78's locale data differs from CLDR
// 48.2's JSON.
var knownDiff = map[string]string{
	"haw/4": "ICU haw has its own short date pattern d/MMMMM/yy",
	// ICU's zone data for sr_Cyrl_ME falls back to Latin names.
	"sr-Cyrl-ME/5": "", "sr-Cyrl-ME/25": "", "sr-Cyrl-ME/28": "", "sr-Cyrl-ME/29": "",
	"sr-Cyrl-ME/31": "", "sr-Cyrl-ME/35": "", "sr-Cyrl-ME/81": "",
}

func TestNode(t *testing.T) {
	opts := loadOptions(t)
	fails := map[int]int{}
	n, bad, skipped := 0, 0, 0
	for _, rec := range readGz(t, "testdata/node-icu78.tsv.gz") {
		loc := rec[0]
		oi, _ := strconv.Atoi(rec[1])
		ti, _ := strconv.Atoi(rec[2])
		want := rec[3]
		n++
		f, err := New(loc, opts[oi])
		if err != nil {
			bad++
			if bad <= 30 {
				t.Errorf("%s opt %d: %v", loc, oi, err)
			}
			continue
		}
		var parts []string
		for _, p := range f.FormatToParts(corpusTimes[ti]) {
			parts = append(parts, partCode[p.Type]+p.Value)
		}
		got := strings.Join(parts, "|")
		if got != want {
			if _, ok := knownDiff[loc+"/"+rec[1]]; ok {
				skipped++
				continue
			}
			bad++
			fails[oi]++
			if bad <= 60 {
				t.Errorf("%s opt %d %+v t%d [%s]\n got %q\nwant %q", loc, oi, opts[oi], ti, f.Pattern(), got, want)
			}
		}
	}
	var keys []int
	for k := range fails {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	for _, k := range keys {
		t.Logf("option %d: %d failures", k, fails[k])
	}
	t.Logf("%d cases, %d failures, %d known differences", n, bad, skipped)
}

func TestResolved(t *testing.T) {
	opts := loadOptions(t)
	bad := 0
	recs := readGz(t, "testdata/resolved.tsv.gz")
	t.Logf("%d cases", len(recs))
	for _, rec := range recs {
		oi, _ := strconv.Atoi(rec[1])
		var want map[string]any
		if err := json.Unmarshal([]byte(rec[2]), &want); err != nil {
			t.Fatal(err)
		}
		f, err := New(rec[0], opts[oi])
		if err != nil {
			t.Fatal(err)
		}
		gb, _ := json.Marshal(resolvedMap(f.Resolved()))
		wb, _ := json.Marshal(want)
		if string(gb) != string(wb) {
			bad++
			if bad <= 20 {
				t.Errorf("%s opt %d [%s]\n got %s\nwant %s", rec[0], oi, f.Pattern(), gb, wb)
			}
		}
	}
	t.Logf("%d failures", bad)
}

func resolvedMap(r Resolved) map[string]any {
	{
		got := map[string]any{"locale": r.Locale, "calendar": r.Calendar, "numberingSystem": r.NumberingSystem, "timeZone": r.TimeZone}
		set := func(k, v string) {
			if v != "" {
				got[k] = v
			}
		}
		set("hourCycle", r.HourCycle)
		if r.Hour12 != nil {
			got["hour12"] = *r.Hour12
		}
		set("weekday", r.Weekday)
		set("era", r.Era)
		set("year", r.Year)
		set("month", r.Month)
		set("day", r.Day)
		set("dayPeriod", r.DayPeriod)
		set("hour", r.Hour)
		set("minute", r.Minute)
		set("second", r.Second)
		set("timeZoneName", r.TimeZoneName)
		set("dateStyle", r.DateStyle)
		set("timeStyle", r.TimeStyle)
		if r.FractionalSecondDigits > 0 {
			got["fractionalSecondDigits"] = float64(r.FractionalSecondDigits)
		}
		return got
	}
}

func TestExtra(t *testing.T) {
	bad := 0
	recs := readGz(t, "testdata/extra.tsv.gz")
	for _, rec := range recs {
		var m map[string]any
		if err := json.Unmarshal([]byte(rec[2]), &m); err != nil {
			t.Fatal(err)
		}
		o := optionsFromMap(m)
		o.Defaults = map[string]string{"f": "", "t": "time", "a": "all"}[rec[1]]
		ms, _ := strconv.ParseFloat(rec[3], 64)
		f, err := New(rec[0], o)
		if strings.HasPrefix(rec[4], "!") {
			if err == nil {
				bad++
				t.Errorf("%s %s: want error %s, got %q", rec[0], rec[2], rec[4], f.Pattern())
			}
			continue
		}
		if err != nil {
			bad++
			t.Errorf("%s %s: %v", rec[0], rec[2], err)
			continue
		}
		ps, err := f.FormatMillisToParts(ms)
		if err != nil {
			t.Fatal(err)
		}
		var parts []string
		for _, p := range ps {
			parts = append(parts, partCode[p.Type]+p.Value)
		}
		got := strings.Join(parts, "|")
		gb, _ := json.Marshal(resolvedMap(f.Resolved()))
		var want map[string]any
		json.Unmarshal([]byte(rec[5]), &want)
		wb, _ := json.Marshal(want)
		if got != rec[4] || string(gb) != string(wb) {
			bad++
			if bad <= 40 {
				t.Errorf("%s %s %s %s [%s]\n got %q\nwant %q\n got %s\nwant %s", rec[0], rec[1], rec[2], rec[3], f.Pattern(), got, rec[4], gb, wb)
			}
		}
	}
	t.Logf("%d cases, %d failures", len(recs), bad)
}
