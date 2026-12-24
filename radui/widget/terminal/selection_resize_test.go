package terminal

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/text/vt"
)

// A selection up to the end of a line keeps its last character when the
// window gets so narrow that the line fills its last row to the right edge,
// and does not grow when only a part was selected (#311).
func TestSelectionKeepsItsEnd(t *testing.T) {
	const text = "abcdefghij"
	resize := map[string]func(c *core, cols int){
		"plain": func(c *core, cols int) { c.resize(cols, 24) },
		// As a View does with a shell, which draws its line again.
		"at a redraw": func(c *core, cols int) {
			c.scr.SetShellEditing(true)
			c.scr.ResizeAtRedraw(cols, 24, c.tracked()...)
			c.scr.Write([]byte("\r\x1b[K$ "))
			if !c.scr.TakeResized() {
				t.Fatal("the size was not taken")
			}
			c.sized()
		},
	}
	for name, resize := range resize {
		for _, sel := range []struct {
			from, to int
			line     bool
		}{{0, 10, true}, {0, 10, false}, {0, 9, false}, {0, 5, false}, {2, 4, false}, {5, 6, false}} {
			o := NewOutput(nil)
			o.Write([]byte(text + "\n\x1b[?2004h$ "))
			c := o.c
			c.resize(80, 24)
			ln := c.scr.FirstLine()
			a, b := vt.Pos{Line: ln, Col: sel.from}, vt.Pos{Line: ln, Col: sel.to}
			if sel.line {
				a, b = c.lineAround(ln)
			}
			// The end first, as when it is dragged to the left.
			c.sel = selection{on: true, a: b, b: a, wa: b, wb: b}
			for _, cols := range []int{5, 10, 4, 3, 5, 1, 9, 10, 80, 10} {
				resize(c, cols)
				if got, want := o.SelectedText(), text[sel.from:sel.to]; got != want {
					t.Errorf("%s: %+v at %d columns: selected %q, want %q", name, sel, cols, got, want)
				}
			}
		}
	}
}
