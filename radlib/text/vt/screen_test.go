package vt

import (
	"fmt"
	"strings"
	"testing"
	"unsafe"
)

// text returns the screen as lines with trailing spaces trimmed.
func text(s *Screen) string {
	var b strings.Builder
	for y := 0; y < s.rows; y++ {
		var l strings.Builder
		for _, c := range s.Line(y) {
			if c.Width == 0 {
				continue
			}
			l.WriteString(s.CellText(c)) // a spacer reads as a blank
		}
		b.WriteString(strings.TrimRight(l.String(), " "))
		if y < s.rows-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// zshIf is the shell a test runs: zsh, or one that sends OSC 133 marks.
func zshIf(zsh bool) ShellKind {
	if zsh {
		return ShellZsh
	}
	return ShellOther
}

func newTest(cols, rows int) (*Screen, *[]byte) {
	var replies []byte
	s := NewScreen(cols, rows, &Options{OnReply: func(b []byte) { replies = append(replies, b...) }})
	return s, &replies
}

func feed(s *Screen, str string) { s.Write([]byte(str)) }

func expect(t *testing.T, s *Screen, want string) {
	t.Helper()
	if got := text(s); got != want {
		t.Errorf("screen mismatch\n got:\n%s\nwant:\n%s", got, want)
	}
}

func expectCursor(t *testing.T, s *Screen, x, y int) {
	t.Helper()
	if cx, cy := s.Cursor(); cx != x || cy != y {
		t.Errorf("cursor at %d,%d, want %d,%d", cx, cy, x, y)
	}
}

func TestPrintAndNewline(t *testing.T) {
	s, _ := newTest(10, 3)
	feed(s, "hello\r\nworld")
	expect(t, s, "hello\nworld\n")
	expectCursor(t, s, 5, 1)
}

func TestAutowrap(t *testing.T) {
	s, _ := newTest(5, 3)
	feed(s, "abcde")
	expectCursor(t, s, 4, 0) // pending wrap, cursor stays on last column
	feed(s, "f")
	expect(t, s, "abcde\nf\n")
	expectCursor(t, s, 1, 1)
}

func TestNoAutowrap(t *testing.T) {
	s, _ := newTest(5, 2)
	feed(s, "\x1b[?7labcdefg")
	expect(t, s, "abcdg\n")
}

func TestScrollAtBottom(t *testing.T) {
	s, _ := newTest(5, 3)
	feed(s, "1\r\n2\r\n3\r\n4")
	expect(t, s, "2\n3\n4")
}

func TestScrollRegion(t *testing.T) {
	s, _ := newTest(5, 4)
	feed(s, "a\r\nb\r\nc\r\nd")
	feed(s, "\x1b[2;3r") // region rows 2-3
	feed(s, "\x1b[3;1H") // bottom of region
	feed(s, "\n")        // scroll inside region only
	expect(t, s, "a\nc\n\nd")
}

func TestCursorMovement(t *testing.T) {
	s, _ := newTest(10, 5)
	feed(s, "\x1b[3;4H")
	expectCursor(t, s, 3, 2)
	feed(s, "\x1b[2A")
	expectCursor(t, s, 3, 0)
	feed(s, "\x1b[10B")
	expectCursor(t, s, 3, 4)
	feed(s, "\x1b[100C")
	expectCursor(t, s, 9, 4)
	feed(s, "\x1b[G")
	expectCursor(t, s, 0, 4)
}

func TestEraseLine(t *testing.T) {
	s, _ := newTest(10, 1)
	feed(s, "abcdefgh\x1b[4G\x1b[K")
	expect(t, s, "abc")
	feed(s, "\rabcdefgh\x1b[4G\x1b[1K")
	expect(t, s, "    efgh")
}

func TestEraseDisplay(t *testing.T) {
	s, _ := newTest(5, 3)
	feed(s, "aaa\r\nbbb\r\nccc\x1b[2;2H\x1b[J")
	expect(t, s, "aaa\nb\n")
	feed(s, "\x1b[2J")
	expect(t, s, "\n\n")
}

func TestInsertDeleteChars(t *testing.T) {
	s, _ := newTest(8, 1)
	feed(s, "abcdef\x1b[3G\x1b[2@")
	expect(t, s, "ab  cdef")
	feed(s, "\x1b[3P")
	expect(t, s, "abdef")
}

func TestInsertDeleteLines(t *testing.T) {
	s, _ := newTest(3, 4)
	feed(s, "a\r\nb\r\nc\r\nd\x1b[2;1H\x1b[L")
	expect(t, s, "a\n\nb\nc")
	feed(s, "\x1b[2M")
	expect(t, s, "a\nc\n\n")
}

func TestTabs(t *testing.T) {
	s, _ := newTest(20, 1)
	feed(s, "a\tb")
	expectCursor(t, s, 9, 0)
	expect(t, s, "a       b")
}

func TestBackspace(t *testing.T) {
	s, _ := newTest(10, 1)
	feed(s, "abc\b\bX")
	expect(t, s, "aXc")
}

func TestWideChars(t *testing.T) {
	s, _ := newTest(5, 2)
	feed(s, "a世b")
	expect(t, s, "a世b\n")
	expectCursor(t, s, 4, 0)
	// A wide char that doesn't fit on the last column wraps.
	feed(s, "界")
	expect(t, s, "a世b\n界")
	// Overwriting half a wide char blanks the other half.
	feed(s, "\x1b[1;3HZ")
	expect(t, s, "a Zb\n界")
}

func TestUTF8SplitAcrossWrites(t *testing.T) {
	s, _ := newTest(5, 1)
	b := []byte("é")
	s.Write(b[:1])
	s.Write(b[1:])
	expect(t, s, "é")
}

func TestSGR(t *testing.T) {
	s, _ := newTest(10, 1)
	feed(s, "\x1b[1;31mA\x1b[38;5;200mB\x1b[38;2;1;2;3mC\x1b[48:2::4:5:6mD\x1b[0mE")
	if c := s.Cell(0, 0); c.Style.Attr&AttrBold == 0 || c.Style.FG != Indexed(1) {
		t.Errorf("A style = %+v", c.Style)
	}
	if c := s.Cell(1, 0); c.Style.FG != Indexed(200) {
		t.Errorf("B style = %+v", c.Style)
	}
	if c := s.Cell(2, 0); c.Style.FG != RGB(1, 2, 3) {
		t.Errorf("C style = %+v", c.Style)
	}
	if c := s.Cell(3, 0); c.Style.BG != RGB(4, 5, 6) {
		t.Errorf("D style = %+v", c.Style)
	}
	if c := s.Cell(4, 0); c.Style != (Style{}) {
		t.Errorf("E style = %+v", c.Style)
	}
}

func TestAltScreen(t *testing.T) {
	s, _ := newTest(5, 2)
	feed(s, "main")
	feed(s, "\x1b[?1049h")
	expect(t, s, "\n")
	feed(s, "alt")
	feed(s, "\x1b[?1049l")
	expect(t, s, "main\n")
	expectCursor(t, s, 4, 0)
}

func TestReplies(t *testing.T) {
	s, r := newTest(10, 5)
	feed(s, "\x1b[3;4H\x1b[6n\x1b[c")
	if got := string(*r); got != "\x1b[3;4R\x1b[?62;4;21;22;28c" {
		t.Errorf("replies = %q", got)
	}
}

func TestOSCTitle(t *testing.T) {
	s, _ := newTest(10, 1)
	feed(s, "\x1b]0;my title\x07x\x1b]2;other\x1b\\y")
	if s.Title() != "other" {
		t.Errorf("title = %q", s.Title())
	}
	expect(t, s, "xy")
}

func TestUnknownSequencesIgnored(t *testing.T) {
	s, _ := newTest(10, 1)
	feed(s, "\x1bP1$r0m\x1b\\a\x1b[>4;1mb\x1b[2 qc")
	expect(t, s, "abc")
}

func TestResizeKeepsCursorVisible(t *testing.T) {
	s, _ := newTest(5, 4)
	feed(s, "1\r\n2\r\n3\r\n4")
	s.Resize(3, 2)
	expect(t, s, "3\n4")
	expectCursor(t, s, 1, 1)
	s.Resize(6, 3)
	expect(t, s, "3\n4\n")
}

func TestReverseIndex(t *testing.T) {
	s, _ := newTest(3, 3)
	feed(s, "a\r\nb\r\nc\x1b[H\x1bM")
	expect(t, s, "\na\nb")
}

func TestCombiningMarks(t *testing.T) {
	s := NewScreen(10, 2, &Options{OnReply: func([]byte) {}})
	// e + acute composes to é; q + acute has no precomposed form.
	s.Write([]byte("éq̣́x"))
	if c := s.Cell(0, 0); c.Rune != 'é' {
		t.Errorf("cell 0 = %q, want é", s.CellText(c))
	}
	if c := s.Cell(1, 0); !IsCluster(c.Rune) || s.CellText(c) != "q̣́" && s.CellText(c) != "q̣́" {
		t.Errorf("cell 1 = %q, want a q cluster", s.CellText(c))
	}
	if c := s.Cell(2, 0); c.Rune != 'x' {
		t.Errorf("cell 2 = %q, want x", s.CellText(c))
	}
	if x, _ := s.Cursor(); x != 3 {
		t.Errorf("cursor at %d, want 3", x)
	}
	// A mark at the right edge attaches to the last cell, not the next line.
	s.Write([]byte("\r\nabcdefghij\u0302"))
	if c := s.Cell(9, 1); c.Rune != 'ĵ' {
		t.Errorf("edge cell = %q, want ĵ", s.CellText(c))
	}
	// Wide characters take the mark on their first half.
	s.Write([]byte("\x1b[H\x1b[2J世́"))
	if c := s.Cell(0, 0); !IsCluster(c.Rune) || s.Base(c.Rune) != '世' || c.Width != 2 {
		t.Errorf("wide cell = %q width %d", s.CellText(c), c.Width)
	}
	// Selection text keeps the marks.
	if got := s.Text(s.ViewToPos(0, 0, 0), s.ViewToPos(9, 0, 0)); got != "世́" {
		t.Errorf("text = %q", got)
	}
}

// SGR 58/59 (underline colour) and colon sub-parameters of codes we don't
// know must not be read as codes of their own (0 would reset the style,
// 5 would turn on blink).
func TestSGRSubParametersDontLeak(t *testing.T) {
	base := Style{FG: Indexed(1), BG: Indexed(4), Attr: AttrBold}
	for _, seq := range []string{
		"58:2::255:0:0", "58:2:255:0:0", "58;2;255;0;0", "58;5;1", "58:5:1", "59",
		"73:1:2", "58:2::255:0:0;59", "38:9:0:5", "58:5", "58:2:0:5", "58",
	} {
		s, _ := newTest(10, 2)
		feed(s, "\x1b[1;31;44m\x1b["+seq+"m")
		got := s.cur.style
		got.UL = 0 // the underline colour may change; nothing else may
		if got != base {
			t.Errorf("CSI %sm changed the style to %+v", seq, s.cur.style)
		}
	}
}

func TestSGRColonForms(t *testing.T) {
	tests := []struct {
		seq  string
		want Style
	}{
		{"1;4:3;31", Style{FG: Indexed(1), Attr: AttrBold.WithUnderline(UnderlineCurly)}},
		{"4;4:0;3", Style{Attr: AttrItalic}},
		{"38:2::1:2:3;1", Style{FG: RGB(1, 2, 3), Attr: AttrBold}},
		{"38:2:1:2:3;1", Style{FG: RGB(1, 2, 3), Attr: AttrBold}},
		{"38;2;1;2;3;1", Style{FG: RGB(1, 2, 3), Attr: AttrBold}},
		{"48:5:200;3", Style{BG: Indexed(200), Attr: AttrItalic}},
		{"48;5;200;3", Style{BG: Indexed(200), Attr: AttrItalic}},
		{"58:2::9:9:9;38;5;7;4", Style{FG: Indexed(7), Attr: Attr(0).WithUnderline(UnderlineSingle), UL: ulPaletteEnd}},
		{"58;2;9;9;9;7", Style{Attr: AttrReverse, UL: ulPaletteEnd}},
		{"58;5;9;7", Style{Attr: AttrReverse, UL: 10}},
		{"38;5", Style{}},
		{"38;2;1;2", Style{}},
	}
	for _, tt := range tests {
		s, _ := newTest(10, 2)
		feed(s, "\x1b["+tt.seq+"m")
		if s.cur.style != tt.want {
			t.Errorf("CSI %sm: style %+v, want %+v", tt.seq, s.cur.style, tt.want)
		}
	}
}

func TestDECSpecialGraphics(t *testing.T) {
	s, _ := newTest(12, 4)
	feed(s, "\x1b(0lqk\x1b(Blqk\r\n")
	// G1 holds the graphics set; SO and SI switch to it and back.
	feed(s, "\x1b)0q\x0emqj\x0fx\r\n")
	// DECSC/DECRC save and restore the character set state.
	feed(s, "\x1b(0\x1b7\x1b(Bx\x1b8\x1b[Cx\x1b(B\r\n")
	// Other characters of the set, and REP repeating a mapped one.
	feed(s, "\x1b(0`a~q\x1b[2b\x1b(B")
	expect(t, s, "┌─┐lqk\nq└─┘x\nx│\n◆▒·───")

	feed(s, "\x1b(0\x0e\x1bc") // RIS resets the sets and the shift
	feed(s, "q")
	expect(t, s, "q\n\n\n")
}

func TestOtherCharsetDesignationsIgnored(t *testing.T) {
	s, _ := newTest(12, 1)
	feed(s, "\x1b(Aa\x1b*0b\x1b+0c\x1b%Gd\x1b Fe")
	expect(t, s, "abcde")
}

func TestUnderlineStyles(t *testing.T) {
	for _, tt := range []struct {
		seq  string
		want UnderlineStyle
	}{
		{"4", UnderlineSingle}, {"4:0", UnderlineNone}, {"4:1", UnderlineSingle},
		{"4:2", UnderlineDouble}, {"4:3", UnderlineCurly}, {"4:4", UnderlineDotted},
		{"4:5", UnderlineDashed}, {"4:9", UnderlineSingle}, {"21", UnderlineDouble},
		{"4:3;24", UnderlineNone}, {"4:3;4", UnderlineSingle}, {"4:3;0", UnderlineNone},
		{"4:3;4:0", UnderlineNone}, {"21;4:4", UnderlineDotted},
	} {
		s, _ := newTest(10, 2)
		feed(s, "\x1b["+tt.seq+"m")
		a := s.cur.style.Attr
		if got := a.Underline(); got != tt.want {
			t.Errorf("CSI %sm: underline %d, want %d", tt.seq, got, tt.want)
		}
		if (a&AttrUnderline != 0) != (tt.want != UnderlineNone) {
			t.Errorf("CSI %sm: AttrUnderline disagrees with the style", tt.seq)
		}
		if a&^(AttrUnderline|underlineMask) != 0 {
			t.Errorf("CSI %sm: stray attributes %#x", tt.seq, a)
		}
	}
}

func TestOverlineAndUnderlineColour(t *testing.T) {
	s, _ := newTest(10, 2)
	feed(s, "\x1b[53;58:2::1:2:3mA\x1b[55mB\x1b[59mC\x1b[58;5;3mD\x1b[0mE")
	l := s.Line(0)
	if l[0].Style.Attr&AttrOverline == 0 || l[1].Style.Attr&AttrOverline != 0 {
		t.Error("SGR 53/55 don't set and clear overline")
	}
	if c, ok := s.UnderlineColor(l[0].Style); !ok || c != RGB(1, 2, 3) {
		t.Errorf("A: underline colour %v %v", c, ok)
	}
	if c, ok := s.UnderlineColor(l[1].Style); !ok || c != RGB(1, 2, 3) {
		t.Errorf("B: underline colour %v %v, overline reset must keep it", c, ok)
	}
	if _, ok := s.UnderlineColor(l[2].Style); ok {
		t.Error("C: SGR 59 didn't reset the underline colour")
	}
	if c, ok := s.UnderlineColor(l[3].Style); !ok || c != Indexed(3) {
		t.Errorf("D: underline colour %v %v", c, ok)
	}
	if l[4].Style != (Style{}) {
		t.Errorf("E: SGR 0 left %+v", l[4].Style)
	}
	// The same colour is interned once.
	if s.internUnderline(RGB(1, 2, 3)) != l[0].Style.UL {
		t.Error("underline colour interned twice")
	}
}

func TestCellSize(t *testing.T) {
	if n := unsafe.Sizeof(Cell{}); n != 20 {
		t.Errorf("Cell is %d bytes, want 20", n)
	}
}

// CSI 22 t saves the title and CSI 23 t brings it back, as vim does around
// a session.
func TestTitleStack(t *testing.T) {
	s, _ := newTest(10, 2)
	feed(s, "\x1b]2;shell\x07\x1b[22;0t\x1b]2;vim\x07")
	if s.Title() != "vim" {
		t.Fatalf("title %q", s.Title())
	}
	feed(s, "\x1b[22;1t\x1b[23;1t") // icon name only: ignored
	feed(s, "\x1b[23;0t")
	if s.Title() != "shell" {
		t.Errorf("popped %q, want shell", s.Title())
	}
	feed(s, "\x1b[23t") // empty stack: nothing happens
	if s.Title() != "shell" {
		t.Errorf("empty pop changed it to %q", s.Title())
	}
	for i := range 15 {
		feed(s, fmt.Sprintf("\x1b]2;%d\x07\x1b[22t", i))
	}
	if len(s.titles) != maxTitles || s.titles[0] != "5" {
		t.Errorf("stack %v", s.titles)
	}
}

// history.encode compares cells and styles as words.
func TestCellLayoutForWordCompare(t *testing.T) {
	if o := unsafe.Offsetof(Cell{}.Style); o != 8 {
		t.Fatalf("Style at offset %d, want 8", o)
	}
	if n := unsafe.Sizeof(Style{}); n != 12 {
		t.Fatalf("Style is %d bytes, want 12", n)
	}
	w := cellWords(&Cell{Rune: 'a', Width: 1, Wrapped: true, Link: 7})
	if w[0] != 'a' || w[1] != 1|1<<8|7<<16 {
		t.Fatalf("cell words %#x: not little-endian with Width, Wrapped, Link in word 1", w[:2])
	}
}
