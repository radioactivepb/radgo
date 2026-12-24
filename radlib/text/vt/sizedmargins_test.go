package vt

import "testing"

// Sized text wider than the margins, with the cursor right of them, wraps
// to a place it does not fit in.
func TestSizedTextOutsideMargins(t *testing.T) {
	for _, in := range []string{
		"\x1b[?69h\x1b[1;2s\x1b[1;10H\x1b]66;w=3;x\x07",
		"\x1b[?69h\x1b[1;2s\x1b[1;10H\x1b]66;s=3;x\x07",
		"\x1b[?69h\x1b[3;4s\x1b[1;9H\x1b]66;w=3;x\x07",
		"\x1b]66;s=2;ab\x07\x1b[?69h\x1b[1;2s\x1b[1;7H\x1b]66;s=2;ab\x07\x1b[2;7H\x1b]66;w=3;x\x07",
	} {
		s := NewScreen(10, 4, &Options{TextSizing: true})
		s.Write([]byte(in)) // must not panic
		if x, _ := s.Cursor(); x < 0 || x >= 10 {
			t.Errorf("%q: cursor at column %d", in, x)
		}
	}
}
