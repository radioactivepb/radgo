package vt

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// words is a typed line of n words that does not repeat (see repeats).
func words(n int) string {
	line := "echo"
	for i := range n {
		line += fmt.Sprintf(" w%03d", i*i)
	}
	return line
}

// bash 5.3 clears the screen before it draws a line taller than the window
// again. An A in its prompt comes right after that clear, and the last
// drawing leaves no copy all the same.
func TestPromptMarkTallCopies(t *testing.T) {
	const redraw0 = "\x1b]133;A;redraw=0\a"
	for _, c := range []struct {
		name          string
		before, again string // the prompt as it is first, and after a clear
		first         string // what its first row starts with
		above         string
		want          []string // the lines above the prompt's last row
		copies        int      // that stay, however often it is drawn
	}{
		{"A in the prompt", markA + drawn, markA + drawn, "$ echo", "", nil, 0},
		{"redraw=0", redraw0 + drawn, redraw0 + drawn, "$ echo", "", nil, 0},
		{"A before the prompt", markA + drawn, drawn, "$ echo", "", nil, 0},
		{"output", markA + drawn, markA + drawn, "$ echo", "out 1\r\nout 2\r\n", []string{"out 1", "out 2"}, 0},
		// The first drawing is not what comes after the clear: it shares a
		// row with output, or has a row more. It stays.
		{"output with no line break", markA + drawn, markA + drawn, "", "out 1\r\nout 2", []string{"out 1"}, 1},
		{"that, A before the prompt", markA + drawn, drawn, "", "out 1\r\nout 2", []string{"out 1"}, 1},
		{"two rows", markA + twoRows, drawn, "~/src", "out\r\n", []string{"out", "~/src"}, 1},
	} {
		for _, clear := range []string{ctrlL, ctrlL + ctrlL} {
			for _, n := range []int{25, 60, 600} {
				for _, cut := range []int{0, 1024} {
					s := NewScreen(20, 6, &Options{Scrollback: 2000})
					line := words(n)
					s.Write([]byte(c.above + pasteOn + c.before + line))
					rows := s.HistoryLen()
					for i := range 5 {
						b := []byte(clear + c.again + line)
						if cut == 0 {
							s.Write(b)
						} else {
							for p := range slices.Chunk(b, cut) {
								s.Write(p)
							}
						}
						name := fmt.Sprintf("%s, clears %d, %d words, cut %d, drawing %d", c.name, len(clear)/len(ctrlL), n, cut, i)
						got := logicalLines(s)
						if k := strings.Count(strings.Join(got, "\n"), "$ echo"); k != 1+c.copies {
							t.Errorf("%s: the prompt is there %d times", name, k)
						}
						if len(got) < len(c.want) || !slices.Equal(got[:len(c.want)], c.want) || !strings.HasSuffix(got[len(got)-1], line) {
							t.Errorf("%s: %q", name, got)
						}
						if h := s.HistoryLen(); h > (rows+1)*(1+c.copies) {
							t.Errorf("%s: %d rows in the history, %d before", name, h, rows)
						}
						m := s.PromptMarks(s.FirstLine(), s.LastLine())
						if len(m) != 1+c.copies || c.first != "" && !strings.HasPrefix(s.Text(Pos{Line: m[0].Line}, Pos{Line: m[0].Line, Col: 19}), c.first) {
							t.Errorf("%s: marks %+v", name, m)
						}
					}
				}
			}
		}
	}
}

func cellText(row []Cell) string {
	var b strings.Builder
	for _, c := range row {
		b.WriteRune(max(c.Rune, ' '))
	}
	return b.String()
}

// What a job prints at the prompt stays, whatever it looks like: with line
// breaks and without, and also where it repeats the drawing.
func TestPromptMarkTallCopiesJob(t *testing.T) {
	line := words(40)
	for name, job := range map[string]string{
		"lines":         "\r\njob 1\r\njob 2\r\n",
		"many lines":    "\r\n" + strings.Repeat("job line\r\n", 9) + "job end\r\n",
		"no line break": "job " + strings.ReplaceAll(words(50), "w", "j"),
		"as drawn":      "\r\n$ " + line + "\r\n",
		"last one open": "\r\njob 1\r\njob " + strings.ReplaceAll(words(50), "w", "j"),
	} {
		for _, clear := range []string{ctrlL, ctrlL + ctrlL} {
			for _, cut := range []int{4096, 1024} {
				var got [2]string
				for i, a := range []string{"", markA} { // A before the prompt, and in it
					s := NewScreen(20, 6, &Options{Scrollback: 500})
					s.Write([]byte("out\r\n" + markA + pasteOn + drawn + line))
					s.Write([]byte(clear + a + drawn + line))
					s.Write([]byte(job))
					all, rows := logicalLines(s), s.HistoryLen()
					if !strings.HasSuffix(job, "\n") {
						all = all[:len(all)-1]
					}
					var hist []string
					for n := range rows {
						hist = append(hist, cellText(s.AbsLine(s.FirstLine()+int64(n))))
					}
					for range 3 {
						for p := range slices.Chunk([]byte(clear+a+drawn+line), cut) {
							s.Write(p)
						}
					}
					text := strings.Join(logicalLines(s), "\n")
					got[i] = text
					// Two clears are Ctrl+L, which erases what is on the
					// screen. Of one, bash's own, only what the job has
					// printed after its last line break goes.
					if n := len(all); clear == ctrlL && !strings.HasPrefix(text, strings.Join(all, "\n")+"\n") {
						t.Errorf("%s, cut %d, A %q: want the %d lines of\n%q\nin\n%q", name, cut, a, n, all, text)
					}
					for n, want := range hist {
						if row := cellText(s.AbsLine(s.FirstLine() + int64(n))); row != want {
							t.Errorf("%s, clears %d, cut %d, A %q: row %d is %q, want %q", name, len(clear)/len(ctrlL), cut, a, n, row, want)
							break
						}
					}
				}
				if got[0] != got[1] {
					t.Errorf("%s: A before the prompt\n%q\nand in it\n%q", name, got[0], got[1])
				}
			}
		}
	}
}

// An A after something was drawn is a new prompt's, and what is above it is
// no copy, also when the same follows.
func TestPromptMarkTallNewPrompt(t *testing.T) {
	line := words(25)
	for name, between := range map[string]string{"text": "x\r", "line break": "\r\n", "line break and back": "\r\n\x1b[H"} {
		s := NewScreen(20, 6, &Options{Scrollback: 500})
		s.Write([]byte(pasteOn + markA + drawn + line))
		s.Write([]byte(ctrlL + between + markA + drawn + line)) // in one: a Write's end decides
		if n := strings.Count(strings.Join(logicalLines(s), "\n"), "$ echo"); n != 2 {
			t.Errorf("%s: %d drawings, want both: %q", name, n, logicalLines(s))
		}
	}
}

// With SetClearKeeps every drawing is kept.
func TestPromptMarkTallClearKeeps(t *testing.T) {
	line := words(25)
	s := NewScreen(20, 6, &Options{Scrollback: 500})
	s.SetClearKeeps(true)
	s.Write([]byte(pasteOn + markA + drawn + line))
	for range 3 {
		s.Write([]byte(ctrlL + markA + drawn + line))
	}
	if got := logicalLines(s); len(got) != 4 {
		t.Errorf("%d drawings, want 4: %q", len(got), got)
	}
}

// Through new sizes it is the same with A in the prompt as before it, and once
// bash has drawn for a size, drawing again leaves no more there.
func TestPromptMarkTallNewSize(t *testing.T) {
	line := words(40)
	var got [2][]string
	for i, a := range []string{"", markA} {
		s := NewScreen(20, 6, &Options{Scrollback: 500})
		s.SetShellEditing(true)
		s.SetRedrawSign(RedrawErases)
		s.PtySized(20)
		s.Write([]byte("out 1\r\nout 2\r\n" + pasteOn + markA + drawn + line))
		for _, cols := range []int{24, 17, 30, 20} {
			s.ResizeAtRedraw(cols, 6)
			s.PtySized(cols)
			s.Write([]byte("\r\x1b[K" + ctrlL + a + drawn + line))
			rows := s.HistoryLen()
			for range 3 {
				s.Write([]byte(ctrlL + a + drawn + line))
			}
			if n := s.HistoryLen(); n != rows {
				t.Errorf("A %q, %d columns: %d rows in the history, %d after the first drawing", a, cols, n, rows)
			}
			text := logicalLines(s)
			if len(text) < 3 || !slices.Equal(text[:2], []string{"out 1", "out 2"}) || text[len(text)-1] != "$ "+line {
				t.Errorf("A %q, %d columns: %q", a, cols, text)
			}
			got[i] = append(got[i], strings.Join(text, "\n"))
		}
	}
	if !slices.Equal(got[0], got[1]) {
		t.Errorf("A before the prompt\n%q\nand in it\n%q", got[0], got[1])
	}
}
