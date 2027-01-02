package vt

import (
	"slices"
	"strings"
	"testing"

	uw "git.radon.win/radon/radgo/radlib/unicode/width"
)

func TestAmbiguousWide(t *testing.T) {
	for _, c := range []struct {
		name, in string
		col      int // of the cursor
		want     []uint8
	}{
		{"circled digit", "①x", 3, []uint8{2, 1}},
		{"box drawing", "─│", 4, []uint8{2, 2}},
		{"Latin and Cyrillic", "éÄж", 5, []uint8{2, 1, 2}},
		{"private use", "\ue0b0", 2, []uint8{2}},
		{"wide and narrow ones", "漢aあ", 5, []uint8{2, 1, 2}},
		{"with an accent", "①\u0301x", 3, []uint8{2, 1}},
		{"accent on ASCII", "a\u0301", 1, []uint8{1}},
		{"line drawing set", "\x1b(0qx\x1b(B─", 4, []uint8{1, 1, 2}},
		{"line drawing set repeated", "\x1b(0q\x1b[3b\x1b(B", 4, []uint8{1, 1, 1, 1}},
		{"repeated", "─\x1b[3b", 8, []uint8{2, 2, 2, 2}},
		{"repeated after the line drawing set", "\x1b(0q\x1b(B─\x1b[2b", 7, []uint8{1, 2, 2, 2}},
		{"text presentation", "\x1b[?2027h☎\ufe0e", 2, []uint8{2}},
		{"emoji presentation", "\x1b[?2027h☎\ufe0f", 2, []uint8{2}},
		{"text presentation of a wide one", "\x1b[?2027h⌚\ufe0e", 1, []uint8{1}},
		{"insert mode", "ab\r\x1b[4h①", 2, []uint8{2, 1, 1}},
	} {
		for _, fast := range []bool{true, false} {
			fastPath = fast
			s := NewScreen(20, 3, nil)
			s.SetAmbiguousWide(true)
			s.Write([]byte(c.in))
			fastPath = true
			x, y := s.Cursor()
			if got := widths(s, y); x != c.col || !slices.Equal(got, c.want) {
				t.Errorf("%s (fast path %v): cursor in column %d, widths %v; want %d, %v", c.name, fast, x, got, c.col, c.want)
			}
		}
	}
}

// It is the front end's setting: a reset keeps it, and what is on the screen
// stays as it was printed.
func TestAmbiguousWideSetting(t *testing.T) {
	s := NewScreen(20, 3, nil)
	s.Write([]byte("①"))
	s.SetAmbiguousWide(true)
	s.Write([]byte("①"))
	if got := widths(s, 0); !slices.Equal(got, []uint8{1, 2}) {
		t.Errorf("widths %v", got)
	}
	s.Write([]byte("\x1bc①\x1b[!p①"))
	if got := widths(s, 0); !slices.Equal(got, []uint8{2, 2}) {
		t.Errorf("after the resets: %v", got)
	}
	s.SetAmbiguousWide(false)
	s.Write([]byte("①"))
	if got := widths(s, 0); !slices.Equal(got, []uint8{2, 2, 1}) {
		t.Errorf("off again: %v", got)
	}
}

// What the shell's line editor counts goes first.
func TestAmbiguousWideAtPrompt(t *testing.T) {
	s := NewScreen(20, 3, nil)
	s.SetAmbiguousWide(true)
	s.SetLineEditorWidth(uw.Rune)
	s.Write([]byte(markA + "①\r\n\x1b]133;C\a①"))
	if a, b := widths(s, 0), widths(s, 1); !slices.Equal(a, []uint8{1}) || !slices.Equal(b, []uint8{2}) {
		t.Errorf("prompt %v, output %v", a, b)
	}
}

// Text wraps, reflows and comes out of the history and of Text as other wide
// characters do.
func TestAmbiguousWideWraps(t *testing.T) {
	s := NewScreen(5, 2, &Options{Scrollback: 10})
	s.SetAmbiguousWide(true)
	s.Write([]byte("①②③④⑤\r\nx"))
	s.Resize(7, 2)
	s.Resize(20, 2)
	got := s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: 19})
	if strings.TrimSpace(got) != "①②③④⑤\nx" {
		t.Errorf("text %q", got)
	}
}

// Text of other sizes: the width a program gives is kept, and one it leaves
// to the terminal follows the setting.
func TestAmbiguousWideSizedText(t *testing.T) {
	for _, c := range []struct {
		in  string
		col int
	}{
		{"\x1b]66;s=1;①\a", 2},
		{"\x1b]66;w=1;①\a", 1},
		{"\x1b]66;w=2;①\a", 2},
		{"\x1b]66;s=2;①\a", 4},
		{"\x1b]66;s=2:w=1;①\a", 2},
	} {
		s := NewScreen(20, 3, &Options{TextSizing: true})
		s.SetAmbiguousWide(true)
		s.Write([]byte(c.in))
		if x, _ := s.Cursor(); x != c.col {
			t.Errorf("%q: cursor in column %d, want %d", c.in, x, c.col)
		}
	}
}
