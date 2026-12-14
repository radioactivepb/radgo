package vt

import (
	"fmt"
	"strings"
	"testing"
)

func searchScreen(t *testing.T, cols, rows int, text string) *Screen {
	t.Helper()
	s := NewScreen(cols, rows, nil)
	s.SetScrollback(1000)
	s.Write([]byte(text))
	return s
}

func matcher(t *testing.T, q Query) *Matcher {
	t.Helper()
	m, err := NewMatcher(q)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (mt Match) String() string {
	return fmt.Sprintf("%d:%d-%d:%d", mt.Start.Line, mt.Start.Col, mt.End.Line, mt.End.Col)
}

func matchesIn(s *Screen, m *Matcher) string {
	var out []string
	for _, mt := range s.FindIn(m, s.FirstLine(), s.LastLine(), nil) {
		out = append(out, mt.String())
	}
	return strings.Join(out, " ")
}

func TestSearchHistoryAndScreen(t *testing.T) {
	// 4 rows: "one" and "two" scroll into history.
	s := searchScreen(t, 10, 4, "one\r\ntwo foo\r\nthree\r\nFOO four\r\nfive\r\nsix foo")
	if s.HistoryLen() != 2 {
		t.Fatalf("history %d, want 2", s.HistoryLen())
	}
	m := matcher(t, Query{Text: "foo"})
	if got, want := matchesIn(s, m), "1:4-1:6 3:0-3:2 5:4-5:6"; got != want {
		t.Errorf("matches %s, want %s", got, want)
	}
	cs := matcher(t, Query{Text: "foo", CaseSensitive: true})
	if got, want := matchesIn(s, cs), "1:4-1:6 5:4-5:6"; got != want {
		t.Errorf("case-sensitive matches %s, want %s", got, want)
	}
}

func TestSearchFindDirections(t *testing.T) {
	s := searchScreen(t, 10, 4, "a x\r\nb x\r\nc x\r\nd x\r\ne x")
	m := matcher(t, Query{Text: "x"})
	first, last := s.FirstLine(), s.LastLine()
	// Backward from past the bottom finds the last one.
	mt, ok := s.Find(m, Pos{last, 99}, -1)
	if !ok || mt.Start != (Pos{last, 2}) {
		t.Fatalf("back from bottom: %v %v", mt, ok)
	}
	// Backward inclusive of from itself.
	if mt2, _ := s.Find(m, mt.Start, -1); mt2 != mt {
		t.Errorf("inclusive back: %v", mt2)
	}
	// Strictly before: one line up.
	mt2, _ := s.Find(m, Pos{mt.Start.Line, mt.Start.Col - 1}, -1)
	if mt2.Start != (Pos{last - 1, 2}) {
		t.Errorf("previous: %v", mt2)
	}
	// Wraps from the top to the bottom.
	mt3, _ := s.Find(m, Pos{first, 1}, -1)
	if mt3.Start != (Pos{last, 2}) {
		t.Errorf("wrap back: %v", mt3)
	}
	// Forward wraps from the bottom to the top.
	mt4, _ := s.Find(m, Pos{last, 3}, 1)
	if mt4.Start != (Pos{first, 2}) {
		t.Errorf("wrap forward: %v", mt4)
	}
	if _, ok := s.Find(matcher(t, Query{Text: "zzz"}), Pos{last, 0}, -1); ok {
		t.Error("found a missing string")
	}
	if _, ok := s.Find(matcher(t, Query{}), Pos{last, 0}, -1); ok {
		t.Error("empty query matched")
	}
}

func TestSearchWrappedLines(t *testing.T) {
	// "hello world" wraps after "hello wo" at 8 columns.
	s := searchScreen(t, 8, 3, "hello world\r\nnext")
	m := matcher(t, Query{Text: "world"})
	if got, want := matchesIn(s, m), "0:6-1:2"; got != want {
		t.Errorf("wrapped match %s, want %s", got, want)
	}
	// A hard line break doesn't join: "wo" + "rld" on separate lines.
	s2 := searchScreen(t, 8, 3, "hello wo\r\nrld")
	if got := matchesIn(s2, m); got != "" {
		t.Errorf("matched across a hard break: %s", got)
	}
	// FindIn over just the second row still reports the match that
	// started on the first.
	if got := s.FindIn(m, 1, 1, nil); len(got) != 1 {
		t.Errorf("FindIn on the continuation row: %v", got)
	}
	// Trailing blanks don't match, wrapped spaces do.
	if got := matchesIn(s, matcher(t, Query{Text: "next "})); got != "" {
		t.Errorf("matched trailing blanks: %s", got)
	}
}

func TestSearchWideAndClusters(t *testing.T) {
	s := searchScreen(t, 20, 3, "ab日本語cd\r\néx")
	m := matcher(t, Query{Text: "本語c"})
	// 日 at 2-3, 本 4-5, 語 6-7, c 8.
	if got, want := matchesIn(s, m), "0:4-0:8"; got != want {
		t.Errorf("wide match %s, want %s", got, want)
	}
	m2 := matcher(t, Query{Text: "語"})
	if got, want := matchesIn(s, m2), "0:6-0:7"; got != want {
		t.Errorf("wide end %s, want %s", got, want)
	}
	// e + combining acute is one cell; searching for the cluster finds it.
	m3 := matcher(t, Query{Text: "éx"})
	if got, want := matchesIn(s, m3), "1:0-1:1"; got != want {
		t.Errorf("cluster match %s, want %s", got, want)
	}
}

func TestSearchRegex(t *testing.T) {
	s := searchScreen(t, 30, 3, "id=42 ID=7 name=x")
	m := matcher(t, Query{Text: `id=\d+`, Regex: true})
	if got, want := matchesIn(s, m), "0:0-0:4 0:6-0:9"; got != want {
		t.Errorf("regex %s, want %s", got, want)
	}
	if _, err := NewMatcher(Query{Text: "(", Regex: true}); err == nil {
		t.Error("bad regex compiled")
	}
	// Empty matches are skipped.
	if got := matchesIn(s, matcher(t, Query{Text: "x*", Regex: true})); got != "0:16-0:16" {
		t.Errorf("x*: %s", got)
	}
	// Non-ASCII text keeps cell positions right.
	s2 := searchScreen(t, 30, 3, "café über")
	if got, want := matchesIn(s2, matcher(t, Query{Text: "Ü.er", Regex: true})), "0:5-0:8"; got != want {
		t.Errorf("unicode regex %s, want %s", got, want)
	}
	if got, want := matchesIn(s2, matcher(t, Query{Text: "ÜBER"})), "0:5-0:8"; got != want {
		t.Errorf("unicode fold %s, want %s", got, want)
	}
}

func TestSearchStableAcrossOutput(t *testing.T) {
	s := searchScreen(t, 10, 3, "needle\r\n")
	m := matcher(t, Query{Text: "needle"})
	mt, ok := s.Find(m, Pos{s.LastLine(), 99}, -1)
	if !ok {
		t.Fatal("not found")
	}
	s.Write([]byte("1\r\n2\r\n3\r\n4\r\n"))
	mt2, ok := s.Find(m, Pos{s.LastLine(), 99}, -1)
	if !ok || mt2 != mt {
		t.Errorf("after output: %v, want %v", mt2, mt)
	}
}

func TestSearchAltScreen(t *testing.T) {
	s := searchScreen(t, 10, 3, "hist1\r\nhist2\r\nhist3\r\nhist4\r\n\x1b[?1049h\x1b[Halt")
	m := matcher(t, Query{Text: "hist"})
	if got := matchesIn(s, m); got != "" {
		t.Errorf("alt screen searched history: %s", got)
	}
	if got := matchesIn(s, matcher(t, Query{Text: "alt"})); got == "" {
		t.Error("alt screen text not found")
	}
}

func TestSearch100kLines(t *testing.T) {
	if testing.Short() {
		t.Skip("big history")
	}
	// The scan is bound by memory speed, so the test does not set a time:
	// it compares a scan over 10k lines with one over 100k lines in the
	// same run. A scan that is not linear would cost far more than 10 times
	// as much; the limit of 30 leaves room for a noisy machine, and
	// scalingRatio makes load on the machine slow both sizes alike.
	const small, big, maxRatio = 10000, 100000, 30.0
	build := func(n int) *Screen {
		s := NewScreen(100, 40, nil)
		s.SetScrollback(n)
		var b strings.Builder
		b.WriteString("the needle is here\r\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "line %d of a fairly ordinary log with some words in it, nothing to see\r\n", i)
		}
		s.Write([]byte(b.String()))
		return s
	}
	sSmall, sBig := build(small), build(big)
	for _, q := range []Query{{Text: "needle"}, {Text: "NEEDLE"}, {Text: "ne+dle", Regex: true}} {
		m := matcher(t, q)
		find := func(s *Screen) func() {
			return func() {
				if _, ok := s.Find(m, Pos{s.LastLine(), 0}, -1); !ok {
					t.Errorf("%+v: not found at the top of the history", q)
				}
			}
		}
		dSmall, dBig, ratio := scalingRatio(7, find(sSmall), find(sBig))
		t.Logf("%+v: %d lines %v, %d lines %v, ratio %.1f", q, small, dSmall, big, dBig, ratio)
		if ratio > maxRatio {
			t.Errorf("%+v: %d lines took %.1f times as long as %d (%v and %v), want under %.0f times", q, big, ratio, small, dBig, dSmall, maxRatio)
		}
	}
}
