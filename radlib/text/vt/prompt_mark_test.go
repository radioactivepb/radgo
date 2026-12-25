package vt

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Prompts as a shell draws them that sends OSC 133 A before its prompt,
// and so not again after a clear, and one that has it in its prompt.
const (
	markA     = "\x1b]133;A\a"
	pasteOn   = "\x1b[?2004h"
	drawn     = "$ \x1b]133;B\a"
	ctrlL     = "\x1b[H\x1b[2J"
	olderCmd  = markA + pasteOn + drawn + "false\x1b[?2004l\r\n\x1b]133;C\aoops\r\n\x1b]133;D;1\a"
	twoRows   = "~/src\r\n" + drawn
	jobPrints = "\r\n[1]+  Done   sleep 1\r\n"
)

// marksAt are the rows of the screen that have a prompt mark; rows of the
// history come out below 0.
func marksAt(s *Screen) (rows []int) {
	for _, m := range s.PromptMarks(s.FirstLine(), s.LastLine()) {
		rows = append(rows, int(m.Line-s.hist.total))
	}
	return rows
}

// The mark a clear takes comes back with the prompt.
func TestPromptMarkAfterClear(t *testing.T) {
	for _, c := range []struct {
		name, before, clear string
		cols                int
		want                []int
	}{
		{"first prompt", markA + pasteOn + drawn, ctrlL + drawn, 40, []int{0}},
		{"older prompt on the screen", olderCmd + markA + pasteOn + drawn, ctrlL + drawn, 40, []int{0}},
		{"no bracketed paste", markA + drawn, ctrlL + drawn, 40, []int{0}},
		{"typed line", markA + pasteOn + drawn + "ls -l", ctrlL + drawn + "ls -l", 40, []int{0}},
		{"twice", markA + pasteOn + drawn, ctrlL + drawn + ctrlL + drawn, 40, []int{0}},
		{"both clears of bash 5.3", markA + pasteOn + drawn, ctrlL + ctrlL + drawn, 40, []int{0}},
		{"after a job's lines", markA + pasteOn + drawn + jobPrints + drawn, ctrlL + drawn, 40, []int{0}},
		{"prompt of two rows", markA + pasteOn + twoRows, ctrlL + twoRows, 40, []int{0}},
		{"two rows after a job", markA + pasteOn + twoRows + jobPrints + twoRows, ctrlL + twoRows, 40, []int{0}},
		{"redraw=0", "\x1b]133;A;redraw=0\a" + pasteOn + drawn, ctrlL + drawn, 40, []int{0}},
		{"A in the prompt", pasteOn + markA + drawn, ctrlL + markA + drawn, 40, []int{0}},
		{"A in a prompt of two rows", pasteOn + markA + twoRows, ctrlL + markA + twoRows, 40, []int{0}},
		{"never A", pasteOn + drawn, ctrlL + drawn, 40, nil},
		{"never A, at a job's lines", pasteOn + drawn + jobPrints + drawn, ctrlL + drawn, 40, nil},
	} {
		for _, cut := range []bool{false, true} {
			s := NewScreen(c.cols, 8, &Options{Scrollback: 100})
			s.Write([]byte(c.before))
			if b := []byte(c.clear); cut {
				for i := range b {
					s.Write(b[i : i+1])
				}
			} else {
				s.Write(b)
			}
			if got := marksAt(s); !slices.Equal(got, c.want) {
				t.Errorf("%s (cut %v): marks on rows %v, want %v", c.name, cut, got, c.want)
			}
			in, ok := s.InputStart()
			if ok != (c.want != nil) {
				t.Errorf("%s (cut %v): input start %v %v", c.name, cut, in, ok)
			}
			if row, col := strings.Count(c.clear[strings.LastIndex(c.clear, "\x1b[2J"):], "\n"), 2; ok &&
				(in.Line != s.hist.total+int64(row) || in.Col != col) {
				t.Errorf("%s (cut %v): input starts at %+v", c.name, cut, in)
			}
		}
	}
}

// With an older prompt in the history, that one was found for the prompt
// after the clear. It keeps its exit status and output.
func TestPromptMarkAfterClearWithHistory(t *testing.T) {
	for _, a := range []string{markA, "\x1b]133;A;redraw=0\a"} {
		s := NewScreen(40, 4, &Options{Scrollback: 100})
		s.Write([]byte(olderCmd + strings.Repeat(olderCmd, 4) + a + pasteOn + drawn))
		old := s.PromptMarks(s.FirstLine(), s.hist.total-1)
		n := len(old)
		s.Write([]byte(ctrlL + drawn))
		got := s.PromptMarks(s.FirstLine(), s.LastLine())
		if len(got) != n+1 || !slices.Equal(got[:n], old) || got[n].Line != s.hist.total || got[n].HasExit || got[n].Done {
			t.Fatalf("marks %+v, want %+v and the prompt's", got, old)
		}
		if l, ok := s.Prompt(s.LastLine()+1, -1); !ok || l != s.hist.total {
			t.Errorf("Prompt finds line %d %v, want %d", l, ok, s.hist.total)
		}
		if from, to, ok := s.OutputAt(old[0].Line); !ok || s.Text(from, to) != "oops" {
			t.Errorf("output of the oldest prompt: %q %v", s.Text(from, to), ok)
		}
		if s.prompt.partial != (a != markA) {
			t.Errorf("%q: redraw=0 is %v after the clear", a, s.prompt.partial)
		}
		// The next command's status goes to the mark that came back.
		s.Write([]byte("true\x1b[?2004l\r\n\x1b]133;C\aout\r\n\x1b]133;D;3\a" + a + pasteOn + drawn))
		if got = s.PromptMarks(s.FirstLine(), s.LastLine()); len(got) != n+2 || got[n].Exit != 3 || !got[n].Done {
			t.Errorf("after a command: marks %+v", got)
		}
		if from, to, ok := s.LastOutput(); !ok || s.Text(from, to) != "out" {
			t.Errorf("last output %q %v", s.Text(from, to), ok)
		}
	}
}

// bash 5.3 clears the screen itself before each drawing of a line taller
// than the window. What was above the prompt comes back then, with its
// marks, exit status and output, and the prompt has one mark on its first
// row, wherever that is.
func TestPromptMarkTallLine(t *testing.T) {
	for name, a := range map[string][2]string{"before the prompt": {markA, ""}, "in the prompt": {"", markA}} {
		s := NewScreen(20, 6, &Options{Scrollback: 100})
		s.Write([]byte("before\r\n" + olderCmd + a[0] + pasteOn + a[1] + drawn))
		line := strings.Repeat("0123456789", 14)
		for i := range 5 {
			s.Write([]byte(ctrlL + a[1] + drawn + line[:120+i]))
		}
		m := s.PromptMarks(s.FirstLine(), s.LastLine())
		if len(m) != 2 || m[0].Exit != 1 || !m[0].Done || m[1].Done {
			t.Fatalf("%s: marks %+v\n%q", name, m, logicalLines(s))
		}
		if got := []string{s.Text(Pos{Line: m[0].Line}, Pos{Line: m[0].Line, Col: 20}), s.Text(Pos{Line: m[1].Line}, Pos{Line: m[1].Line, Col: 4})}; got[0] != "$ false" || got[1] != "$ 012" {
			t.Errorf("%s: marked rows %q", name, got)
		}
		if from, to, ok := s.LastOutput(); !ok || s.Text(from, to) != "oops" {
			t.Errorf("%s: last output %q %v", name, s.Text(from, to), ok)
		}
		if got := logicalLines(s); len(got) != 4 || got[0] != "before" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// B marks nothing while a command runs, whatever it clears.
func TestPromptMarkNotInOutput(t *testing.T) {
	s := NewScreen(40, 6, &Options{Scrollback: 100})
	s.Write([]byte(markA + pasteOn + drawn + "watch\x1b[?2004l\r\n\x1b]133;C\a" + ctrlL + "x \x1b]133;B\a"))
	if got := marksAt(s); got != nil {
		t.Errorf("marks on rows %v", got)
	}
}

// With SetClearKeeps the prompt cleared goes to the history with its mark,
// and the one drawn has its own.
func TestPromptMarkClearKeeps(t *testing.T) {
	for name, a := range map[string][2]string{"before the prompt": {markA, ""}, "in the prompt": {"", markA}, "never": {}} {
		s := NewScreen(40, 6, &Options{Scrollback: 100})
		s.SetClearKeeps(true)
		s.Write([]byte("one\r\n" + a[0] + pasteOn + a[1] + drawn + ctrlL + a[1] + drawn))
		want := []int{-1, 0}
		if name == "never" {
			want = nil
		}
		if got := marksAt(s); !slices.Equal(got, want) {
			t.Errorf("%s: marks on rows %v, want %v", name, got, want)
		}
		if in, ok := s.InputStart(); ok != (want != nil) || ok && in.Line != s.hist.total {
			t.Errorf("%s: input start %+v %v", name, in, ok)
		}
	}
}

// Nothing but marks depends on where A is sent: the text, the cursor and
// the history are the same with it, also through a new size, and the
// prompt keeps one mark.
func TestPromptMarkOnlyMarks(t *testing.T) {
	state := func(s *Screen) string {
		return fmt.Sprintf("%q cursor %d,%d history %d", logicalLines(s), s.cur.x, s.cur.y, s.HistoryLen())
	}
	for _, keeps := range []bool{false, true} {
		for _, prompt := range []string{drawn, twoRows} {
			for _, typed := range []string{"", "ls", strings.Repeat("0123456789", 25)} {
				for _, redraw := range []bool{false, true} {
					var got [2]string
					for i, again := range []string{"", markA} {
						s := NewScreen(30, 6, &Options{Scrollback: 200})
						s.SetClearKeeps(keeps)
						s.SetShellEditing(true)
						s.Write([]byte(strings.Repeat(olderCmd, 3) + markA + pasteOn + prompt))
						s.Write([]byte(ctrlL + again + prompt + typed))
						if redraw {
							s.ResizeAtRedraw(24, 6)
							s.Write([]byte("\r\x1b[K" + again + prompt + typed))
						} else {
							s.Resize(24, 6)
						}
						got[i] = state(s)
						m := marksAt(s)
						if in, ok := s.InputStart(); !ok || len(m) == 0 || int64(m[len(m)-1])+s.hist.total > in.Line {
							t.Errorf("keeps %v %q %q redraw %v A again %v: marks %v, input %+v %v", keeps, prompt, typed, redraw, again != "", m, in, ok)
						}
					}
					if got[0] != got[1] {
						t.Errorf("keeps %v %q %q redraw %v:\n%s\nwith A again\n%s", keeps, prompt, typed, redraw, got[0], got[1])
					}
				}
			}
		}
	}
}

// After a new size bash goes back to the last row of its prompt only. The mark
// is still on the first one, and the B of that drawing puts none on the last.
func TestPromptMarkTwoRowsNewSize(t *testing.T) {
	for name, a := range map[string][2]string{"before the prompt": {markA, ""}, "in the prompt": {"", markA}} {
		s := NewScreen(40, 8, &Options{Scrollback: 100})
		s.SetShellEditing(true)
		s.SetRedrawSign(RedrawErases)
		s.Write([]byte("one\r\n" + a[0] + pasteOn + a[1] + twoRows + "ls"))
		for i, cols := range []int{30, 50, 20} {
			s.ResizeAtRedraw(cols, 8)
			s.Write([]byte("\r\x1b[K" + drawn + "ls"))
			if got := marksAt(s); !slices.Equal(got, []int{1}) {
				t.Errorf("%s, size %d: marks on rows %v, want the prompt's first", name, i, got)
			}
		}
		// And a clear after it still brings the mark back.
		s.Write([]byte(ctrlL + a[1] + twoRows + "ls"))
		if got := marksAt(s); !slices.Equal(got, []int{0}) {
			t.Errorf("%s, after a clear: marks on rows %v", name, got)
		}
	}
}

// zsh erases below the cursor after its clear, before it draws. That is the
// same prompt, and its mark comes back.
func TestPromptMarkEraseStartsPrompt(t *testing.T) {
	s := NewScreen(40, 8, &Options{Scrollback: 100})
	s.SetEraseStartsPrompt(true)
	s.Write([]byte(markA + "\r\x1b[J" + drawn + pasteOn + "ls" + ctrlL + "\r\x1b[J" + drawn + "ls"))
	if got := marksAt(s); !slices.Equal(got, []int{0}) {
		t.Errorf("marks on rows %v", got)
	}
}

// bash 5.3 draws only the last row of its prompt again when the typed line is
// taller than the window. The first row goes to the history with the mark.
func TestPromptMarkTallLineTwoRows(t *testing.T) {
	line := strings.Repeat("0123456789", 14)
	for name, a := range map[string][2]string{"before the prompt": {markA, ""}, "in the prompt": {"", markA}} {
		for _, cut := range []int{64, 1000} { // fewer at a time is typing
			s := NewScreen(20, 6, &Options{Scrollback: 100})
			s.Write([]byte("one\r\n" + a[0] + pasteOn + a[1] + twoRows + "ls"))
			for b := range slices.Chunk([]byte(ctrlL+drawn+line), cut) {
				s.Write(b)
			}
			m := s.PromptMarks(s.FirstLine(), s.LastLine())
			if len(m) != 1 || s.Text(Pos{Line: m[0].Line}, Pos{Line: m[0].Line, Col: 19}) != "~/src" {
				t.Errorf("%s, cut %d: marks %+v\n%q", name, cut, m, logicalLines(s))
			}
		}
	}
}

// bash 5.3 clears the screen before it draws for a new size in which its
// prompt is taller than what it takes for the window. A line of output that
// began in the history and went on at the top of the screen is one line still,
// also when A came before the prompt and is not in it.
func TestPromptMarkClearForNewSize(t *testing.T) {
	const (
		a      = "\x1b]133;A;redraw=0\a"
		prompt = "radon@radon ~/some/long/directory/name/for/wrapping (git-branch-name) $ \x1b]133;B\a"
		// The same as bash draws it 10 columns wide.
		narrow = "radon@rado\r\n\rn ~/some/l\r\n\rong/directory/name/for/wrapping (git-branch-name) $ \x1b]133;B\a"
	)
	long := strings.Repeat("abcdefg ", 7) + "z"
	for name, c := range map[string]struct{ before, in string }{"before the prompt": {a, ""}, "in the prompt": {"", a}} {
		s := NewScreen(40, 6, &Options{Scrollback: 100})
		s.PtySized(40)
		s.SetShellEditing(true)
		s.Write([]byte("one\r\n" + long + "\r\ntwo\r\nthree\r\n" + c.before + pasteOn + c.in + prompt))
		want := logicalLines(s)
		s.Resize(10, 6)
		s.PtySized(10)
		s.Write([]byte("\r\x1b[K\r\x1b[A\x1b[K\r" + ctrlL + c.in + narrow))
		s.Resize(40, 6)
		s.PtySized(40)
		s.Write([]byte("\r\x1b[K" + strings.Repeat("\r\x1b[A\x1b[K", 7) + "\r" + c.in + prompt))
		if got := logicalLines(s); !slices.Equal(got, want) {
			t.Errorf("%s: the lines are\n%q, want\n%q", name, got, want)
		}
	}
}
