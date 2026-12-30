package vt

import "testing"

// A program can save its place at the end of a line, move away to
// update another row and resume printing after the window changes size.
func TestResizeSavedCursorAtEdge(t *testing.T) {
	for _, tt := range []struct {
		name          string
		before, after int
		text          string
	}{
		{"wider", 6, 9, "abcdef"},
		{"wide rune", 6, 9, "abcd界"},
		{"narrower", 6, 3, "abcdef"},
		{"new edge", 9, 6, "abcdef"},
		{"trailing blanks", 6, 3, "abcd  "},
		{"inside row", 9, 4, "abcdef"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := NewScreen(tt.before, 6, nil)
			feed(s, tt.text+"\x1b7\r\n")
			s.Resize(tt.after, 6)
			feed(s, "\x1b8X")
			checkGrid(t, s)
			if got, want := allText(s), tt.text+"X"; got != want {
				t.Fatalf("after restore: got %q, want %q", got, want)
			}
		})
	}
}

func TestHeightResizeSavedCursor(t *testing.T) {
	s := NewScreen(8, 4, &Options{Scrollback: 10})
	feed(s, "a\r\nb\r\nc\x1b7\r\nd")
	s.Resize(8, 2)
	feed(s, "\x1b8X")
	expectRows(t, s, "a", "b", "cX", "d")
}

func TestResizeAltSavedCursor(t *testing.T) {
	s := NewScreen(6, 4, nil)
	feed(s, "\x1b[?1049habcdef\x1b7\r\n")
	s.Resize(9, 4)
	feed(s, "\x1b8X")
	expectRows(t, s, "abcdefX")
}

func TestResizeAlternatePendingWrap(t *testing.T) {
	s := NewScreen(6, 4, nil)
	feed(s, "\x1b[?1049habcdef")
	s.Resize(9, 4)
	feed(s, "X")
	expectRows(t, s, "abcdefX")
}

func TestResizeHiddenSavedCursor(t *testing.T) {
	s := NewScreen(6, 4, nil)
	feed(s, "abcdef\x1b7\r\n\x1b[?47h")
	s.Resize(9, 4)
	feed(s, "\x1b[?47l\x1b8X")
	expectRows(t, s, "abcdefX")
}

func TestResizeHiddenPrimaryHeight(t *testing.T) {
	s := NewScreen(8, 4, &Options{Scrollback: 10})
	feed(s, "a\r\nb\r\nc\r\nd\x1b[?1049h")
	s.Resize(8, 2)
	feed(s, "\x1b[?1049lX")
	expectRows(t, s, "a", "b", "c", "dX")
}
