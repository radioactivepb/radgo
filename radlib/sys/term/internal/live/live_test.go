package live

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/ansi"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

// The tests are for a terminal that reflows and tells its size at once,
// wherever they run (see New).
func TestMain(m *testing.M) {
	for _, v := range []string{"XTERM_VERSION", "TMUX", "STY", "ZELLIJ"} {
		os.Unsetenv(v)
	}
	os.Exit(m.Run())
}

func screenText(s *vt.Screen, rows int) []string {
	var out []string
	for y := range rows {
		var b strings.Builder
		for _, c := range s.Line(y) {
			b.WriteString(s.CellText(c))
		}
		out = append(out, strings.TrimRight(b.String(), " \x00"))
	}
	return out
}

func check(t *testing.T, s *vt.Screen, want []string, cx, cy int) {
	t.Helper()
	got := screenText(s, len(want))
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("screen:\n%q\nwant:\n%q", got, want)
			break
		}
	}
	if x, y := s.Cursor(); x != cx || y != cy {
		t.Errorf("cursor at %d,%d, want %d,%d", x, y, cx, cy)
	}
}

func TestRegion(t *testing.T) {
	s := vt.NewScreen(10, 6, nil)
	s.Write([]byte("before\r\n"))
	r := New(s, 10, 0, ansi.Runes)
	r.Draw([]string{"> abc"}, nil, 0, 5)
	check(t, s, []string{"before", "> abc", ""}, 5, 1)
	// Grow to two rows (a full first row), cursor on the second.
	r.Draw(ansi.Cut("> abcdefghijk", 10, ansi.Runes), nil, 1, 3)
	check(t, s, []string{"before", "> abcdefgh", "ijk", ""}, 3, 2)
	// Shrink back: the old second row is cleared.
	r.Draw([]string{"> a"}, nil, 0, 2)
	check(t, s, []string{"before", "> a", "", ""}, 2, 1)
	// Output above the region.
	r.WriteAbove([]byte("log 1\nlog 2"))
	check(t, s, []string{"before", "log 1", "log 2", "> a", ""}, 2, 3)
	// Two-row region with the cursor on the first row, then output.
	r.Draw([]string{"bar 1", "bar 2"}, nil, 0, 0)
	r.WriteAbove([]byte("x\n"))
	check(t, s, []string{"before", "log 1", "log 2", "x", "bar 1", "bar 2"}, 0, 4)
	r.Done()
	check(t, s, []string{"log 1", "log 2", "x", "bar 1", "bar 2", ""}, 0, 5)
}

func TestRegionScroll(t *testing.T) {
	s := vt.NewScreen(10, 3, nil)
	r := New(s, 10, 0, ansi.Runes)
	for i := range 5 {
		r.Draw([]string{"p" + strings.Repeat("x", i)}, nil, 0, 1+i)
		r.WriteAbove([]byte{byte('a' + i)})
	}
	check(t, s, []string{"d", "e", "pxxxx"}, 5, 2)
}

func TestRegionResizeReflow(t *testing.T) {
	s := vt.NewScreen(10, 6, nil)
	s.Write([]byte("keep\r\n"))
	r := New(s, 10, 0, ansi.Runes)
	r.Draw([]string{"0123456789", "abc"}, nil, 1, 3)
	s.Resize(5, 6) // vt reflows like Konsole
	r.Resize(5, 6)
	r.Settle()
	r.Draw(ansi.Cut("0123456789abc", 5, ansi.Runes), nil, 2, 3)
	got := screenText(s, 5)
	want := []string{"keep", "01234", "56789", "abc", ""}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("after resize:\n%q\nwant\n%q", got, want)
		}
	}
}

// Erase below is never sent in the first cell of the region: tmux keeps
// a copy of the screen in its history when it gets it in the screen's
// first cell (scroll-on-clear), a copy of the prompt for each key.
func TestRegionEraseNotAtHome(t *testing.T) {
	var out strings.Builder
	r := New(&out, 20, 5, ansi.Runes)
	r.Draw([]string{"> a"}, nil, 0, 3)
	r.Draw([]string{"> ab"}, nil, 0, 4)
	r.WriteAbove([]byte("x"))
	r.Clear()
	if strings.Contains(out.String(), "\r\x1b[J") || strings.Contains(out.String(), "A\x1b[J") {
		t.Errorf("erase below at the region's first cell: %q", out.String())
	}
	// The first cell is still erased.
	s := vt.NewScreen(20, 5, nil)
	r = New(s, 20, 5, ansi.Runes)
	r.Draw([]string{"abc", "def"}, nil, 1, 3)
	r.Draw([]string{""}, nil, 0, 0)
	check(t, s, []string{"", ""}, 0, 0)
}

// A region with more rows than the window draws as many as fit, with
// the cursor's row among them, and nothing scrolls away.
func TestRegionFitsWindow(t *testing.T) {
	s := vt.NewScreen(10, 3, &vt.Options{Scrollback: 100})
	r := New(s, 10, 3, ansi.Runes)
	rows := []string{"r0", "r1", "r2", "r3", "r4", "r5"}
	for range 3 {
		r.Draw(rows, nil, 5, 2)
		check(t, s, []string{"r3", "r4", "r5"}, 2, 2)
	}
	r.Draw(rows, nil, 4, 1)
	check(t, s, []string{"r3", "r4", "r5"}, 1, 1)
	r.Draw(rows, nil, 0, 0)
	check(t, s, []string{"r0", "r1", "r2"}, 0, 0)
	r.Draw(rows, nil, 3, 0)
	check(t, s, []string{"r1", "r2", "r3"}, 0, 2)
	if n := s.HistoryLen(); n != 0 {
		t.Errorf("%d rows scrolled away", n)
	}
	r.Draw(rows[:2], nil, 1, 0)
	check(t, s, []string{"r0", "r1", ""}, 0, 1)
}

// A full row whose text goes on is left to the terminal to wrap, so a
// terminal that reflows keeps the text as one line.
func TestRegionWrappedLine(t *testing.T) {
	s := vt.NewScreen(10, 6, nil)
	s.Write([]byte("keep\r\n"))
	r := New(s, 10, 6, ansi.Runes)
	text := "> 0123456789abcdefghijk"
	draw := func(cols int) {
		t.Helper()
		rows := ansi.Cut(text, cols, ansi.Runes)
		cont := make([]bool, len(rows))
		for i := range cont {
			cont[i] = i+1 < len(rows)
		}
		last := len(rows) - 1
		if err := r.Draw(rows, cont, last, len(rows[last])); err != nil {
			t.Fatal(err)
		}
	}
	draw(10)
	check(t, s, []string{"keep", "> 01234567", "89abcdefgh", "ijk", ""}, 3, 3)
	// The terminal wraps the line again by itself, and well.
	s.Resize(14, 6)
	check(t, s, []string{"keep", "> 0123456789ab", "cdefghijk", ""}, 9, 2)
	s.Resize(8, 6)
	check(t, s, []string{"keep", "> 012345", "6789abcd", "efghijk", ""}, 7, 3)
	// The draw after the size settled finds the region's top.
	for _, cols := range []int{8, 5, 12, 30, 7} {
		s.Resize(cols, 6)
		r.Resize(cols, 6)
		if !r.Settle() {
			t.Fatal("Settle: false with no Size")
		}
		draw(cols)
		if got := screenText(s, 2); got[0] != "keep" || got[1] != text[:min(cols, len(text))] {
			t.Fatalf("at %d columns:\n%q", cols, screenText(s, 6))
		}
	}
	// A full row followed by an empty one, for a cursor after text
	// that fills the row, is a line of its own.
	r.Draw([]string{"0123456", ""}, []bool{true, false}, 1, 0)
	s.Resize(5, 6)
	r.Resize(5, 6)
	r.Settle()
	r.Draw([]string{"01234", "56"}, []bool{true, false}, 1, 2)
	check(t, s, []string{"keep", "01234", "56", ""}, 2, 2)
}

// Rows drawn while the terminal is narrower than the region knows take
// one screen row each (autowrap is off), so the next draw finds them.
func TestRegionNarrowerThanTold(t *testing.T) {
	s := vt.NewScreen(6, 8, nil)
	s.Write([]byte("keep\r\n"))
	r := New(s, 10, 8, ansi.Runes)
	for range 3 {
		r.Draw([]string{"0123456789", "abcdefghij", "xy"}, nil, 2, 2)
	}
	check(t, s, []string{"keep", "012349", "abcdej", "xy", ""}, 2, 3)
	// Autowrap is on again afterwards.
	r.Done()
	s.Write([]byte("0123456"))
	check(t, s, []string{"keep", "012349", "abcdej", "xy", "012345", "6"}, 1, 5)
}

// Between Resize and Settle a draw leaves the cursor hidden on the
// region's first cell, and the draws after it find the region whatever
// the terminal did to it.
func TestRegionParked(t *testing.T) {
	s := vt.NewScreen(20, 12, nil)
	s.Write([]byte("keep\r\n"))
	r := New(s, 20, 12, ansi.Runes)
	rows := func(cols int) []string {
		return append([]string{"status"}, ansi.Cut("> 0123456789abcdefghijklmnopqrstuvwxyz", cols, ansi.Runes)...)
	}
	r.Draw(rows(20), nil, 2, 18)
	s.Resize(15, 12)
	if !r.Resize(15, 12) || r.Resize(15, 12) || !r.Resizing() {
		t.Fatal("Resize: want true for a new size only, and Resizing")
	}
	r.WriteAbove([]byte("log 1"))
	if x, y := s.Cursor(); x != 0 || y != 2 || s.Modes().CursorVisible {
		t.Fatalf("cursor at %d,%d, shown %v; want parked at 0,2 and hidden\n%q", x, y, s.Modes().CursorVisible, screenText(s, 8))
	}
	// The terminal goes on changing size; the region hears of some.
	for _, cols := range []int{9, 30, 6, 11, 40, 13} {
		s.Resize(cols, 12)
		if cols%2 == 0 {
			r.Resize(cols, 12)
		}
		r.Draw(rows(r.Cols()), nil, 2, 3)
		if x, y := s.Cursor(); x != 0 || y != 2 {
			t.Fatalf("at %d columns the cursor is at %d,%d, want 0,2\n%q", cols, x, y, screenText(s, 12))
		}
	}
	r.Resize(13, 12)
	r.Settle()
	want := append([]string{"keep", "log 1"}, rows(13)...)
	r.Draw(rows(13), nil, 3, 12)
	check(t, s, append(want, ""), 12, 5)
	if !s.Modes().CursorVisible {
		t.Error("the cursor stayed hidden")
	}

	// A caller that hides the cursor itself keeps it hidden.
	var out strings.Builder
	r = New(&out, 20, 12, ansi.Runes)
	r.Hidden = true
	r.Draw([]string{"bar"}, nil, 0, 3)
	r.Resize(10, 12)
	r.Draw([]string{"bar"}, nil, 0, 3)
	r.Settle()
	r.Draw([]string{"bar"}, nil, 0, 3)
	r.Done()
	if strings.Contains(out.String(), "\x1b[?25") {
		t.Errorf("cursor shown or hidden: %q", out.String())
	}

	// Done and Clear show a cursor the region hid.
	for _, end := range []func(*Region){func(r *Region) { r.Done() }, func(r *Region) { r.SettleNow(); r.Clear() }} {
		s := vt.NewScreen(20, 6, nil)
		r := New(s, 20, 6, ansi.Runes)
		r.Draw([]string{"a", "b"}, nil, 1, 1)
		r.Resize(10, 6)
		r.Draw([]string{"a", "b"}, nil, 1, 1)
		end(r)
		if !s.Modes().CursorVisible {
			t.Error("the cursor stayed hidden")
		}
	}
}

// Settle asks for the size again, and the draw after a Resize uses the
// size the terminal has, not the last one the region heard of.
func TestRegionSize(t *testing.T) {
	s := vt.NewScreen(20, 8, nil)
	s.Write([]byte("keep\r\n"))
	r := New(s, 20, 8, ansi.Runes)
	r.Size = func() (int, int, bool) { c, h := s.Size(); return c, h, true }
	rows := []string{"0123456789abcdefghij", "0123456789abcdefghij", "xy"}
	cont := []bool{true, true, false}
	r.Draw(rows, cont, 2, 2)
	s.Resize(12, 8)
	r.Resize(12, 8)
	s.Resize(7, 8) // the region has not heard
	if r.Settle() || !r.Resizing() || r.Cols() != 7 {
		t.Fatalf("Settle: want false and the new width, got width %d", r.Cols())
	}
	if !r.Settle() {
		t.Fatal("Settle: false at the same size")
	}
	r.Draw([]string{"> a"}, nil, 0, 3)
	check(t, s, []string{"keep", "> a", ""}, 3, 1)

	// A draw that cannot wait asks too.
	r.Draw(rows[:1], nil, 0, 0)
	r.Draw(ansi.Cut(strings.Repeat("0123456789", 3), 7, ansi.Runes), []bool{true, true, true, true, false}, 4, 2)
	s.Resize(30, 8)
	r.Resize(11, 8) // an old size
	s.Resize(15, 8)
	r.Draw([]string{"> b"}, nil, 0, 3)
	if got := screenText(s, 3); got[0] != "keep" || got[1] != "> b" || got[2] != "" {
		t.Fatalf("after a draw during a resize:\n%q", got)
	}
}

// xterm cuts rows where others wrap them again: the rows stay where
// they were, and no output above them is erased.
func TestRegionNoReflow(t *testing.T) {
	t.Setenv("XTERM_VERSION", "XTerm(390)")
	t.Setenv("TMUX", "")
	tm := newSimTerm(20, 8, simOpt{})
	tm.Write([]byte("#1\r\n#2\r\n"))
	r := New(tm, 20, 8, ansi.Runes)
	rows := []string{"0123456789abcdefghij", "0123456789abcdefghij", "xy"}
	r.Draw(rows, []bool{true, true, false}, 2, 2)
	tm.Resize(8, 8)
	r.Resize(8, 8)
	r.Settle()
	r.Draw([]string{"> a"}, nil, 0, 3)
	if got := tm.text()[:4]; got[0] != "#1" || got[1] != "#2" || got[2] != "> a" || got[3] != "" {
		t.Fatalf("after a resize:\n%q", got)
	}
}

// The cursor is not left hidden when the region has no rows to park it
// on, or when its user ends during a resize.
func TestRegionCursorShown(t *testing.T) {
	s := vt.NewScreen(20, 6, nil)
	r := New(s, 20, 6, ansi.Runes)
	r.Size = func() (int, int, bool) { c, h := s.Size(); return c, h, true }
	// A bar that ends during a resize, as progress does it.
	r.Draw([]string{"bar"}, nil, 0, 3)
	s.Resize(15, 6)
	r.Resize(15, 6)
	r.Clear()
	r.WriteAbove([]byte("bar done"))
	if !s.Modes().CursorVisible {
		t.Error("the cursor is hidden with no rows drawn")
	}
	check(t, s, []string{"bar done", ""}, 0, 1)

	// A line entered when the terminal has a size the caller has not
	// heard of: the cursor is at the end of the text for what the
	// caller writes there.
	r = New(s, 15, 6, ansi.Runes)
	r.Size = func() (int, int, bool) { c, h := s.Size(); return c, h, true }
	r.Draw([]string{"> hello"}, nil, 0, 7)
	s.Resize(12, 6)
	r.SettleNow()
	s.Resize(11, 6) // and once more before the draw
	r.Draw([]string{"> hello"}, nil, 0, 7)
	s.Write([]byte("^C"))
	r.Done()
	check(t, s, []string{"bar done", "> hello^C", ""}, 0, 2)
	if !s.Modes().CursorVisible {
		t.Error("the cursor is hidden after Done")
	}
}

// Done leaves the cursor below the rows also when the terminal has
// wrapped them again since they were drawn.
func TestRegionDoneAfterResize(t *testing.T) {
	text := "> 0123456789abcdefghijklmnopqrstuvwxyz"
	for _, cols := range []int{8, 13, 19, 30} {
		for _, parked := range []bool{false, true} {
			s := vt.NewScreen(20, 12, nil)
			r := New(s, 20, 12, ansi.Runes)
			rows := ansi.Cut(text, 20, ansi.Runes)
			r.Draw(rows, []bool{true, false}, 0, 5)
			s.Resize(cols, 12)
			r.Resize(cols, 12)
			if parked {
				r.WriteAbove([]byte("log"))
			}
			r.Done()
			s.Write([]byte("next"))
			var want []string
			if parked {
				// The rows were drawn again, each on one screen row:
				// what does not fit is written over the last cell.
				want = []string{"log"}
				for _, row := range rows {
					if len(row) > cols {
						row = row[:cols-1] + row[len(row)-1:]
					}
					want = append(want, row)
				}
			} else {
				want = ansi.Cut(text, cols, ansi.Runes)
			}
			check(t, s, append(want, "next"), 4, len(want))
		}
	}
}

// A row with text whose width terminals do not agree on ends with a
// line break, so that the count of rows holds on all of them.
func TestRegionUnsureWidth(t *testing.T) {
	for _, tc := range []struct {
		row  string
		join bool
	}{
		{"0123456789", true},
		{"\x1b[1m01234\x1b[m56789", true},
		{"héllo 日本", true},
		{"01234567\U0001F44D", false}, // an emoji
		{"012345678e\u0301", false},   // a combining mark
	} {
		var out strings.Builder
		r := New(&out, ansi.Width(tc.row, ansi.Runes), 6, ansi.Runes)
		r.Draw([]string{tc.row, "x"}, []bool{true, false}, 1, 1)
		if got := !strings.Contains(out.String(), tc.row+"\r\n"); got != tc.join {
			t.Errorf("%q: left to the terminal to wrap: %v, want %v\n%q", tc.row, got, tc.join, out.String())
		}
	}
	// Nor is the row before one: that row is written with autowrap on.
	var out strings.Builder
	r := New(&out, 10, 6, ansi.Runes)
	r.Draw([]string{"0123456789", "abc\U0001F44D"}, []bool{true, false}, 1, 5)
	if !strings.Contains(out.String(), "\x1b[?7l0123456789\r\nabc") {
		t.Errorf("a row of unsure width after a full row: %q", out.String())
	}
	if !sureWidth("héllo 日本 かな 한글") || sureWidth("a\u200db") || sureWidth("\U0001F1FA\U0001F1F8") {
		t.Error("sureWidth")
	}
}

// Output above a region that was drawn for a taller window draws only
// the rows the window has now.
func TestRegionWriteAboveShorter(t *testing.T) {
	s := vt.NewScreen(10, 8, &vt.Options{Scrollback: 100})
	r := New(s, 10, 8, ansi.Runes)
	r.Size = func() (int, int, bool) { c, h := s.Size(); return c, h, true }
	rows := []string{"r0", "r1", "r2", "r3", "r4", "r5"}
	r.Draw(rows, nil, 5, 2)
	s.Resize(10, 4)
	before := s.HistoryLen()
	r.WriteAbove([]byte("log"))
	if n := s.HistoryLen() - before; n != 1 {
		t.Errorf("%d rows scrolled away, want 1 (the line above)\n%q", n, screenText(s, 4))
	}
	if got := screenText(s, 4); got[0] != "r2" || got[3] != "r5" {
		t.Errorf("screen:\n%q", got)
	}
	// And while the cursor is parked during a resize.
	s.Resize(10, 3)
	before = s.HistoryLen()
	r.WriteAbove([]byte("log 2"))
	if n := s.HistoryLen() - before; n != 1 {
		t.Errorf("%d rows scrolled away, want 1 (the line above)\n%q", n, screenText(s, 3))
	}
	if got := screenText(s, 3); got[0] != "r3" || got[2] != "r5" {
		t.Errorf("screen:\n%q", got)
	}
}

// Under tmux, which tells sizes late, the region parks the cursor at
// the first size of a drag, when the size it is told is the terminal's;
// a draw that comes later in the drag then needs no width.
func TestRegionParkLate(t *testing.T) {
	s := vt.NewScreen(20, 12, nil)
	s.Write([]byte("keep\r\n"))
	r := New(s, 20, 12, ansi.Runes)
	rows := []string{"0123456789abcdefghij", "0123456789abcdefghij", "xy"}
	r.Draw(rows, []bool{true, true, false}, 2, 2)
	if err := r.Park(); err != nil || s.Modes().CursorVisible != true {
		t.Fatal("Park with no resize: want nothing done")
	}
	s.Resize(12, 12)
	r.Resize(12, 12)
	r.Park() // not late: nothing
	if x, y := s.Cursor(); x != 6 || y != 4 {
		t.Fatalf("not late: the cursor moved to %d,%d", x, y)
	}
	r.Settle()
	r.Draw(rows[2:], nil, 0, 2)
	check(t, s, []string{"keep", "xy", ""}, 2, 1)

	r.late = true
	r.Draw(rows, []bool{true, true, false}, 2, 2) // at 12 columns: rows are cut
	s.Resize(9, 12)
	r.Resize(9, 12)
	r.Park()
	if x, y := s.Cursor(); x != 0 || y != 1 || s.Modes().CursorVisible {
		t.Fatalf("late: cursor at %d,%d, shown %v; want parked at 0,1\n%q", x, y, s.Modes().CursorVisible, screenText(s, 8))
	}
	// The terminal goes on to sizes the region hears of late or not
	// at all, and output comes meanwhile.
	s.Resize(15, 12)
	r.Resize(11, 12)
	r.Park() // not the first size: nothing
	s.Resize(7, 12)
	r.WriteAbove([]byte("log"))
	s.Resize(16, 12)
	r.Resize(16, 12)
	r.Settle()
	r.Draw([]string{"> a"}, nil, 0, 3)
	check(t, s, []string{"keep", "log", "> a", ""}, 3, 2)

	// A draw that finds the new size itself, before Resize is called,
	// is at that moment too.
	r.Size = func() (int, int, bool) { c, h := s.Size(); return c, h, true }
	r.Draw(ansi.Cut(strings.Repeat("0123456789", 4), 16, ansi.Runes), []bool{true, true, false}, 2, 8)
	s.Resize(10, 12)
	r.WriteAbove([]byte("log 2"))
	if got := screenText(s, 4); got[0] != "keep" || got[1] != "log" || got[2] != "log 2" {
		t.Fatalf("after a draw that found the size:\n%q", got)
	}
}

func TestSafeCut(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"abc", 3},
		{"abc\xc3", 3},
		{"abc\xe6\x97", 3},
		{"ab\x1b[3", 2},
		{"ab\x1b[31mcd", 9},
		{"ab\x1b", 2},
		{"ab\x1b]8;;https://example.com/" + strings.Repeat("p", 100), 2},
		{"ab\x1b]8;;u\x1b\\cd", 12},
		{"ab\x1b]0;t\x1b", 2},
		{"ab\x1b]0;t\x07cd", 10},
		{"\x1b[", 2}, // nothing safe: cut anyway
	} {
		if got := SafeCut([]byte(tc.in)); got != tc.want {
			t.Errorf("SafeCut(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

// A window made so short that the region's top scrolls off it: a draw
// that changes nothing writes nothing, as it could only redraw the rows
// left on the screen, and the rows above would be a second copy when a
// taller window brings them back. A draw that changes something still
// draws. A Patient caller's draws all wait (#105).
func TestRegionOutOfReach(t *testing.T) {
	for _, patient := range []bool{false, true} {
		var out bytes.Buffer
		tm := newSimTerm(20, 8, simOpt{reflow: true, pull: true})
		r := New(&out, 20, 8, ansi.Runes)
		r.noReflow, r.late = false, false
		r.Patient = patient
		r.Size = func() (int, int, bool) { return tm.w, tm.h, true }
		flush := func() int {
			n := out.Len()
			tm.Write(out.Bytes())
			out.Reset()
			return n
		}
		tm.Write([]byte("out 1\r\nout 2\r\n"))
		rows := []string{"status", "branch", "edit> text"}
		draw := func(rows []string) int {
			last := len(rows) - 1
			r.Draw(rows, nil, last, len(rows[last]))
			return flush()
		}
		draw(rows)
		resize := func(w, h int) {
			tm.Resize(w, h)
			r.Resize(w, h)
			if !r.Settle() {
				t.Fatal("Settle")
			}
		}
		resize(20, 1)
		if n := draw(rows); n != 0 {
			t.Errorf("patient %v: a draw of the same rows wrote %d bytes with the top out of reach", patient, n)
		}
		changed := []string{"status", "branch", "edit> text!"}
		if n := draw(changed); (n == 0) != patient {
			t.Errorf("patient %v: a draw of other rows wrote %d bytes with the top out of reach", patient, n)
		}
		if patient {
			resize(20, 8)
			draw(changed)
			want := []string{"out 1", "out 2", "status", "branch", "edit> text!"}
			if got := tm.text(); !slices.Equal(got[:len(want)], want) || strings.Join(got[len(want):], "") != "" {
				t.Errorf("patient: after the window is tall again:\n%q\nwant\n%q", got, want)
			}
			continue
		}
		// The rows drawn at one row high are out of reach for good; the
		// same rows again in a tall window replace what can be reached.
		tm2 := newSimTerm(20, 8, simOpt{reflow: true, pull: true})
		r2 := New(&out, 20, 8, ansi.Runes)
		r2.noReflow, r2.late = false, false
		r2.Size = func() (int, int, bool) { return tm2.w, tm2.h, true }
		tm2.Write([]byte("out 1\r\nout 2\r\n"))
		r2.Draw(rows, nil, 2, 10)
		tm2.Write(out.Bytes())
		out.Reset()
		for _, h := range []int{1, 8} {
			tm2.Resize(20, h)
			r2.Resize(20, h)
			r2.Settle()
			r2.Draw(rows, nil, 2, 10)
			tm2.Write(out.Bytes())
			out.Reset()
		}
		want := []string{"out 1", "out 2", "status", "branch", "edit> text"}
		if got := tm2.text(); !slices.Equal(got[:len(want)], want) || strings.Join(got[len(want):], "") != "" {
			t.Errorf("after a rest at one row and a tall window again:\n%q\nwant\n%q", got, want)
		}
	}
}
