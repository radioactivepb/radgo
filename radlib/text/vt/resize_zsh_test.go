package vt

import (
	"fmt"
	"strings"
	"testing"
)

// answer is what a shell sent once its pty had the size cols by rows. With
// nothing sent the grid had that size on the way to the next only, and the
// shell was not told.
type answer struct {
	cols, rows int
	out        string
}

// zshPrompt is how zsh 5.9 starts to draw its prompt, and zshPath the
// coloured part that the prompts below have in common.
const (
	zshPrompt = "\x1b[0m\x1b[27m\x1b[24m\x1b[J"
	zshPath   = "\x1b[32mradon@radon\x1b[39m \x1b[34m~/some/long/directory/name/for/wrapping\x1b[39m"
)

// resizeShell prints 30 lines of output, some longer than the narrow windows,
// and draws a prompt with a typed line below them, in a window of 40x6.
// Then it resizes the grid (Resize and PtySized) to each size of answers,
// three times over, and plays what the shell sent for it. It returns the output
// that is gone.
func resizeShell(t *testing.T, zsh bool, drawing string, answers []answer) []string {
	t.Helper()
	s, _ := newTest(40, 6)
	s.SetScrollback(500)
	s.SetEraseStartsPrompt(zsh)
	s.PtySized(40)
	var want []string
	for i := range 30 {
		l := fmt.Sprintf("L%02d.", i)
		if i%3 == 0 {
			l += strings.Repeat("abcdefg ", 7) + "z"
		}
		want = append(want, l)
		feed(s, l+"\r\n")
	}
	feed(s, drawing)
	s.SetShellEditing(true)
	for range 3 {
		for _, a := range answers {
			s.Resize(a.cols, a.rows)
			if a.out != "" {
				s.PtySized(a.cols)
				feed(s, a.out)
			}
		}
	}
	got := logicalLines(s)
	var gone []string
	for _, l := range want {
		found := false
		for _, g := range got {
			found = found || strings.HasPrefix(g, l)
		}
		if !found {
			gone = append(gone, l)
		}
	}
	return gone
}

// zsh counts the rows of its drawing to go back up to where it started. In
// a window too short for the drawing that is in the history, and the
// drawing takes fewer rows once the window is wide again. The line breaks
// zsh sends itself must not keep Resize from putting the start on the
// screen's first row, or zsh goes up into the output. What zsh sends here
// was recorded (#335).
func TestResizeZshPromptTallerThanWindow(t *testing.T) {
	// A part of the line only has room in 19x3, after a break of zsh's own.
	const line = " (git-branch-name) $ "
	const drawing = "\r" + zshPrompt + zshPath + line + "\x1b[K\x1b[?2004hecho unfinished input line that is typed and not sent"
	narrow := answer{19, 3, "\x1b[A\x1b[A\r\r\x1b[A" + zshPrompt + zshPath + line + ">...\r\nine that is typed and not sent"}
	wide := answer{40, 6, "\x1b[A\x1b[A\r\r\x1b[3A" + zshPrompt + zshPath + line + "echo unfinished input line that is typed and not sent"}
	gone := resizeShell(t, true, drawing, []answer{narrow, wide})
	if len(gone) > 0 {
		t.Errorf("a line cut by zsh: lost %q", gone)
	}
	// A size on the way that the text fills must not bring output back.
	gone = resizeShell(t, true, drawing, []answer{narrow, {40, 4, ""}, wide})
	if len(gone) > 0 {
		t.Errorf("a line cut by zsh, in two steps: lost %q", gone)
	}

	// A prompt of two rows, with marks: the break between them.
	const two = zshPrompt + "\x1b]133;A\a" + zshPath + "\r\n\x1b[35m>\x1b[39m $ \x1b]133;B\a"
	gone = resizeShell(t, true, "\r"+two+"\x1b[K\x1b[?2004h", []answer{
		{10, 6, "\r\r\x1b[A\x1b[A" + two},
		{40, 6, "\r\r\x1b[6A" + two},
	})
	if len(gone) > 0 {
		t.Errorf("a prompt of two rows: lost %q", gone)
	}

	// At 12x3 the top of the screen stops zsh on its way up, below the row
	// it started on. That is not a drawing lower down.
	gone = resizeShell(t, true, "\r"+zshPrompt+zshPath+line+"\x1b[K\x1b[?2004hecho unfinish", []answer{
		{17, 4, "\x1b[A\r\r\x1b[A" + zshPrompt + zshPath + line + "echo unfinish \x1b[K\r"},
		{18, 10, "\x1b[A\r\x1b[4A" + zshPrompt + zshPath + line + "\r\necho unfinish\r\r\n\x1b[K\x1b[A\x1b[13C"},
		{12, 3, "\r\r\x1b[4A" + zshPrompt + zshPath + line + "\r\necho unfinish\x1b[K"},
		{52, 8, "\x1b[A\r\r\x1b[6A" + zshPrompt + zshPath + line + "echo unfinish\r\r\n\x1b[K\x1b[A\x1b[33C"},
	})
	if len(gone) > 0 {
		t.Errorf("stopped on the way up: lost %q", gone)
	}
}

// When a job has printed below the prompt, zsh draws below that from then
// on. The first row of the old prompt is not where it goes back to, and the
// rows it does go back over must stay in place.
func TestResizeZshBelowJobOutput(t *testing.T) {
	const prompt = "radon@radon ~\r\n> $ echo unfinished input line that is typed"
	s, _ := newTest(20, 6)
	s.SetScrollback(100)
	s.SetEraseStartsPrompt(true)
	s.PtySized(20)
	feed(s, "\r"+zshPrompt+prompt+"\x1b[K\x1b[?2004h")
	s.SetShellEditing(true)
	feed(s, "\r\njob1\r\njob2\r\njob3\r\njob4\r\n")
	feed(s, "\r"+zshPrompt+prompt)
	for range 3 {
		s.Resize(60, 14) // the typed line takes one row of it, three before
		s.PtySized(60)
		feed(s, "\r\r\x1b[3A"+zshPrompt+prompt)
		s.Resize(20, 6)
		s.PtySized(20)
		feed(s, "\r\r\x1b[A"+zshPrompt+prompt)
	}
	got := allText(s)
	for _, l := range []string{"job1", "job2", "job3", "job4"} {
		if !strings.Contains(got, l) {
			t.Errorf("%s is gone:\n%s", l, got)
		}
	}
}

// bash goes back to the last row of its prompt only, also when a mark says
// where the whole prompt starts. The rows known to be its line stay in place.
func TestResizeBashBelowJobOutput(t *testing.T) {
	const line = "> $ echo unfinished input line that is typed"
	s, _ := newTest(20, 6)
	s.SetScrollback(100)
	s.PtySized(20)
	feed(s, "\x1b[?2004h\x1b]133;A\aradon@radon ~\r\n"+line)
	s.SetShellEditing(true)
	feed(s, "\r\njob1\r\njob2\r\njob3\r\njob4\r\n")
	feed(s, "\r\x1b[K"+line)
	for range 3 {
		s.Resize(60, 14) // the line takes one row of it, three before
		s.PtySized(60)
		feed(s, "\r\x1b[K\x1b[A\x1b[K\x1b[A\x1b[K"+line)
		s.Resize(20, 6)
		s.PtySized(20)
		feed(s, "\r\x1b[K"+line)
	}
	got := allText(s)
	for _, l := range []string{"job1", "job2", "job3", "job4"} {
		if !strings.Contains(got, l) {
			t.Errorf("%s is gone:\n%s", l, got)
		}
	}
}

// A job can print any number of lines at the prompt. How far back the
// prompt started must not make every resize lay all of them out.
func TestResizeFarPromptStart(t *testing.T) {
	s, _ := newTest(40, 6)
	s.SetScrollback(30000)
	s.SetEraseStartsPrompt(true)
	s.PtySized(40)
	feed(s, "\r"+zshPrompt+"$ \x1b[K\x1b[?2004h")
	s.SetShellEditing(true)
	feed(s, "\r\n"+strings.Repeat("a line of the job\r\n", 20000)+"last")
	cols := 40
	allocs := testing.AllocsPerRun(20, func() {
		cols = 79 - cols
		s.Resize(cols, 6)
		s.PtySized(cols)
	})
	if allocs > 1000 {
		t.Errorf("%.0f allocations for a resize", allocs)
	}
}
