package vt

import (
	"fmt"
	"strings"
	"testing"
)

// fish draws its prompt and line over the old ones and erases what is left
// behind them. It then goes up to the first row and down to the cursor's
// with CR LF. In a window too short for the drawing none of that may keep
// Resize from putting its start on the screen's first row, or fish goes up
// into the output once the window is wide again. What fish sends here was
// recorded with fish 3.7, less the colours (#335).
func TestResizeFishPromptTallerThanWindow(t *testing.T) {
	const line = "radon@radon ~/some/long/directory/name/for/wrapping (git-branch-name) $ "
	const typed = "echo unfinished input line that is typed and not sent"
	up := func(n int) string { return "\r\r" + strings.Repeat("\x1b[A", n) }
	gone := resizeShell(t, false, "\x1b[?2004h\r"+line+typed, []answer{
		{10, 6, up(2) + "…-name) $ \r\x1b[8C  " + typed + "\x1b[J" + strings.Repeat("\x1b[A", 6) + "\r" + strings.Repeat("\r\n", 6) + "\x1b[3C"},
		{40, 6, up(6) + "…/name/for/wrapping (git-branch-name) $ \r\x1b[38C  " + typed + "\x1b[J\x1b[A\x1b[A\r\r\n\r\n\x1b[13C"},
	})
	if len(gone) > 0 {
		t.Errorf("a long prompt: lost %q", gone)
	}

	const tall = "echo " + "unfinished input line unfinished input line unfinished input line unfinished input line not sent"
	gone = resizeShell(t, false, "\x1b[?2004h\r$ "+tall, []answer{
		{15, 6, up(2) + "$ " + tall + "\x1b[J" + strings.Repeat("\x1b[A", 6) + "\r" + strings.Repeat("\r\n", 6) + "\x1b[13C"},
		{12, 5, ""}, // on the way, which fish is not told of
		{40, 6, up(6) + "$ " + tall + "\x1b[J\x1b[A\x1b[A\r\r\n\r\n\x1b[23C"},
	})
	if len(gone) > 0 {
		t.Errorf("a long line: lost %q", gone)
	}
}

// When a job has printed below the prompt fish draws on the row the cursor
// is on. The old prompt is not where it goes back to then, but the new
// drawing is, from the next size on.
func TestResizeFishBelowJobOutput(t *testing.T) {
	const prompt = "$ echo unfinished input line that is typed"
	s, _ := newTest(20, 5)
	s.SetScrollback(100)
	s.PtySized(20)
	feed(s, "before\r\n\x1b[?2004h\r"+prompt)
	s.SetShellEditing(true)
	feed(s, "\r\njob1\r\njob2\r\njob3\r\n\r\x1b[2C\r"+prompt+"\x1b[K")
	for range 3 {
		s.Resize(60, 14) // the typed line takes one row of it, three before
		s.PtySized(60)
		feed(s, "\r\r\x1b[A\x1b[A"+prompt+"\x1b[J")
		s.Resize(20, 5)
		s.PtySized(20)
		feed(s, "\r\r"+prompt+"\x1b[J")
	}
	got := allText(s)
	for _, l := range []string{"before", "job1", "job2", "job3"} {
		if !strings.Contains(got, l) {
			t.Errorf("%s is gone:\n%s", l, got)
		}
	}
	if at := s.prompt.at.Line; at != s.hist.total+int64(s.cur.y)-2 {
		t.Errorf("the prompt starts on line %d, the cursor is on %d", at, s.hist.total+int64(s.cur.y))
	}
}

// Once fish has drawn for a size, that is where its prompt starts, and the
// rows from there are kept as fish counts them: also when its line just fills
// a row and the cursor is on an empty one below, a logical line of its own.
func TestResizeFishCursorBelowFullRow(t *testing.T) {
	const line = "$ echo unfinished input line that is ty"
	var out []answer
	for range 2 {
		out = append(out,
			answer{13, 4, "\r\r\x1b[A" + line + "\r\x1b[A\x1b[A\r\n\r\n\r\n"},
			answer{41, 6, "\r\r\x1b[A\x1b[A\x1b[A" + line + "\x1b[J\r\x1b[39C"},
			answer{24, 8, "\r\r" + line + "\x1b[J"})
	}
	s, _ := newTest(24, 8)
	s.SetScrollback(100)
	s.PtySized(24)
	for i := range 12 {
		feed(s, fmt.Sprintf("L%02d.\r\n", i))
	}
	feed(s, "\x1b[?2004h\r"+line)
	s.SetShellEditing(true)
	for _, a := range out {
		s.Resize(a.cols, a.rows)
		s.PtySized(a.cols)
		feed(s, a.out)
	}
	got := allText(s)
	for i := range 12 {
		if l := fmt.Sprintf("L%02d.", i); !strings.Contains(got, l) {
			t.Errorf("%s is gone", l)
		}
	}
	// And no rows of an older drawing are taken for cut ones.
	if n := strings.Count(got, "echo unf"); n != 1 {
		t.Errorf("the typed line is there %d times:\n%s", n, got)
	}
}

// Rows that fish has drawn again are not the ones that Resize cut, though
// they start with the same text: another size doesn't bring those back.
func TestResizeFishDrawsOverCutRows(t *testing.T) {
	const line = "$ echo unfinished input line that is typed"
	s, _ := newTest(40, 6)
	s.SetScrollback(100)
	s.PtySized(40)
	feed(s, "before\r\n\x1b[?2004h\r"+line)
	s.SetShellEditing(true)
	s.Resize(15, 6)
	s.PtySized(15)
	feed(s, "\r\r\x1b[A"+line+"\x1b[J")
	s.Resize(40, 6)
	if got := allText(s); strings.Count(got, "input") != 1 {
		t.Errorf("a row came back:\n%s", got)
	}
}
