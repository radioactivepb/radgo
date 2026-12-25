package terminal

import (
	"math"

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
	n.Refuses = a11y.KindsOf(a11y.SetText, a11y.InsertText, a11y.DeleteText, a11y.SetSelection)
	if editable {
		n.States |= a11y.Editable
	} else {
		n.States |= a11y.ReadOnly
	}
	// An editable terminal keeps its empty rows, so the caret can sit on
	// one.
	text := c.accessRows(!editable)
	t := &a11y.Text{Value: text}
	if editable {
		t.Typed = c.typed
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
			l := c.scr.AbsLine(ln)
			b := c.rowText(nil, l[:min(cx, len(l))], true)
			end := indexByteFrom(text, '\n', off)
			if end < 0 {
				end = len(text)
			}
			// Past the row's trailing blanks, the caret is at its end.
			t.Caret = min(off+len(b), end)
		}
	}
	t.SelStart, t.SelEnd = t.Caret, t.Caret
	n.Text = t
	if view := c.bar.View(); view > 0 {
		n.Scroll = &a11y.Scroll{
			Y: c.bar.Offset(), ViewW: n.Bounds.W, ViewH: view,
			ContentW: n.Bounds.W, ContentH: view + c.bar.Max(),
			Step: c.ch,
		}
	}
}

// accessRequest carries out a11y.ScrollTo and a11y.ScrollBy, through the
// scroll bar as a drag of its thumb does.
func (c *core) accessRequest(key int, r a11y.Request) bool {
	switch {
	case key != -1:
		return false
	case r.Kind == a11y.ScrollBy:
		c.bar.SetOffset(c.bar.Offset() + r.Y)
	case r.Kind != a11y.ScrollTo:
		return false
	case !math.IsNaN(r.Y): // NaN leaves it where it is
		c.bar.SetOffset(r.Y)
	}
	return true
}

func indexByteFrom(s string, b byte, from int) int {
	for i := from; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}
