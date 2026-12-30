package vt

import "testing"

// The cursor is editing the first line of a multiline command when
// a drag crosses a row boundary before crossing a column boundary.
func TestResizeHeightKeepsInputBelowCursor(t *testing.T) {
	for _, before := range []string{"", "old\r\n"} {
		s, _ := newTest(24, 8)
		s.SetScrollback(100)
		s.SetShellEditing(true)
		s.PtySized(24)
		feed(s, before+"\x1b]133;A\a$ echo first\r\n> second\x1b[A")
		want := allText(s)
		for _, size := range [][2]int{{24, 1}, {24, 8}, {24, 1}, {7, 4}, {24, 8}} {
			s.Resize(size[0], size[1])
			if size[1] == 8 {
				if got := allText(s); got != want {
					t.Errorf("got %q, want %q", got, want)
				}
			}
		}
	}
}
