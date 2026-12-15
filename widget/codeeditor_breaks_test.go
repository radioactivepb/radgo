package widget

import (
	"strings"
	"testing"
)

// Radui-go issue #173: the buffer ends a line only at "\n", but a lone
// CR, VT, FF, NEL, U+2028 or U+2029 made the text layout break the row
// in two: twice the line height, its second half drawn over the next
// line, and carets after the break back at x=0.
func TestCodeEditorLineSeparators(t *testing.T) {
	for _, sep := range []string{"\r", "\v", "\f", "\u0085", " ", " "} {
		c, _, _ := newTestCode(t, "ab"+sep+"cd\nxy")
		r := c.row(0)
		if len(r.lay.Lines) != 1 {
			t.Errorf("%q: line 0 laid out as %d lines", sep, len(r.lay.Lines))
		}
		n := len("ab" + sep)
		if x2, x3 := c.caretX(0, 2), c.caretX(0, n+1); !(x3 > x2) {
			t.Errorf("%q: caret after the break at x=%v, before it at %v", sep, x3, x2)
		}
		if c.Text() != "ab"+sep+"cd\nxy" {
			t.Errorf("%q: text changed to %q", sep, c.Text())
		}
	}
}

// The same for a long line laid out in chunks, and after an edit
// patches its chunks.
func TestCodeEditorLongLineSeparators(t *testing.T) {
	line := strings.Repeat("abc de\rf ", 3000)
	c, r, _ := newTestCode(t, line+"\nxy")
	r.Frame()
	check := func(when string) {
		row := c.row(0)
		if row.pieces == nil {
			t.Fatalf("%s: line not laid out in chunks", when)
		}
		for _, p := range row.pieces {
			if lines := len(p.layout().Lines); lines != 1 {
				t.Fatalf("%s: chunk at %d laid out as %d lines", when, p.at, lines)
			}
		}
	}
	check("opened")
	c.Replace(5000, 5000, "x y\rz")
	check("edited")
}
