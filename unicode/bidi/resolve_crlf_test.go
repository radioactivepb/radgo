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
