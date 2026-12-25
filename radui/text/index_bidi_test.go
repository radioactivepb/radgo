package text_test

import (
	"testing"

	"git.radon.win/radon/radgo/radui/internal/testfont"
	"git.radon.win/radon/radgo/radui/text"
)

// In lines of both directions Index gives an edge of the character that is
// drawn at the point, and past the ends of the line the line's own start or
// end, as Pango, Qt and Chromium do.
func TestIndexMixedDirections(t *testing.T) {
	fs, err := testfont.Fonts()
	if err != nil {
		t.Fatal(err)
	}
	f := text.NewFace(14, fs.Regular...)
	const he = "שלום" // 4 letters of 2 bytes
	for _, c := range []struct {
		s           string
		left, right int
	}{
		{"abc", 0, 3},
		{"name: " + he, 0, 14},
		{he + " abc", 12, 0},
		{"a " + he + " b", 0, 12},
		{he, 8, 0},
	} {
		l := f.Layout(c.s, text.Options{})
		ln := l.Lines[0]
		y := ln.Y - 1
		if got := l.Index(ln.X-30, y); got != c.left {
			t.Errorf("%q: left of the line = %d, want %d", c.s, got, c.left)
		}
		if got := l.Index(ln.X+ln.Width+30, y); got != c.right {
			t.Errorf("%q: right of the line = %d, want %d", c.s, got, c.right)
		}
		hit := map[int]bool{}
		for x := ln.X; x < ln.X+ln.Width; x += 0.25 {
			a, b, ok := l.ClusterAt(x, y)
			if !ok {
				continue
			}
			got := l.Index(x, y)
			if got != a && got != b {
				t.Errorf("%q: x %v is on the character %d..%d, Index = %d", c.s, x, a, b, got)
			}
			hit[got] = true
		}
		for i := range c.s {
			if !hit[i] {
				t.Errorf("%q: no point gives %d", c.s, i)
			}
		}
	}
}

// On a line wrapped at a space, a point past the end is before the space:
// the offset after it is the next line's.
func TestIndexPastWrappedLine(t *testing.T) {
	fs, err := testfont.Fonts()
	if err != nil {
		t.Fatal(err)
	}
	f := text.NewFace(14, fs.Regular...)
	for _, s := range []string{"aaaa bbbb", "שלום עולם"} {
		l := f.Layout(s, text.Options{MaxWidth: f.Layout(s, text.Options{}).Width * 0.7})
		if len(l.Lines) != 2 {
			t.Fatalf("%q: %d lines", s, len(l.Lines))
		}
		ln := l.Lines[0]
		x := ln.X + ln.Width + 50
		if ln.RTL {
			x = ln.X - 50
		}
		if got, want := l.Index(x, ln.Y-1), ln.End-1; got != want {
			t.Errorf("%q: past the first line = %d, want %d", s, got, want)
		}
	}
}
