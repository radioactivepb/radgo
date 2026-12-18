package ics

import (
	"bufio"
	"os"
	"strings"
	"testing"
	"time"
)

// testdata/rrule-dateutil.txt holds random rules with the first 12
// instances (up to 2100) python-dateutil 2.9.0 makes for them, from a
// floating DTSTART. Format: DTSTART RULE | instance...
func TestRuleDateutilVectors(t *testing.T) {
	f, err := os.Open("testdata/rrule-dateutil.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	n := 0
	for sc.Scan() {
		head, want, _ := strings.Cut(sc.Text(), " | ")
		startS, rule, _ := strings.Cut(head, " ")
		got, err := rruleWalls(startS, rule, 12, 2100)
		if err != nil {
			t.Errorf("%s %s: %v", startS, rule, err)
			continue
		}
		if strings.Join(got, " ") != strings.TrimSpace(want) {
			t.Errorf("%s %s\n got %v\nwant %v", startS, rule, got, want)
		}
		n++
	}
	if n < 300 {
		t.Fatalf("only %d vectors", n)
	}
}

// rruleWalls runs one rule from a floating start and returns up to n
// instances in years up to lastYear.
func rruleWalls(start, rule string, n int, lastYear int) ([]string, error) {
	st, err := ParseDateTime(start, time.UTC)
	if err != nil {
		return nil, err
	}
	r, err := ParseRule(rule)
	if err != nil {
		return nil, err
	}
	it, err := newRuleIter(r, st.Unix(), false, &budget{left: 1 << 30})
	if err != nil {
		return nil, err
	}
	it.end = daysFromCivil(int64(lastYear)+1, 1, 1)*secsPerDay - 1
	if !r.Until.IsZero() {
		it.end = min(it.end, wallOf(r.Until))
	}
	got := []string{}
	for len(got) < n {
		w, ok, err := it.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		got = append(got, time.Unix(w, 0).UTC().Format("20060102T150405"))
	}
	return got, nil
}
