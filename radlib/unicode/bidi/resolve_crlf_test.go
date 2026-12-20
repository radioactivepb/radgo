package bidi

import "testing"

// "\r\n" is a single paragraph separator.
func TestCRLFOneSeparator(t *testing.T) {
	r := Resolve("a\r\nb", Auto)
	var got [][2]int
	for _, p := range r.Paragraphs() {
		got = append(got, [2]int{p.Start, p.End})
	}
	want := [][2]int{{0, 3}, {3, 4}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf(`Resolve("a\r\nb") paragraphs = %v, want %v`, got, want)
	}
	// Lone CR and LF, and LF CR, are still separators of their own.
	for _, c := range []struct {
		s string
		n int
	}{{"a\rb", 2}, {"a\nb", 2}, {"a\n\rb", 3}, {"a\r\n\r\nb", 3}, {"a\r\n", 1}, {"\r\n", 1}} {
		if n := len(Resolve(c.s, Auto).Paragraphs()); n != c.n {
			t.Errorf("Resolve(%q): %d paragraphs, want %d", c.s, n, c.n)
		}
	}
}

// With Auto, the LF of a CRLF after Hebrew belongs to the right-to-left
// paragraph and takes its level (before, it was a paragraph of its own at
// level 0).
func TestCRLFRTLParagraph(t *testing.T) {
	r := Resolve("א\r\n", Auto)
	ps := r.Paragraphs()
	if len(ps) != 1 || ps[0].Start != 0 || ps[0].End != 4 || ps[0].Level != 1 {
		t.Fatalf("paragraphs = %+v, want one [0,4) at level 1", ps)
	}
	levels, order := r.LineLevels(0, 3)
	for i, l := range levels {
		if l != 1 {
			t.Errorf("LineLevels level[%d] = %d, want 1 (levels %v)", i, l, levels)
		}
	}
	if len(levels) != 3 || len(order) != 3 {
		t.Errorf("LineLevels = %v, %v, want 3 code points", levels, order)
	}
	// CRLF stays in one visual run.
	if runs := r.VisualRuns(0, 4); len(runs) != 1 {
		t.Errorf("VisualRuns = %v, want 1 run", runs)
	}
	// CR then NEL are still two separators.
	if n := len(Resolve("a\r\u0085b", Auto).Paragraphs()); n != 3 {
		t.Errorf("a CR NEL b: %d paragraphs, want 3", n)
	}
}
