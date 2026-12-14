package vt

import (
	"fmt"
	"image/color"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// allText is everything in the history and on the screen, logical lines
// joined, without the blank lines at the end.
func allText(s *Screen) string {
	text := s.Text(Pos{s.FirstLine(), 0}, Pos{s.LastLine(), s.cols - 1})
	// Text keeps the blanks at the end of a row that wraps onto an empty
	// one; they are not text either.
	for strings.Contains(text, " \n") {
		text = strings.ReplaceAll(text, " \n", "\n")
	}
	return strings.TrimRight(text, "\n")
}

// checkGrid fails unless every line is as wide as the screen and every wide
// character is whole, in the history too.
func checkGrid(t *testing.T, s *Screen) {
	t.Helper()
	if len(s.primary.lines) != s.rows || len(s.alt.lines) != s.rows || len(s.dirty) != s.rows {
		t.Fatalf("%d and %d lines, %d dirty flags for %d rows", len(s.primary.lines), len(s.alt.lines), len(s.dirty), s.rows)
	}
	for n := s.hist.total - int64(s.hist.n); n <= s.LastLine(); n++ {
		l := s.AbsLine(n)
		if s.buf != s.primary && n < s.hist.total {
			l = s.hist.at(int(n - s.hist.total + int64(s.hist.n)))
		}
		if len(l) != s.cols {
			t.Fatalf("line %d has %d cells, the screen %d columns", n, len(l), s.cols)
		}
		for x, c := range l {
			switch {
			case c.Width == 2 && (x+1 >= len(l) || l[x+1].Width != 0):
				t.Fatalf("line %d col %d: wide %q without its second half", n, x, c.Rune)
			case c.Width == 0 && (x == 0 || l[x-1].Width != 2):
				t.Fatalf("line %d col %d: half a wide character", n, x)
			case c.Wrapped && x != len(l)-1:
				t.Fatalf("line %d col %d: wrapped flag inside the line", n, x)
			}
		}
	}
	if x, y := s.Cursor(); x < 0 || x >= s.cols || y < 0 || y >= s.rows {
		t.Fatalf("cursor at %d,%d on a %dx%d screen", x, y, s.cols, s.rows)
	}
}

func rows(s *Screen) []string {
	var out []string
	for n := s.FirstLine(); n <= s.LastLine(); n++ {
		var b strings.Builder
		for _, c := range s.AbsLine(n) {
			if c.Width != 0 {
				b.WriteString(c.Text())
			}
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func expectRows(t *testing.T, s *Screen, want ...string) {
	t.Helper()
	if got := rows(s); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows\n got: %q\nwant: %q", got, want)
	}
	checkGrid(t, s)
}

func TestReflowNarrowAndWiden(t *testing.T) {
	s, _ := newTest(10, 4)
	s.SetScrollback(100)
	feed(s, "0123456789abcdef\r\nxy\r\n$ ")
	expectRows(t, s, "0123456789", "abcdef", "xy", "$")
	s.Resize(4, 4)
	// Five rows no longer fit: the top one goes into history.
	expectRows(t, s, "0123", "4567", "89ab", "cdef", "xy", "$")
	if s.HistoryLen() != 2 {
		t.Errorf("history %d lines, want 2", s.HistoryLen())
	}
	expectCursor(t, s, 2, 3)
	s.Resize(10, 4)
	expectRows(t, s, "0123456789", "abcdef", "xy", "$")
	expectCursor(t, s, 2, 3)
	// The line that was wrapped across the top of the screen is whole
	// again and on it; nothing else comes back from the history.
	s.Resize(20, 4)
	expectRows(t, s, "0123456789abcdef", "xy", "$")
	expectCursor(t, s, 2, 2)
	if s.HistoryLen() != 0 || s.hist.total != 0 {
		t.Errorf("history %d lines, first screen row %d", s.HistoryLen(), s.hist.total)
	}
}

// The cursor follows its character through a line that wraps in the middle
// of what was typed.
func TestReflowCursorOnCharacter(t *testing.T) {
	s, _ := newTest(20, 5)
	feed(s, "out\r\n$ echo hello world\x1b[5D")
	expectCursor(t, s, 13, 1)
	s.Resize(8, 5)
	expectRows(t, s, "out", "$ echo h", "ello wor", "ld")
	expectCursor(t, s, 5, 2) // on the w
	if c := s.Cell(5, 2); c.Rune != 'w' {
		t.Errorf("cursor on %q", c.Rune)
	}
	feed(s, "W")
	s.Resize(20, 5)
	expectRows(t, s, "out", "$ echo hello World")
	expectCursor(t, s, 14, 1)
}

// Text that exactly fills a row leaves the cursor waiting to wrap, not on
// a row of its own, and the next character goes where it would have.
func TestReflowCursorAtEdge(t *testing.T) {
	s, _ := newTest(10, 3)
	feed(s, "abcdef")
	s.Resize(6, 3)
	expectRows(t, s, "abcdef")
	expectCursor(t, s, 5, 0)
	feed(s, "g")
	expectRows(t, s, "abcdef", "g")
	if !s.Cell(5, 0).Wrapped {
		t.Error("first row not marked as wrapped")
	}
	// And back: a cursor waiting to wrap has room again.
	s.Resize(3, 3)
	expectRows(t, s, "abc", "def", "g")
	feed(s, "hi")
	expectCursor(t, s, 2, 2)
	s.Resize(12, 3)
	expectRows(t, s, "abcdefghi")
	expectCursor(t, s, 9, 0)
	feed(s, "j")
	expectRows(t, s, "abcdefghij")
}

// The space after a prompt is text: the cursor stays behind it.
func TestReflowCursorAfterPrompt(t *testing.T) {
	s, _ := newTest(40, 6)
	s.SetScrollback(100)
	feed(s, "a long line of output that will have to wrap\r\nuser@host ~/src $ ")
	for _, cols := range []int{12, 7, 30, 18, 80, 40} {
		s.Resize(cols, 6)
		checkGrid(t, s)
		x, y := s.Cursor()
		line := s.hist.total + int64(y)
		a, _ := s.logical(line)
		before := s.Text(Pos{a, 0}, Pos{line, x})
		if s.cur.wrapNext {
			before += "|"
		} else if x > 0 {
			before = s.Text(Pos{a, 0}, Pos{line, x - 1}) + "|"
			if s.Cell(x-1, y).Rune == ' ' {
				before = strings.TrimSuffix(before, "|") + " |"
			}
		}
		if before != "user@host ~/src $ |" && before != "user@host ~/src $|" {
			t.Errorf("at %d columns the cursor is after %q", cols, before)
		}
		if got := s.Cell(x, y); !s.cur.wrapNext && got.Rune != ' ' {
			t.Errorf("at %d columns the cursor is on %q", cols, got.Rune)
		}
	}
	expectRows(t, s, "a long line of output that will have to", "wrap", "user@host ~/src $")
	expectCursor(t, s, 18, 2)
}

func TestReflowWideChars(t *testing.T) {
	s, _ := newTest(8, 4)
	s.SetScrollback(100)
	feed(s, "a世界b中文字")
	expectRows(t, s, "a世界b中", "文字")
	orig := allText(s)
	s.Resize(4, 4)
	// 世 fits after a; 界 would be cut by the edge and moves down whole.
	expectRows(t, s, "a世", "界b", "中文", "字")
	if c := s.AbsLine(s.FirstLine())[3]; !isSpacer(c) {
		t.Errorf("cell after the first row's text is %+v, want a spacer", c)
	}
	if got := allText(s); got != orig {
		t.Errorf("text %q, was %q", got, orig)
	}
	s.Resize(5, 4)
	expectRows(t, s, "a世界", "b中文", "字")
	s.Resize(8, 4)
	expectRows(t, s, "a世界b中", "文字")
	if got := allText(s); got != orig {
		t.Errorf("text %q, was %q", got, orig)
	}
	// The spacer print leaves is dropped too when the line is joined.
	s, _ = newTest(4, 3)
	feed(s, "abc世d")
	expectRows(t, s, "abc", "世d")
	if got := allText(s); got != "abc世d" {
		t.Errorf("text %q", got)
	}
	s.Resize(10, 3)
	expectRows(t, s, "abc世d")
	// One column can't hold a wide character: it becomes a blank.
	s.Resize(1, 6)
	expectRows(t, s, "a", "b", "c", "", "d")
}

// A space that really was printed in the last column before a wide
// character is not taken for a spacer.
func TestReflowSpaceBeforeWide(t *testing.T) {
	s, _ := newTest(4, 3)
	feed(s, "abc 世")
	expectRows(t, s, "abc", "世")
	s.Resize(10, 3)
	expectRows(t, s, "abc 世")
}

func TestReflowKeepsCells(t *testing.T) {
	s, _ := newTest(12, 4)
	s.SetScrollback(100)
	flag := "🇩🇪"
	feed(s, "\x1b[?2027h\x1b[1;31mréd\x1b[m "+flag+" \x1b]8;;http://x.test/\x1b\\link\x1b]8;;\x1b\\ end")
	type cell struct {
		text  string
		style Style
		link  string
	}
	cells := func() (out []cell) {
		for n := s.FirstLine(); n <= s.LastLine(); n++ {
			l := s.AbsLine(n)
			end := len(l)
			for !wrappedLine(l) && end > 0 && l[end-1] == blank(Style{}) {
				end--
			}
			for _, c := range l[:end] {
				if c.Width != 0 && !isSpacer(c) {
					out = append(out, cell{c.Text(), c.Style, LinkURI(c.Link)})
				}
			}
		}
		return out
	}
	want := cells()
	if len(want) != 14 || want[1].text != "é" || want[1].style.Attr&AttrBold == 0 || want[4].text != flag ||
		want[6].link != "http://x.test/" {
		t.Fatalf("cells before: %+v", want)
	}
	for _, cols := range []int{5, 3, 2, 9, 30, 12} {
		s.Resize(cols, 4)
		checkGrid(t, s)
		got := cells()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("at %d columns:\n got %+v\nwant %+v", cols, got, want)
		}
	}
	// The flag is one two-cell group and was never cut.
	s.Resize(5, 4)
	expectRows(t, s, "réd", flag+" li", "nk en", "d")
	if !isSpacer(s.AbsLine(s.FirstLine())[4]) {
		t.Error("no spacer where the flag did not fit")
	}
}

// A line erased to a background colour is one bar at any width; blanks
// with a default background are not text.
func TestReflowTrailingBlanks(t *testing.T) {
	s, _ := newTest(10, 4)
	feed(s, "\x1b[44mbar\x1b[K\x1b[m\r\nplain   \r\n\x1b[4m_  \x1b[m\r\n")
	bar := Style{BG: Indexed(4)}
	check := func() {
		t.Helper()
		l := s.Line(0)
		for x := 3; x < len(l); x++ {
			if l[x] != blank(bar) {
				t.Fatalf("at %d columns, bar cell %d is %+v", s.cols, x, l[x])
			}
		}
	}
	check()
	s.Resize(6, 4)
	check()
	expectRows(t, s, "bar", "plain", "_")
	if s.Line(1)[5].Wrapped || s.Line(0)[5].Wrapped {
		t.Error("a line that fits was wrapped")
	}
	s.Resize(15, 4)
	check()
	// Underlined blanks are text, and wrap.
	s.Resize(2, 8)
	check()
	expectRows(t, s, "ba", "r", "pl", "ai", "n", "_")
	if c := s.Line(6)[0]; c.Style.Attr.Underline() == 0 || !s.Line(5)[1].Wrapped {
		t.Errorf("underlined blank did not wrap: %+v", c)
	}
}

func TestReflowHistoryCap(t *testing.T) {
	s, _ := newTest(10, 3)
	s.SetScrollback(4)
	for i := range 6 {
		feed(s, fmt.Sprintf("line %d xx\r\n", i))
	}
	feed(s, "$ ")
	// History: lines 0..3 less what fell out, screen: 4, 5 and the prompt.
	first := s.FirstLine()
	expectRows(t, s, "line 0 xx", "line 1 xx", "line 2 xx", "line 3 xx", "line 4 xx", "line 5 xx", "$")
	s.Resize(5, 3)
	// Each line is two rows now. The screen keeps the prompt on it and
	// the history its newest four rows.
	expectRows(t, s, "line", "3 xx", "line", "4 xx", "line", "5 xx", "$")
	if s.HistoryLen() != 4 {
		t.Errorf("history %d lines, want 4", s.HistoryLen())
	}
	expectCursor(t, s, 2, 2)
	if s.FirstLine() <= first {
		t.Errorf("first line %d, was %d: lines fell out of the history", s.FirstLine(), first)
	}
	if s.LastLine()-s.FirstLine() != 6 || s.AbsLine(s.FirstLine()) == nil || s.AbsLine(s.FirstLine()-1) != nil {
		t.Errorf("lines %d..%d", s.FirstLine(), s.LastLine())
	}
	// No history at all.
	s, _ = newTest(10, 3)
	feed(s, "0123456789abcdefghij$ ")
	s.Resize(4, 3)
	expectRows(t, s, "cdef", "ghij", "$")
	expectCursor(t, s, 2, 2)
	if s.HistoryLen() != 0 {
		t.Errorf("history %d lines", s.HistoryLen())
	}
}

// Text below the cursor stays as long as the cursor's row can.
func TestReflowBelowCursor(t *testing.T) {
	s, _ := newTest(8, 3)
	s.SetScrollback(10)
	feed(s, "top\r\nabcdefgh\r\nijklmnop\x1b[1;2H")
	s.Resize(4, 3)
	// Five rows: the cursor's row stays, the last two are lost.
	expectRows(t, s, "top", "abcd", "efgh")
	expectCursor(t, s, 1, 0)
	if s.Line(2)[3].Wrapped {
		t.Error("the last row is marked as wrapped onto nothing")
	}
	s, _ = newTest(8, 4)
	s.SetScrollback(10)
	feed(s, "top\r\nabcdefgh\r\nijklmnop\x1b[2;2H")
	s.Resize(4, 4)
	expectRows(t, s, "top", "abcd", "efgh", "ijkl", "mnop")
	expectCursor(t, s, 1, 0)
	if s.HistoryLen() != 1 {
		t.Errorf("history %d lines, want 1", s.HistoryLen())
	}
}

func TestReflowMarks(t *testing.T) {
	s, _ := newTest(10, 4)
	s.SetScrollback(100)
	prompt := "\x1b]133;A\x07$ "
	feed(s, prompt+"first command that is long\r\noutput one\r\n"+prompt+"second\r\nout\r\n"+prompt)
	text := func(n int64) string { return s.Text(Pos{n, 0}, Pos{n, s.cols - 1}) }
	check := func() {
		t.Helper()
		checkGrid(t, s)
		if len(s.marks) != 3 {
			t.Fatalf("marks %v", s.marks)
		}
		for i, want := range []string{"$ first", "$ second", "$"} {
			got := text(s.marks[i])
			if len(want) <= s.cols && !strings.HasPrefix(got, want) || !strings.HasPrefix(want, got[:min(len(got), len(want))]) {
				t.Errorf("at %d columns mark %d is on %q, want the line starting %q", s.cols, i, got, want)
			}
		}
		if n, ok := s.Prompt(s.marks[2], -1); !ok || n != s.marks[1] {
			t.Errorf("prompt before the last line: %d %v, marks %v", n, ok, s.marks)
		}
	}
	check()
	for _, cols := range []int{6, 3, 40, 10, 1} {
		s.Resize(cols, 4)
		check()
	}
}

func TestReflowPlacements(t *testing.T) {
	s, _ := newTest(20, 6)
	s.SetScrollback(100)
	s.SetCellPixels(10, 20)
	feed(s, "a line that is long enough to wrap\r\nab")
	feed(s, "\x1b_Ga=T,f=100,i=7;"+pngB64(t, 25, 30, color.RGBA{255, 0, 0, 255})+"\x1b\\")
	feed(s, "\r\nafter")
	at := func() (string, int) {
		t.Helper()
		v := s.Images(0)
		if len(v) != 1 {
			t.Fatalf("%d images at %d columns", len(v), s.cols)
		}
		n := s.hist.total + int64(v[0].Row)
		return s.Text(Pos{n, 0}, Pos{n, s.cols - 1}), v[0].Col
	}
	if l, c := at(); l != "ab" || c != 2 {
		t.Fatalf("placed on %q col %d", l, c)
	}
	for _, cols := range []int{7, 11, 40, 20} {
		s.Resize(cols, 6)
		checkGrid(t, s)
		if l, c := at(); l != "ab" || c != 2 {
			t.Errorf("at %d columns the image is on %q col %d", cols, l, c)
		}
	}
	// In the history too.
	feed(s, strings.Repeat("\r\n", 8))
	s.Resize(9, 6)
	p := s.gfx.placements[0]
	if got := s.Text(Pos{p.line, 0}, Pos{p.line, 8}); got != "ab" || p.line >= s.hist.total {
		t.Errorf("image on line %d %q, screen starts at %d", p.line, got, s.hist.total)
	}
}

// Positions the caller holds follow their text.
func TestReflowTrackedPositions(t *testing.T) {
	s, _ := newTest(10, 3)
	s.SetScrollback(100)
	feed(s, "0123456789abcdefghij\r\nsecond line here\r\nthird\r\n$ ")
	find := func(q string) Match {
		t.Helper()
		m, ok := s.Find(matcher(t, Query{Text: q, CaseSensitive: true}), Pos{s.LastLine(), 0}, -1)
		if !ok {
			t.Fatalf("%q not found", q)
		}
		return m
	}
	for _, cols := range []int{4, 7, 25, 3, 10} {
		a, b, c := find("cdefg"), find("line"), find("third")
		top := Pos{c.Start.Line, 0}
		gone := Pos{s.FirstLine() - 5, 3}
		s.Resize(cols, 3, &a.Start, &a.End, &b.Start, &b.End, &c.Start, &c.End, &top, &gone)
		checkGrid(t, s)
		for q, m := range map[string]Match{"cdefg": a, "line": b, "third": c} {
			if want := find(q); m != want {
				t.Errorf("at %d columns %q tracked to %+v, is at %+v", cols, q, m, want)
			}
		}
		if top != (Pos{c.Start.Line, 0}) {
			t.Errorf("at %d columns the line start went to %+v, the line is %d", cols, top, c.Start.Line)
		}
		if gone.Line >= s.FirstLine() {
			t.Errorf("a position before the history became %+v", gone)
		}
	}
	// On the alternate screen positions are screen rows: they keep theirs.
	feed(s, "\x1b[?1049hfull screen")
	p := Pos{s.hist.total + 1, 8}
	s.Resize(5, 3, &p)
	if want := (Pos{s.hist.total + 1, 4}); p != want {
		t.Errorf("alternate screen position %+v, want %+v", p, want)
	}
}

func TestReflowAltScreenUntouched(t *testing.T) {
	s, _ := newTest(10, 3)
	s.SetScrollback(100)
	feed(s, "0123456789abcdef\r\n$ ")
	feed(s, "\x1b[?1049h\x1b[H0123456789abcdef")
	expect(t, s, "0123456789\nabcdef\n")
	s.Resize(6, 3)
	// Cut, not rewrapped.
	expect(t, s, "012345\nabcdef\n")
	expectCursor(t, s, 5, 1)
	checkGrid(t, s)
	s.Resize(12, 3)
	expect(t, s, "012345\nabcdef\n")
	// The primary screen was reflowed behind it, and its cursor with it.
	feed(s, "\x1b[?1049l")
	expectRows(t, s, "0123456789ab", "cdef", "$")
	expectCursor(t, s, 2, 2)
	feed(s, "\x1b[?1049h")
	s.Resize(4, 3)
	feed(s, "\x1b[?1049l")
	expectRows(t, s, "0123", "4567", "89ab", "cdef", "$")
	expectCursor(t, s, 2, 2)
}

// A change of height alone moves no cell and renumbers nothing.
func TestReflowHeightOnly(t *testing.T) {
	s, _ := newTest(10, 4)
	s.SetScrollback(100)
	feed(s, "0123456789abcdef\r\nxy\r\n$ ")
	l0, total := &s.Line(0)[0], s.hist.total
	p := Pos{total + 1, 3}
	s.Resize(10, 6, &p)
	if &s.Line(0)[0] != l0 || s.hist.total != total || p != (Pos{total + 1, 3}) {
		t.Error("growing the height moved lines")
	}
	expectRows(t, s, "0123456789", "abcdef", "xy", "$")
	expectCursor(t, s, 2, 3)
	s.Resize(10, 2, &p)
	if s.hist.total != total+2 || s.TakeScrolled() != 2 || p != (Pos{total + 1, 3}) {
		t.Errorf("shrinking: first row %d, position %+v", s.hist.total, p)
	}
	// History keeps its own compact copy of the lines it takes.
	if got := s.Text(Pos{total, 0}, Pos{total + 1, 9}); got != "0123456789abcdef" {
		t.Errorf("history holds %q", got)
	}
	expectRows(t, s, "0123456789", "abcdef", "xy", "$")
	expectCursor(t, s, 2, 1)
	// A cursor waiting to wrap still is.
	feed(s, "12345678")
	s.Resize(10, 5)
	feed(s, "9")
	expectRows(t, s, "0123456789", "abcdef", "xy", "$ 12345678", "9")
	// Behind the alternate screen, the primary screen keeps its cursor's
	// line as it does when shown.
	feed(s, "\x1b[?1049h")
	s.Resize(10, 1)
	feed(s, "\x1b[?1049l")
	expectRows(t, s, "0123456789", "abcdef", "xy", "$ 12345678", "9")
	expectCursor(t, s, 1, 0)
}

// Any text, at any sequence of widths, reads the same and comes back to the
// same rows at the first width.
func TestReflowRandom(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	alphabet := []string{"a", "b", "c", "z", " ", " ", "世", "界", "é", "😀", "-"}
	for round := range 500 {
		cols, rws := 2+r.Intn(30), 1+r.Intn(8)
		s, _ := newTest(cols, rws)
		s.SetScrollback(10000)
		var in strings.Builder
		for range r.Intn(40) {
			// Now and then a line on a coloured bar.
			bar := r.Intn(4) == 0
			if bar {
				in.WriteString("\x1b[4" + string(rune('1'+r.Intn(6))) + "m\x1b[K")
			}
			// Blanks printed at the end of a line are not told from
			// erased ones and don't wrap, so leave them out.
			var l strings.Builder
			for range r.Intn(3 * cols) {
				l.WriteString(alphabet[r.Intn(len(alphabet))])
			}
			in.WriteString(strings.TrimRight(l.String(), " "))
			if bar {
				in.WriteString("\x1b[m")
			}
			in.WriteString("\r\n")
		}
		in.WriteString("$ x")
		feed(s, in.String())
		if r.Intn(3) == 0 {
			feed(s, "\x1b[?1049h")
		}
		alt := s.buf != s.primary
		text := func() string {
			if !alt {
				return allText(s)
			}
			// Read the primary screen behind the alternate one.
			s.buf = s.primary
			defer func() { s.buf = s.alt }()
			return allText(s)
		}
		want, wantRows := text(), ""
		if !alt {
			wantRows = strings.Join(rows(s), "\n")
		}
		for range 6 {
			c := 2 + r.Intn(40)
			s.Resize(c, 1+r.Intn(8))
			checkGrid(t, s)
			if got := text(); got != want {
				t.Fatalf("round %d: at %d columns the text is\n%q\nwas\n%q", round, c, got, want)
			}
			if !alt {
				x, y := s.Cursor()
				if !s.cur.wrapNext {
					x--
				}
				if x < 0 || s.Cell(x, y).Rune != 'x' {
					t.Fatalf("round %d: at %d columns the cursor (%d,%d) is not after the x: wrapNext %v, %d rows, screen %q",
						round, c, x, y, s.cur.wrapNext, s.rows, rows(s))
				}
			}
		}
		if !alt {
			s.Resize(cols, 200)
			s.Resize(cols+1, 200)
			s.Resize(cols, 200)
			if got := strings.Join(rows(s), "\n"); got != wantRows {
				t.Fatalf("round %d: back at %d columns the rows are\n%q\nwere\n%q", round, cols, got, wantRows)
			}
		}
	}
}

// reflowScreen returns a screen holding n lines of history, one line in
// five long enough to wrap at 80 columns.
func reflowScreen(n int) *Screen {
	s := NewScreen(80, 40, nil)
	s.SetScrollback(n)
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d of a fairly ordinary log with some words in it", i)
		if i%5 == 0 {
			b.WriteString(", and now and then a line that is too long for the window and wraps")
		}
		b.WriteString("\r\n")
	}
	s.Write([]byte(b.String()))
	return s
}

var reflowWidths = []int{60, 100, 80, 132, 40}

// reflowCycle resizes through reflowWidths and back to 80 columns and
// returns how long that took.
func reflowCycle(s *Screen) time.Duration {
	start := time.Now()
	for _, cols := range reflowWidths {
		s.Resize(cols, 40)
	}
	s.Resize(80, 40)
	return time.Since(start)
}

// scalingRatio times small, which works on a tenth of the data, against
// big and returns the best time per call of each and their ratio. Each
// small sample runs small ten times, so a sample does as much work and lasts
// as long as one call of big and both sides are equally exposed to other
// load on the machine; the samples alternate between the two, and each side
// keeps the best of the same number of rounds.
func scalingRatio(rounds int, small, big func()) (dSmall, dBig time.Duration, ratio float64) {
	const perSample = 10
	dSmall, dBig = time.Duration(1<<62), time.Duration(1<<62)
	for range rounds {
		start := time.Now()
		for range perSample {
			small()
		}
		dSmall = min(dSmall, time.Since(start)/perSample)
		start = time.Now()
		big()
		dBig = min(dBig, time.Since(start))
	}
	return dSmall, dBig, float64(dBig) / float64(max(dSmall, time.Nanosecond))
}

// The test does not depend on how fast the machine is: it times the same
// reflows at 10k and 100k lines in one run and checks that ten times the
// history costs about ten times the time. A reflow that is quadratic in the
// number of lines would cost 100 times as much; the limit of 30 leaves
// room for cache effects and a noisy machine. scalingRatio interleaves the
// two sizes and gives each sample the same amount of work, so load on the
// machine slows both sides alike. BenchmarkReflow100kLines tracks the
// absolute speed.
func TestReflow100kLines(t *testing.T) {
	if testing.Short() {
		t.Skip("big history")
	}
	const small, big, rounds, maxRatio = 10000, 100000, 7, 30.0
	sSmall, s := reflowScreen(small), reflowScreen(big)
	dSmall, dBig, ratio := scalingRatio(rounds,
		func() { reflowCycle(sSmall) },
		func() { reflowCycle(s) })
	t.Logf("reflow cycle: %d lines %v, %d lines %v, ratio %.1f (limit %.0f)", small, dSmall, big, dBig, ratio, maxRatio)
	if ratio > maxRatio {
		t.Errorf("reflow of %d lines took %.1f times as long as of %d lines (%v and %v), want under %.0f times: it is no longer linear", big, ratio, small, dBig, dSmall, maxRatio)
	}
	want := allText(reflowScreen(big))
	s.Resize(250, 40)
	if got := allText(s); len(got) < len(want)/3 || !strings.HasSuffix(want, got) {
		t.Error("the text changed")
	}
}

func BenchmarkReflow100kLines(b *testing.B) {
	s := reflowScreen(100000)
	b.ResetTimer()
	for range b.N {
		reflowCycle(s)
	}
}

// Whatever a program wrote, a reflow leaves a sound grid: every line the
// new width, wide characters whole, marks in order and nothing below the
// screen.
func TestReflowStorm(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	s := NewScreen(80, 24, func([]byte) {})
	s.SetScrollback(300)
	for i := range 1500 {
		s.Write(randomBytes(r, r.Intn(3000)))
		if r.Intn(4) == 0 {
			s.Write([]byte("\x1b]133;A\x07"))
		}
		p, q := Pos{s.FirstLine() + r.Int63n(int64(s.rows+s.HistoryLen())), r.Intn(s.cols)}, Pos{s.LastLine() + 3, 500}
		was := s.cols
		s.Resize(1+r.Intn(120), 1+r.Intn(50), &p, &q)
		if s.cols == was {
			continue // nothing moved
		}
		for n := s.hist.total - int64(s.hist.n); n <= s.LastLine(); n++ {
			var l []Cell
			if n >= s.hist.total {
				l = s.buf.lines[n-s.hist.total]
			} else {
				l = s.hist.at(int(n - s.hist.total + int64(s.hist.n)))
			}
			if len(l) != s.cols {
				t.Fatalf("step %d: line %d has %d cells, want %d", i, n, len(l), s.cols)
			}
			for x, c := range l {
				if c.Width == 2 && (x+1 >= len(l) || l[x+1].Width != 0) {
					t.Fatalf("step %d: line %d col %d: wide %q without its second half", i, n, x, c.Rune)
				}
			}
		}
		if x, y := s.Cursor(); x < 0 || x >= s.cols || y < 0 || y >= s.rows {
			t.Fatalf("step %d: cursor %d,%d outside %dx%d", i, x, y, s.cols, s.rows)
		}
		if p.Col < 0 || p.Col >= s.cols || q.Col != s.cols-1 || p.Line > s.LastLine() {
			t.Fatalf("step %d: tracked positions %+v %+v on a screen %d wide ending at %d", i, p, q, s.cols, s.LastLine())
		}
		for k, m := range s.marks {
			if m > s.LastLine() || k > 0 && m <= s.marks[k-1] {
				t.Fatalf("step %d: marks %v, last line %d", i, s.marks, s.LastLine())
			}
		}
		for _, pl := range s.gfx.placements {
			if pl.line > s.LastLine() || pl.Col < 0 || pl.Col >= s.cols {
				t.Fatalf("step %d: placement at line %d col %d, last line %d", i, pl.line, pl.Col, s.LastLine())
			}
		}
	}
}

// While the shell edits its command line, that line keeps its rows through
// a resize, so the shell's redraw (up as many rows as the line took, then
// erase to the end of the screen) replaces it without leaving a copy.
func TestReflowShellEditing(t *testing.T) {
	const prompt = "user@host ~/some/long/path $ "
	redraw := func(s *Screen, up int) {
		if up > 0 {
			feed(s, fmt.Sprintf("\x1b[%dA", up))
		}
		feed(s, "\r\x1b[J"+prompt+"ls")
	}
	s, _ := newTest(20, 6)
	s.SetScrollback(100)
	s.SetShellEditing(true)
	feed(s, "out\r\n"+prompt+"ls")
	expectRows(t, s, "out", "user@host ~/some/lon", "g/path $ ls")
	for _, w := range []int{12, 9, 30, 40, 7, 20} {
		_, y := s.Cursor()
		up := y - 1 // the rows the line took at the old width, less one
		s.Resize(w, 6)
		_, y2 := s.Cursor()
		if y2 != y {
			t.Fatalf("at %d columns the cursor moved from row %d to %d", w, y, y2)
		}
		redraw(s, up)
		if got := allText(s); got != "out\n"+prompt+"ls" {
			t.Fatalf("at %d columns after the redraw: %q", w, got)
		}
		checkGrid(t, s)
	}
	// Resizes the shell never hears of (it is told once the size settles,
	// and not at all when that is the size it had) give the line back
	// whole.
	for _, w := range []int{9, 4, 31, 13} {
		s.Resize(w, 6)
	}
	s.Resize(20, 6)
	expectRows(t, s, "out", "user@host ~/some/lon", "g/path $ ls")
	expectCursor(t, s, 11, 2)
	// A command running: its line is rewrapped as usual.
	s.SetShellEditing(false)
	s.Resize(10, 6)
	if got := allText(s); got != "out\n"+prompt+"ls" {
		t.Errorf("rewrapped: %q", got)
	}
}

// A prompt that exactly fills its row leaves the cursor waiting at the
// edge; the shell counts it as on the next row, and a resize puts it there.
func TestReflowShellEditingFullRow(t *testing.T) {
	s, _ := newTest(10, 4)
	s.SetShellEditing(true)
	feed(s, "out\r\n0123456789")
	s.Resize(6, 4)
	expectRows(t, s, "out", "012345")
	expectCursor(t, s, 0, 2)
	feed(s, "\x1b[1A\r\x1b[J0123456789")
	if got := allText(s); got != "out\n0123456789" {
		t.Errorf("after the redraw: %q", got)
	}
	checkGrid(t, s)
}

// A screen filled to the bottom stays filled to the bottom: narrowing
// sends its top rows into history and widening brings them back, so
// resizing back and forth doesn't creep the text up the screen.
func TestReflowFullScreenRoundTrip(t *testing.T) {
	s, _ := newTest(20, 4)
	s.SetScrollback(100)
	feed(s, "first line\r\n0123456789abcdef\r\nxy\r\nmore text here\r\n$ ")
	want := rows(s)
	_, y0 := s.Cursor()
	for range 5 {
		for _, w := range []int{8, 5, 13, 3} {
			s.Resize(w, 4)
			checkGrid(t, s)
		}
		s.Resize(20, 4)
		if got := rows(s); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("rows\n got %q\nwant %q", got, want)
		}
		if _, y := s.Cursor(); y != y0 {
			t.Fatalf("cursor on row %d, was %d", y, y0)
		}
	}
	if got := allText(s); got != "first line\n0123456789abcdef\nxy\nmore text here\n$" {
		t.Errorf("text %q", got)
	}
}
