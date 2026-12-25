package vt

import (
	"slices"
	"testing"

	uw "git.radon.win/radon/radgo/radlib/unicode/width"
)

// appleZsh counts as zsh on macOS does: two cells for a flag's letter, one for
// a tag. It knows no joiner.
func appleZsh(r rune) int {
	switch {
	case r >= 0x1F1E6 && r <= 0x1F1FF:
		return 2
	case r >= 0xE0020 && r <= 0xE007F:
		return 1
	case r == 0x200D:
		return -1
	}
	return uw.Rune(r)
}

// widths are the cells that the characters on row y take.
func widths(s *Screen, y int) (out []uint8) {
	cols, _ := s.Size()
	for x := range cols {
		if c := s.Cell(x, y); c.Width > 0 && c.Rune != ' ' && c.Rune != 0 {
			out = append(out, c.Width)
		}
	}
	return out
}

func TestSetLineEditorWidth(t *testing.T) {
	const (
		legacy = "\x1b[?2027l"
		flag   = "\U0001F1FA\U0001F1F8"
		tagged = "\U0001F3F4\U000E0067\U000E007F"
		end    = "\r\n\x1b]133;C\a"
	)
	for _, c := range []struct {
		name, in string
		fn       func(rune) int
		col      int // of the cursor
		want     []uint8
	}{
		{"flag at the prompt", legacy + markA + flag, appleZsh, 4, []uint8{2, 2}},
		{"tags at the prompt", legacy + markA + tagged, appleZsh, 4, []uint8{2, 1, 1}},
		{"a character it doesn't know", legacy + markA + "\U0001F469\u200D\U0001F4BB", appleZsh, 4, []uint8{2, 2}},
		{"after B", legacy + markA + "\x1b]133;B\a" + flag, appleZsh, 4, []uint8{2, 2}},
		{"no function", legacy + markA + flag, nil, 2, []uint8{1, 1}},
		{"by clusters", "\x1b[?2027h" + markA + flag, appleZsh, 2, []uint8{2}},
		{"no prompt", legacy + flag, appleZsh, 2, []uint8{1, 1}},
		{"output", legacy + markA + end + flag, appleZsh, 2, []uint8{1, 1}},
		{"next prompt", legacy + markA + end + "\x1b]133;D\a" + markA + flag, appleZsh, 4, []uint8{2, 2}},
		{"other screen", legacy + markA + "\x1b[?1049h" + flag, appleZsh, 2, []uint8{1, 1}},
		{"a common letter", legacy + markA + "\u00e9\u6f22", func(r rune) int { return 3 - uw.Rune(r) }, 3, []uint8{2, 1}},
		{"after a reset", legacy + markA + "\x1bc" + legacy + flag, appleZsh, 2, []uint8{1, 1}},
	} {
		s := NewScreen(20, 4, nil)
		s.SetLineEditorWidth(c.fn)
		s.Write([]byte(c.in))
		x, y := s.Cursor()
		if got := widths(s, y); x != c.col || !slices.Equal(got, c.want) {
			t.Errorf("%s: cursor in column %d, widths %v; want %d, %v", c.name, x, got, c.col, c.want)
		}
	}
}

// What zsh does on Enter after a pasted flag: it goes back to the start of its
// line by its own count and draws it again. The text comes out once.
func TestSetLineEditorWidthRedraw(t *testing.T) {
	s := NewScreen(40, 4, nil)
	s.SetLineEditorWidth(appleZsh)
	line := `echo "[` + "\U0001F1FA\U0001F1F8" + `]"`
	s.Write([]byte("\x1b[?2027l" + markA + "> \x1b]133;B\a\x1b[7m" + line + "\x1b[m\x1b[13D" + line))
	if got, want := s.Text(Pos{}, Pos{Col: 40}), "> "+line; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}
