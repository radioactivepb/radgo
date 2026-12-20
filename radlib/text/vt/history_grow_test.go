package vt

import (
	"fmt"
	"testing"
)

func histText(h *history, i int) string {
	s := ""
	for _, c := range h.at(i) {
		if c.Rune != ' ' {
			s += string(c.Rune)
		}
	}
	return s
}

func pushNum(h *history, i int) {
	l := make([]Cell, 8)
	for j := range l {
		l[j] = blank(Style{})
	}
	for j, r := range fmt.Sprint(i) {
		l[j].Rune = r
	}
	h.push(l)
}

// The ring starts small and grows to its limit, keeping every line.
func TestHistoryGrowsToLimit(t *testing.T) {
	var h history
	h.setCap(1000)
	if len(h.lines) != 0 {
		t.Fatalf("an empty history holds %d slots", len(h.lines))
	}
	for i := range 700 {
		pushNum(&h, i)
		if len(h.lines) > 1000 {
			t.Fatalf("ring grew to %d, past its limit", len(h.lines))
		}
	}
	if h.n != 700 || len(h.lines) >= 1000+1 || len(h.lines) < 700 {
		t.Fatalf("n=%d slots=%d", h.n, len(h.lines))
	}
	for i := 700; i < 2500; i++ {
		pushNum(&h, i)
	}
	if h.n != 1000 || len(h.lines) != 1000 {
		t.Fatalf("n=%d slots=%d, want 1000", h.n, len(h.lines))
	}
	for i := range 1000 {
		if got, want := histText(&h, i), fmt.Sprint(1500+i); got != want {
			t.Fatalf("line %d = %q, want %q", i, got, want)
		}
	}
}

// Raising the limit of a ring that has wrapped keeps the lines in order
// and lets it grow; lowering it keeps the newest.
func TestHistoryLimitChanges(t *testing.T) {
	var h history
	h.setCap(300)
	for i := range 450 {
		pushNum(&h, i)
	}
	h.setCap(2000)
	for i := 450; i < 1200; i++ {
		pushNum(&h, i)
	}
	if h.n != 1050 {
		t.Fatalf("n=%d, want 1050", h.n)
	}
	for i := range h.n {
		if got, want := histText(&h, i), fmt.Sprint(150+i); got != want {
			t.Fatalf("line %d = %q, want %q", i, got, want)
		}
	}
	h.setCap(100)
	if h.n != 100 || histText(&h, 0) != "1100" || histText(&h, 99) != "1199" {
		t.Fatalf("after shrinking: n=%d first=%q last=%q", h.n, histText(&h, 0), histText(&h, 99))
	}
	pushNum(&h, 1200)
	if h.n != 100 || histText(&h, 99) != "1200" || histText(&h, 0) != "1101" {
		t.Fatalf("after a push: n=%d first=%q last=%q", h.n, histText(&h, 0), histText(&h, 99))
	}
	h.setCap(0)
	pushNum(&h, 1)
	if h.n != 0 {
		t.Fatalf("a history of no lines holds %d", h.n)
	}
}
