package vt

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Redraws for several sizes come after the grid has taken another one. The first
// is laid out in more rows than the shell counts, so the second starts too low
// and the top of the first stayed above it (#784).
func TestOverlappingRedraws(t *testing.T) {
	const input = "this is another long piece of text"
	const prompt = "\r\n╭─ alice@linux ~\r\n╰─ ✘ 127 ☢  "
	for _, marked := range []bool{false, true} {
		for _, rows := range []int{1, 2, 3, 20} {
			for _, n := range []int{1, 2, 3, 4, 40} {
				s, _ := newTest(96, 24)
				s.SetScrollback(1000)
				s.SetShell(ShellZsh)
				s.PtySized(96)
				draw := prompt
				if marked {
					draw = "\x1b]133;A\a" + prompt + "\x1b]133;B\a"
				}
				feed(s, "previous output\r\n\r"+zshPrompt+draw+"\x1b[K\x1b[?2004h"+input)
				s.SetShellEditing(true)
				want := allText(s)
				redraw := "\r\r\x1b[A\x1b[A" + zshPrompt + draw + input
				s.Resize(54, 10)
				s.PtySized(54)
				s.Resize(9, rows)
				feed(s, strings.Repeat(redraw, n))
				checkGrid(t, s)
				if got := allText(s); got != want {
					t.Errorf("marked %v, %d redraws at 9x%d: got %q, want %q", marked, n, rows, got, want)
				}
				s.Resize(96, 24)
				s.PtySized(96)
				feed(s, redraw)
				checkGrid(t, s)
				if got := allText(s); got != want {
					t.Errorf("marked %v, %d redraws at 9x%d and back: got %q, want %q", marked, n, rows, got, want)
				}
				if m := s.PromptMarks(0, s.LastLine()); marked && len(m) != 1 {
					t.Errorf("%d redraws at 9x%d: %d prompt marks, want 1", n, rows, len(m))
				}
			}
		}
	}
}

// As TestOverlappingRedraws, for bash, which erases row by row and draws the last
// row of its prompt only.
func TestOverlappingRedrawsBash(t *testing.T) {
	const line = "$ this is another long piece of text"
	for _, n := range []int{1, 2, 4, 40} {
		for _, rows := range []int{2, 20} {
			s, _ := newTest(96, 24)
			s.SetScrollback(1000)
			s.SetShell(ShellBash)
			s.PtySized(96)
			feed(s, "previous output\r\n\x1b[?2004halice@linux ~\r\n"+line)
			s.SetShellEditing(true)
			want := allText(s)
			s.Resize(54, 10)
			s.PtySized(54)
			s.Resize(9, rows)
			feed(s, strings.Repeat("\r\x1b[K\r"+line, n))
			s.Resize(96, 24)
			s.PtySized(96)
			feed(s, "\r\x1b[K\r"+line)
			checkGrid(t, s)
			if got := allText(s); got != want {
				t.Errorf("%d redraws at 9x%d: got %q, want %q", n, rows, got, want)
			}
		}
	}
}

// What a job prints between two drawings is not the shell's, whatever it looks
// like, and stays when the next ones overlap.
func TestOverlappingRedrawsKeepOutput(t *testing.T) {
	const line = "ls -l /some/where/else"
	for _, sh := range []struct {
		kind         ShellKind
		first, again string
	}{
		{ShellZsh, "\r" + zshPrompt + "# \x1b[K\x1b[?2004h" + line, "\r\r" + zshPrompt + "# " + line},
		{ShellBash, "\x1b[?2004h# " + line, "\r\x1b[K\r# " + line},
	} {
		for _, job := range []string{
			"\r\njob 1\r\njob 2\r\n",          // lines
			"\r\n#\r\n",                       // that read like the prompt
			"\r\n# " + line + "\r\n",          // or like all of the drawing
			"\r\n\r\n\r\n",                    // or that are blank
			strings.Repeat(" 10%", 60),        // no line break, more than the shell goes up over
			"\r\n" + strings.Repeat("\n", 30), // far down
		} {
			s, _ := newTest(40, 10)
			s.SetScrollback(1000)
			s.SetShell(sh.kind)
			s.PtySized(40)
			feed(s, "before\r\n"+sh.first)
			s.SetShellEditing(true)
			feed(s, job)
			above := s.hist.total + int64(s.cur.y) // the shell goes up over no row
			var want []string
			for n := s.FirstLine(); n < above; n++ {
				want = append(want, string(squeezed(nil, s.AbsLine(n))))
			}
			s.Resize(30, 8)
			s.PtySized(30)
			s.Resize(60, 9)
			feed(s, sh.again+sh.again+sh.again)
			s.PtySized(60)
			feed(s, sh.again)
			checkGrid(t, s)
			s.Resize(40, 10)
			s.PtySized(40)
			feed(s, sh.again)
			got := strings.Join(rowTexts(s), "\n")
			if w := strings.Join(want, "\n"); !strings.HasPrefix(got, w) {
				t.Errorf("shell %v, job %q: got\n%q\nwant at the top\n%q", sh.kind, job, got, w)
			}
		}
	}
}

func rowTexts(s *Screen) []string {
	var rows []string
	for n := s.FirstLine(); n <= s.LastLine(); n++ {
		rows = append(rows, string(squeezed(nil, s.AbsLine(n))))
	}
	return rows
}

// zsh lists completions after an erase to the end of the screen too. The prompt
// above them is no copy, also when the list starts as it reads.
func TestCompletionListIsNoRedraw(t *testing.T) {
	s, _ := newTest(40, 10)
	s.SetShell(ShellZsh)
	s.PtySized(40)
	feed(s, "one\r\n\r"+zshPrompt+"$ \x1b[K\x1b[?2004h")
	s.SetShellEditing(true)
	s.Resize(30, 10)
	s.PtySized(30)
	feed(s, "\r\r"+zshPrompt+"$ ")
	feed(s, "\r\r\n\x1b[J$HOME  $PATH\x1b[A"+"\x1b[0m\x1b[27m\x1b[24m\r\x1b[2C\x1b[K")
	expect(t, s, "one\n$\n$HOME  $PATH\n\n\n\n\n\n\n")
}

// A job may go up from the prompt to write above it while the grid has the width
// that the shell knows.
func TestDrawingTopOnlyForOtherWidth(t *testing.T) {
	for _, pty := range []int{30, 40} {
		s, _ := newTest(30, 8)
		s.SetShell(ShellZsh)
		s.SetShellEditing(true)
		s.PtySized(30)
		feed(s, "one\r\njob 10%\r\n\r"+zshPrompt+"$ \x1b[?2004h")
		s.Resize(40, 8)
		s.PtySized(pty)
		feed(s, "\r\r"+zshPrompt+"$ ")
		feed(s, "\x1b7\x1b[A\rjob 20%\x1b8")
		want := []string{"one", "job 20%", "$"}
		if pty != 40 {
			want = []string{"one", "job 10%", "job 20%"} // it can be the shell, on the way to its cursor
		}
		if got := logicalLines(s); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("pty %d wide: %q, want %q", pty, got, want)
		}
	}
}

// Drags of a window's corner with a real shell in it, as the grid, the pty and the
// shell saw them: bash 5.2 and zsh 5.9 on Linux. At each check the shell was done,
// and everything is as it was before.
func TestRecordedDrags(t *testing.T) {
	files, err := filepath.Glob("testdata/drag-*.txt")
	if err != nil || len(files) == 0 {
		t.Fatal("no recordings: ", err)
	}
	for _, name := range files {
		t.Run(strings.TrimSuffix(filepath.Base(name), ".txt"), func(t *testing.T) {
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			s, _ := newTest(96, 24)
			s.SetScrollback(1000)
			s.PtySized(96)
			s.SetShell(ShellBash)
			if strings.Contains(name, "zsh") {
				s.SetShell(ShellZsh)
			}
			want := ""
			for i, l := range strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")), "\n") {
				what, rest, _ := strings.Cut(l, " ")
				var w, h int
				switch what {
				case "write":
					out, err := strconv.Unquote(rest)
					if err != nil {
						t.Fatalf("line %d: %v", i+1, err)
					}
					feed(s, out)
				case "edit":
					s.SetShellEditing(true)
					want = allText(s)
				case "resize", "pty":
					if _, err := fmt.Sscan(rest, &w, &h); err != nil {
						t.Fatalf("line %d: %v", i+1, err)
					}
					if what == "pty" {
						s.PtySized(w)
					} else {
						s.Resize(w, h)
					}
				case "check":
					if got := allText(s); got != want {
						t.Fatalf("line %d: got\n%s\nwant\n%s", i+1, got, want)
					}
				default:
					t.Fatalf("line %d: %q", i+1, l)
				}
				checkGrid(t, s)
			}
		})
	}
}

// modelShell draws like zsh or bash, for the size its pty has when it looks.
type modelShell struct {
	zsh           bool
	clears        bool   // bash from 5.3 on: see Screen.bashHomes
	prompt, input string // the prompt's rows end in \n
	size          [2]int // that it drew for last
	up            int    // the rows it then goes up over
}

func (m *modelShell) draw(w, h int) string {
	lines := strings.Split(m.prompt+m.input, "\n")
	if !m.zsh {
		lines = lines[len(lines)-1:]
	}
	up := m.up
	m.size, m.up = [2]int{w, h}, -1
	for _, l := range lines {
		m.up += max((len(l)+w-1)/w, 1)
	}
	text := strings.Join(lines, "\r\n")
	if last := lines[len(lines)-1]; len(last)%w == 0 {
		// To be on the next row it writes one cell more.
		m.up++
		text += " \r"
	}
	if m.zsh {
		return "\r\r" + strings.Repeat("\x1b[A", up) + zshPrompt + text
	}
	again := "\r\x1b[K" + strings.Repeat("\r\x1b[A\x1b[K", up) + "\r"
	if m.clears && m.up >= h {
		again += "\x1b[H\x1b[2J"
	}
	return again + text
}

// Random drags. The pty gets some of the sizes, the shell sees some of those, and
// what it draws comes at any time later. When the last has come the text is what
// it was, and what a job printed before is still there.
func TestOverlappingRedrawsSeeded(t *testing.T) {
	seeds := uint64(4000)
	if testing.Short() {
		seeds = 300
	}
	for seed := range seeds {
		r := rand.New(rand.NewPCG(seed, 784))
		m := &modelShell{zsh: seed%2 == 0, clears: seed%4 == 1, prompt: []string{"", "user@host ~/dir\n", "\n+ user@host\n", "#\n", "\n# abcdef\n"}[r.IntN(5)], input: "# " + strings.Repeat("abcdef ", r.IntN(12)) + "end"}
		const wide, high = 80, 24
		s, _ := newTest(wide, high)
		s.SetScrollback(2000)
		s.PtySized(wide)
		s.SetShell(zshIf(m.zsh))
		if !m.zsh {
			s.SetShell(ShellBash)
		}
		for i := range r.IntN(30) {
			feed(s, fmt.Sprintf("out%d.\r\n", i))
		}
		if p := strings.ReplaceAll(m.prompt, "\n", "\r\n"); m.zsh {
			feed(s, "\r"+zshPrompt+p+"# \x1b[K\x1b[?2004h"+m.input[2:])
		} else {
			feed(s, "\x1b[?2004h"+p+m.input)
		}
		m.draw(wide, high)
		s.SetShellEditing(true)
		want := allText(s)
		pty := [2]int{wide, high}
		var late []string
		log := fmt.Sprintf("seed %d, zsh %v, clears %v, prompt %q, input %q:", seed, m.zsh, m.clears, m.prompt, m.input)
		size := func(w, h int, tell bool) {
			s.Resize(w, h)
			log += fmt.Sprintf(" %dx%d", w, h)
			if tell {
				s.PtySized(w)
				pty = [2]int{w, h}
				log += " told"
			}
		}
		shell := func() {
			if pty != m.size {
				late = append(late, m.draw(pty[0], pty[1]))
				log += " draws"
			}
		}
		arrive := func(n int) {
			if n > 0 {
				feed(s, strings.Join(late[:n], ""))
				late = late[n:]
				log += fmt.Sprintf(" %d came", n)
			}
			checkGrid(t, s)
		}
		for range 1 + r.IntN(4) {
			for range 2 + r.IntN(8) {
				size(14+r.IntN(70), 1+r.IntN(high), r.IntN(2) == 0)
				if r.IntN(2) == 0 {
					shell()
				}
				arrive(r.IntN(len(late) + 1))
			}
			size(40+r.IntN(40), high, true)
			shell()
			arrive(len(late))
			size(wide, high, true)
			shell()
			arrive(len(late))
			if got := allText(s); got != want {
				t.Fatalf("%s\ngot\n%s\nwant\n%s", log, got, want)
			}
		}
	}
}

// The cursor can be above the drawing at the end of a Write. The rows above the
// drawing can't go then: it put the cursor above the screen.
func TestOverlappingRedrawsCursorAbove(t *testing.T) {
	line := "# " + strings.Repeat("abcdef ", 10)
	for _, home := range []string{"\x1b[H", "\x1b[2H", "\x1b[r"} {
		s, _ := newTest(80, 24)
		s.SetShell(ShellZsh)
		s.PtySized(80)
		feed(s, "one\r\ntwo\r\n\r"+zshPrompt+"# \x1b[K\x1b[?2004h"+line[2:])
		s.SetShellEditing(true)
		s.Resize(40, 24)
		s.PtySized(40)
		s.Resize(10, 24)
		redraw := "\r\r\x1b[A" + zshPrompt + line
		feed(s, redraw)
		feed(s, redraw+home)
		checkGrid(t, s)
		feed(s, "X")
		checkGrid(t, s)
		if got := allText(s); !strings.Contains(got, "wo\n") {
			t.Errorf("%q: output is gone: %q", home, got)
		}
	}
}

// Of a noted copy no more is read than the new drawing can show: a few bytes can
// begin a drawing, and the copies can be many and long.
func TestLineCopyReadsNoMoreThanDrawing(t *testing.T) {
	s, _ := newTest(40, 20)
	feed(s, strings.Repeat("y", 400)+"\r\nab\r\ncd\r\n")
	c := lineCopy{to: Pos{Line: 12}}
	for most, want := range map[int]int64{1: 12, 2: 11, 3: 11, 4: 10, 403: 10, 404: 0} {
		if got := s.copyTail(c, most, 100); got != want {
			t.Errorf("at most %d characters: from line %d, want %d", most, got, want)
		}
	}
	if b, _ := s.drawingText(0, 12, 1); len(b) != 40 {
		t.Errorf("%d characters read, want one row", len(b))
	}
}

// Rows of blanks in the line take no characters, and the copy of such a line is
// one all the same.
func TestOverlappingRedrawsBlankRows(t *testing.T) {
	line := "# ab" + strings.Repeat(" ", 60) + "xyz"
	for _, zsh := range []bool{false, true} {
		s, _ := newTest(96, 24)
		s.SetScrollback(1000)
		s.PtySized(96)
		redraw := "\r\x1b[K\r" + line
		if zsh {
			s.SetShell(ShellZsh)
			feed(s, "one\r\n\r"+zshPrompt+"# \x1b[K\x1b[?2004h"+line[2:])
			redraw = "\r\r" + zshPrompt + line
		} else {
			s.SetShell(ShellBash)
			feed(s, "one\r\n\x1b[?2004h"+line)
		}
		s.SetShellEditing(true)
		s.Resize(54, 20)
		s.PtySized(54)
		s.Resize(9, 20)
		feed(s, redraw)
		feed(s, redraw)
		checkGrid(t, s)
		if got := allText(s); strings.Count(got, "#") != 1 {
			t.Errorf("zsh %v: a copy is left: %q", zsh, got)
		}
	}
}

// bash 5.3 clears the screen on its own when the line is taller than the window it
// knows. The grid can be another by then and show output: that stays. Ctrl+L
// clears without going up over the line first, and erases it.
func TestBashClearsForOlderSize(t *testing.T) {
	const line = "# abcdef abcdef abcdef end"
	for _, ctrlL := range []bool{false, true} {
		s, _ := newTest(80, 24)
		s.SetScrollback(1000)
		s.PtySized(80)
		s.SetShell(ShellBash)
		feed(s, "one\r\ntwo\r\n\x1b[?2004hu@h\r\n"+line)
		s.SetShellEditing(true)
		want := allText(s)
		s.Resize(70, 24)
		s.PtySized(70)
		s.Resize(22, 1)
		s.PtySized(22)
		s.Resize(80, 24)
		s.PtySized(80)
		clear := "\x1b[H\x1b[2J"
		if ctrlL {
			feed(s, "\r\x1b[K\r"+line)
			feed(s, clear+"u@h\r\n"+line)
			feed(s, strings.Repeat("x", keyEcho))
			if got := allText(s); strings.Contains(got, "one") {
				t.Errorf("Ctrl+L: the output is still there: %q", got)
			}
			continue
		}
		feed(s, "\r\x1b[K\r"+line+"\r\x1b[K\r"+clear+line)
		checkGrid(t, s)
		feed(s, "\r\x1b[K\r\x1b[A\x1b[K\r"+line)
		checkGrid(t, s)
		if got := allText(s); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// The first row of the prompt can have the text that its last row starts with. bash
// draws only the last one again, so the first is no copy of it and stays.
func TestPromptRowIsNoCopy(t *testing.T) {
	const last = "\x1b[32muser@host\x1b[0m ~/some/long/directory/name/for/wrapping (git-branch-name) $ "
	for _, first := range []string{"user@host ~", "user@host", "<user@host>\r\r\nuser@host ~/some"} {
		for _, marked := range []bool{false, true} {
			s, _ := newTest(60, 14)
			s.PtySized(60)
			s.SetShell(ShellBash)
			a, b := "", ""
			if marked {
				a, b = "\x1b]133;A;redraw=0\x07", "\x1b]133;B\x07"
			}
			feed(s, "one\r\n"+a+"\x1b[?2004h"+first+"\r\r\n"+last+b+"ls -d /")
			s.SetShellEditing(true)
			want := allText(s)
			for range 2 {
				s.Resize(127, 30)
				s.PtySized(127)
				feed(s, "\r\x1b[K\r\x1b[A\x1b[K\r"+last+b+"ls -d /")
				checkGrid(t, s)
				if got := allText(s); got != want {
					t.Errorf("%q, marked %v, wider: got\n%s\nwant\n%s", first, marked, got, want)
				}
				s.Resize(60, 14)
				s.PtySized(60)
				feed(s, "\r\x1b[K\r"+last+b+"ls -d /")
				checkGrid(t, s)
				if got := allText(s); got != want {
					t.Errorf("%q, marked %v, narrower: got\n%s\nwant\n%s", first, marked, got, want)
				}
			}
		}
	}
}
