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

// A drag may pass through several widths too small to display the
// saved column. Its trailing spaces must not push the next line down.
func TestResizeSavedCursorAcrossDrag(t *testing.T) {
	for _, tt := range []struct{ name, text, want string }{
		{"short line", "ab\x1b[10G", "ab       X"},
		{"wrapped line", "abcdef     ", "abcdef     X"},
		{"wide rune", "abc界     ", "abc界     X"},
		{"old edge", "ab          ", "ab          X"},
		{"no wrap", "\x1b[?7lab\x1b[10G", "ab       X"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := NewScreen(12, 8, nil)
			feed(s, tt.text+"\x1b7\r\nend")
			for _, cols := range []int{4, 3, 5, 3, 8, 14} {
				s.Resize(cols, 8)
				checkGrid(t, s)
			}
			feed(s, "\x1b8X")
			checkGrid(t, s)
			expectRows(t, s, tt.want, "end")
		})
	}
}

func TestResizeSavedCursorClipped(t *testing.T) {
	s := NewScreen(12, 6, nil)
	feed(s, "ab\x1b[10G\x1b7\r\nend")
	p := Pos{Line: 0, Col: 9}
	s.Resize(4, 6, &p)
	expectRows(t, s, "ab", "end")
	if p != (Pos{Line: 0, Col: 3}) {
		t.Fatalf("tracked position = %v, want {0 3}", p)
	}
	feed(s, "\x1b8")
	if s.cur.x != 3 || !s.cur.wrapNext {
		t.Fatalf("restored x=%d wrap=%v, want 3 and pending wrap", s.cur.x, s.cur.wrapNext)
	}
	feed(s, "\x1b[2G\x1b7\r\n")
	s.Resize(12, 6)
	feed(s, "\x1b8X")
	expectRows(t, s, "aX", "end")
}
