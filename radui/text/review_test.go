package text

import (
	"strings"
	"testing"
)

// White space never starts a line of its own: it hangs off the line it
// follows, also when that line is a single cluster wider than the layout.
func TestWrapHangingSpace(t *testing.T) {
	dv, _ := testFonts(t)
	f := NewFace(20, dv)
	w := f.Advance("W") * 0.9 // narrower than any one of the letters below
	for _, c := range []struct {
		s    string
		want [][2]int
	}{
		{"WW\n", [][2]int{{0, 1}, {1, 3}, {3, 3}}},
		{"WW  ", [][2]int{{0, 1}, {1, 4}}},
		{"W \tWW", [][2]int{{0, 3}, {3, 4}, {4, 5}}},
	} {
		got := breakLines(f, c.s, w)
		if len(got) != len(c.want) {
			t.Errorf("%q: lines %v, want %v", c.s, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%q: lines %v, want %v", c.s, got, c.want)
				break
			}
		}
	}
}

// Layout, hit testing and carets stay linear in the text: a megabyte
// with no break opportunity (a pasted data URL), a very long single line
// and a document of many paragraphs. Each of these took from tens of
// seconds to minutes before.
func TestLargeText(t *testing.T) {
	dv, _ := testFonts(t)
	f := NewFace(14, dv)
	perLine := 0

	word := strings.Repeat("a", 1<<20)
	l := f.Layout(word, Options{MaxWidth: 500})
	for i, ln := range l.Lines {
		if ln.Width > 500 {
			t.Fatalf("line %d is %v wide", i, ln.Width)
		}
		if i == 0 {
			perLine = ln.End - ln.Start
		} else if i < len(l.Lines)-1 && ln.End-ln.Start != perLine {
			t.Fatalf("line %d holds %d characters, the first %d", i, ln.End-ln.Start, perLine)
		}
	}
	if perLine < 40 || f.Advance(word[:perLine+1]) <= 500 {
		t.Errorf("%d characters per line do not fill the width", perLine)
	}

	l = f.Layout(word[:200000], Options{})
	mid := l.Index(l.Width/2, 0)
	if x, _, _ := l.Caret(mid); mid < 99990 || mid > 100010 || x < l.Width/2-10 || x > l.Width/2+10 {
		t.Errorf("Index at half the width = %d, caret at %v of %v", mid, x, l.Width)
	}

	doc := strings.Repeat("hello world\nשלום\n", 30000)
	l = f.Layout(doc, Options{MaxWidth: 500})
	if len(l.Lines) != 60001 {
		t.Fatalf("%d lines", len(l.Lines))
	}
	if l.Lines[40000].RTL || !l.Lines[40001].RTL {
		t.Error("paragraph directions are off deep in the document")
	}
}

// Truncating looks only at what could fit, so a huge string costs no more
// than a short one.
func TestTruncateLong(t *testing.T) {
	dv, _ := testFonts(t)
	f := NewFace(14, dv)
	short := f.Layout(strings.Repeat("a", 200), Options{MaxWidth: 300, Truncate: true})
	for i := 0; i < 50; i++ {
		long := f.Layout(strings.Repeat("a", 1<<20), Options{MaxWidth: 300, Truncate: true})
		if long.Text != short.Text || long.Width > 300 {
			t.Fatalf("truncated to %q (%v wide), want %q", long.Text, long.Width, short.Text)
		}
	}
	if l := f.Layout("fits", Options{MaxWidth: 300, Truncate: true}); l.Text != "fits" {
		t.Errorf("short text became %q", l.Text)
	}
}

func TestTabWidth(t *testing.T) {
	dv, _ := testFonts(t)
	f := NewFace(14, dv)
	near := func(a, b float64) bool { return a-b < 0.01 && b-a < 0.01 }
	if a, b := f.Advance("\tx"), f.Advance("    x"); !near(a, b) {
		t.Errorf("tab + x is %v wide, four spaces + x %v", a, b)
	}
	f.TabWidth = 8
	if a, b := f.Advance("\t\tx"), f.Advance(strings.Repeat(" ", 16)+"x"); !near(a, b) {
		t.Errorf("two 8-space tabs + x is %v wide, 16 spaces + x %v", a, b)
	}
	// The tab is still one cluster: caret positions skip over it.
	l := f.Layout("\tx", Options{})
	x0, _, _ := l.Caret(0)
	x1, _, _ := l.Caret(1)
	if !near(x1-x0, f.Advance("        ")) {
		t.Errorf("caret after the tab at %v, want %v", x1-x0, f.Advance("        "))
	}
}
