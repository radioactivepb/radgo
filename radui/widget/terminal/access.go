package terminal

import (
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
)

// access fills in the widget's accessibility node: RoleTerminal with
// the visible rows as its text, the caret at the cursor when the cursor
// row is in view, and Editable when typing goes to a program.
func (c *core) access(ac *widget.AccessContext, editable bool) {
	n := ac.Node
	n.Role = a11y.RoleTerminal
	n.States |= a11y.Focusable | a11y.Multiline
	if editable {
		n.States |= a11y.Editable
	} else {
		n.States |= a11y.ReadOnly
	}
	text := c.accessRows()
	t := &a11y.Text{Value: text}
	if editable {
		// The caret at the cursor: its row's start plus the bytes before
		// its column.
		cx, cy := c.scr.Cursor()
		ln := c.scr.LastLine() - int64(c.rows) + 1 + int64(cy)
		if row := int(ln - c.firstShown()); row >= 0 && row < c.rows {
			off := 0
			for i := 0; i < row; i++ {
				j := indexByteFrom(text, '\n', off)
				if j < 0 {
					off = len(text)
					break
				}
				off = j + 1
			}
			var b []byte
			b = c.rowText(b, c.scr.AbsLine(ln)[:min(cx, len(c.scr.AbsLine(ln)))], true)
			t.Caret = min(off+len(b), len(text))
		}
	}
	t.SelStart, t.SelEnd = t.Caret, t.Caret
	n.Text = t
}

func indexByteFrom(s string, b byte, from int) int {
	for i := from; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}
