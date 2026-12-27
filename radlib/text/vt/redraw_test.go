package vt

import (
	"bufio"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// logicalLines is the history and the screen: one string for each logical
// line, without the blanks at its end, and without the blank lines at
// the end.
func logicalLines(s *Screen) []string {
	var out []string
	var l strings.Builder
	for n := s.FirstLine(); n <= s.LastLine(); n++ {
		row := s.AbsLine(n)
		for _, c := range row {
			if c.Width != 0 {
				l.WriteString(s.CellText(c))
			}
		}
		if wrappedLine(row) && n < s.LastLine() {
			continue
		}
		out = append(out, strings.TrimRight(l.String(), " "))
		l.Reset()
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// replayConsole feeds the screen what a Windows pseudo console wrote
// for the section name of testdata/conpty-resize.txt (recorded on
// Windows 11 build 26300), giving each new size as a front end does:
// with ResizeAtRedraw, the screen taking it where the repaint starts.
func replayConsole(t *testing.T, name string) *Screen {
	t.Helper()
	f, err := os.Open("testdata/conpty-resize.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s := NewScreen(100, 30, &Options{Scrollback: 1000})
	s.SetRepaintsOnResize(true)
	in := false
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "# "):
			in = l == "# "+name
		case !in:
		case strings.HasPrefix(l, "size "):
			var c, r int
			fmt.Sscanf(l, "size %d %d", &c, &r)
			if s.ResizePending() {
				t.Fatalf("the size before %dx%d was never taken", c, r)
			}
			s.ResizeAtRedraw(c, r)
		case strings.HasPrefix(l, "read "):
			b, err := strconv.Unquote(l[len("read "):])
			if err != nil {
				t.Fatal(err)
			}
			s.Write([]byte(b))
		}
	}
	if s.ResizePending() {
		t.Fatal("the last size was never taken")
	}
	return s
}

// PowerShell with forty lines printed and a long line typed, resized to
// 40x10, 100x30, 20x3 and 100x30: the console paints its screen again
// each time, and every line it printed is still there once and in
// order, in the history or on the screen (#105).
func TestRepaintingConsoleKeepsOutputOnce(t *testing.T) {
	s := replayConsole(t, "powershell.exe")
	got := logicalLines(s)
	n := 1
	for _, l := range got {
		if strings.HasPrefix(l, "output line ") {
			if l != fmt.Sprint("output line ", n) {
				t.Fatalf("got %q where line %d belongs:\n%s", l, n, strings.Join(got, "\n"))
			}
			n++
		}
	}
	if n != 41 {
		t.Fatalf("%d of 40 output lines:\n%s", n-1, strings.Join(got, "\n"))
	}
	if all := strings.Join(got, "\n"); strings.Count(all, "abcdefghix") != 1 {
		t.Fatalf("the typed line is there %d times:\n%s", strings.Count(all, "abcdefghix"), all)
	}
}

// A shell that answers late: the screen keeps its size while the shell
// still writes for the old one, goes up and erases, and takes the new
// size as the first character for it is printed.
func TestResizeAtRedrawWaitsForTheShell(t *testing.T) {
	s := NewScreen(20, 6, &Options{Scrollback: 100})
	s.SetShellEditing(true)
	s.Write([]byte("one\r\ntwo\r\n$ echo a long command that wraps"))
	s.ResizeAtRedraw(10, 6)
	// Still drawing for 20 columns: a character typed, then the redraw's
	// way up and its erase.
	s.Write([]byte("!"))
	s.Write([]byte("\r\x1b[K\x1b[A\x1b[K\r"))
	if c, _ := s.Size(); c != 20 || !s.ResizePending() || s.TakeResized() {
		t.Fatalf("resized before the redraw: %d columns, pending %v", c, s.ResizePending())
	}
	s.Write([]byte("$ echo a long command that wraps!"))
	if c, _ := s.Size(); c != 10 || s.ResizePending() || !s.TakeResized() {
		t.Fatalf("not resized at the redraw: %d columns, pending %v", c, s.ResizePending())
	}
	want := []string{"one", "two", "$ echo a long command that wraps!"}
	if got := logicalLines(s); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A command line taller than the screen: each redraw starts at the top
// row and scrolls the line's first rows into the history again. The
// rows the last redraw left there are dropped, so the line is there
// once.
func TestResizeAtRedrawDropsWhatTheShellCannotReach(t *testing.T) {
	s := NewScreen(10, 3, &Options{Scrollback: 100})
	s.SetShellEditing(true)
	line := "$ " + strings.Repeat("0123456789", 4) + "end" // five rows of ten
	// bash turns bracketed paste on before each prompt it draws.
	s.Write([]byte("one\r\ntwo\r\n\x1b[?2004h" + line))
	for _, cols := range []int{10, 9, 10} {
		s.ResizeAtRedraw(cols, 2)
		// bash: up to the top of what it drew, erasing each row.
		s.Write([]byte("\r\x1b[K\x1b[A\x1b[K\x1b[A\x1b[K\x1b[A\x1b[K\x1b[A\x1b[K\r" + line))
		want := []string{"one", "two", line}
		if got := logicalLines(s); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("at %d columns: got %q, want %q", cols, got, want)
		}
	}
}

// CancelResize forgets the size, and a redraw then changes nothing.
func TestResizeAtRedrawCancelled(t *testing.T) {
	s := NewScreen(20, 4, nil)
	s.SetShellEditing(true)
	s.Write([]byte("$ ls"))
	s.ResizeAtRedraw(10, 4)
	s.CancelResize()
	s.Write([]byte("\r\x1b[K$ ls"))
	if c, _ := s.Size(); c != 20 || s.ResizePending() || s.TakeResized() {
		t.Fatalf("%d columns, pending %v", c, s.ResizePending())
	}
}

// A full-screen program that starts while a size waits has read that
// size from the pty: the screen takes it at the switch.
func TestResizeAtRedrawTakenAtScreenSwitch(t *testing.T) {
	s := NewScreen(20, 5, &Options{Scrollback: 100})
	s.SetShellEditing(true)
	s.Write([]byte("one\r\n$ vi"))
	s.ResizeAtRedraw(30, 8)
	s.Write([]byte("\r\n\x1b[?1049h\x1b[H"))
	if c, r := s.Size(); c != 30 || r != 8 || s.ResizePending() || !s.TakeResized() {
		t.Fatalf("%d by %d, pending %v", c, r, s.ResizePending())
	}
	s.Write([]byte("\x1b[8;1Hlast row"))
	var got []rune
	for _, c := range s.AbsLine(s.LastLine())[:8] {
		got = append(got, c.Rune)
	}
	if string(got) != "last row" {
		t.Errorf("the last row is %q", string(got))
	}
}

// Where the shell started to draw is not trusted once something else
// may have printed below it: output of a background job that scrolled
// into the history is not dropped with the prompt. Only the rows the
// shell itself could not reach are.
func TestResizeAtRedrawKeepsWhatIsNotThePrompts(t *testing.T) {
	s := NewScreen(20, 2, &Options{Scrollback: 100})
	s.SetShellEditing(true)
	s.SetShell(ShellZsh)
	s.Write([]byte("one\r\n\r\x1b[J% \x1b[?2004h"))
	// A job prints under the prompt, and zsh draws its prompt again
	// below that.
	s.Write([]byte("\r\nbg1\r\nbg2\r\nbg3\r\n\r\x1b[J% "))
	s.ResizeAtRedraw(20, 6)
	s.Write([]byte("\r\r\x1b[J% "))
	want := []string{"one", "%", "bg1", "bg2", "bg3", "%"}
	if got := logicalLines(s); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Rows between where the shell was seen to start and what it counts
// are held back while its new drawing may still show them. A prompt of
// three rows in a window of one: zsh counts two rows up, and three are
// in the history when the window was narrower before.
func TestResizeAtRedrawHeldRows(t *testing.T) {
	prompt := "\r\ntop of the prompt\r\n> "
	for _, c := range []struct {
		name, between string
		want          []string
	}{
		// The drawing shows the rows again: copies, gone.
		{"copies", "", []string{"one", "", "top of the prompt", ">"}},
		// Output came in between, and zsh drew its prompt again under
		// it: the output stays, and with it the first prompt, which
		// cannot be told from it. The two rows zsh counts go.
		{"output", "\r\x1b[Kjob says hello\r\n" + prompt, []string{"one", "", "top of the prompt", "job says hello", "", "top of the prompt", "", "top of the prompt", ">"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := NewScreen(10, 1, &Options{Scrollback: 100})
			s.SetShellEditing(true)
			s.SetShell(ShellZsh)
			s.Write([]byte("one\r\n\r\x1b[J" + prompt + "\x1b[?2004h"))
			s.Write([]byte(c.between))
			s.ResizeAtRedraw(40, 10)
			s.Write([]byte("\r\r\x1b[A\x1b[A\x1b[J" + prompt))
			s.SettleRedraw()
			if got := logicalLines(s); strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// Output that comes in the same Write call as the shell's redraw is
// still not the shell's: the line breaks it brings are more than the
// drawing has. Its rows that scrolled into the history stay when the
// shell draws again.
func TestResizeAtRedrawKeepsOutputAfterTheRedraw(t *testing.T) {
	s := NewScreen(10, 2, &Options{Scrollback: 100})
	s.SetShellEditing(true)
	line := "$ " + strings.Repeat("0123456789", 4) + "end" // five rows of ten
	redraw := "\r\x1b[K\x1b[A\x1b[K\x1b[A\x1b[K\x1b[A\x1b[K\x1b[A\x1b[K\r" + line
	s.Write([]byte("one\r\n\x1b[?2004h" + line))
	s.ResizeAtRedraw(10, 3)
	s.Write([]byte(redraw + "\r\nout1\r\nout2\r\nout3\r\nout4\r\n"))
	s.ResizeAtRedraw(10, 2)
	s.Write([]byte(redraw))
	s.SettleRedraw()
	got := strings.Join(logicalLines(s), "\n")
	for _, w := range []string{"one", "out1", "out2"} {
		if !strings.Contains(got, w+"\n") {
			t.Errorf("%q is gone:\n%s", w, got)
		}
	}
}

// bash 5.3 clears the whole screen from its top-left corner before it
// draws a line that will be taller than the window (recorded from
// 5.3.15, 60x20 to 24x3). The grid still has the old size then, with
// output above the line, and loses none of it.
func TestResizeAtRedrawBash53Clears(t *testing.T) {
	s := NewScreen(60, 20, &Options{Scrollback: 100})
	s.SetShellEditing(true)
	line := "$ echo " + strings.Repeat("word ", 20)
	s.Write([]byte("1\r\n2\r\n3\r\n\x1b[?2004h" + line))
	s.ResizeAtRedraw(24, 3)
	s.Write([]byte("\r\x1b[K\r\x1b[A\x1b[K\r\x1b[H\x1b[2J" + line))
	if !s.TakeResized() {
		t.Fatal("the size was not taken at the clear")
	}
	want := []string{"1", "2", "3", strings.TrimRight(line, " ")}
	if got := logicalLines(s); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// And again, now with the top of the line in the history.
	s.ResizeAtRedraw(21, 3)
	s.Write([]byte("\r\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r\x1b[H\x1b[2J" + line))
	if got := logicalLines(s); !slices.Equal(got, want) {
		t.Errorf("second: got %q, want %q", got, want)
	}
}

// A shell at its prompt clears the screen with no size waiting because
// the line has become taller than the window, as bash 5.3 does: the
// output above the prompt goes into the history, the prompt's own rows
// do not, and the line leaves no copy of its top each time it is drawn.
func TestPromptClearKeepsOutput(t *testing.T) {
	s := NewScreen(20, 4, &Options{Scrollback: 100})
	s.Write([]byte("1\r\n2\r\n\x1b[?2004h$ echo hi"))
	line := "$ echo"
	for i := range 30 {
		line += fmt.Sprintf(" w%03d", i)
	}
	line += " "
	for range 3 {
		s.Write([]byte("\r\x1b[H\x1b[2J" + line))
	}
	if got, want := logicalLines(s), []string{"1", "2", strings.TrimRight(line, " ")}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// A job's output that came without a line break and wrapped into
	// the history looks like the top of a tall line. It is not what the
	// shell draws again, and stays.
	s.Write([]byte("\r\x1b[H\x1b[2J$ "))
	job := strings.Repeat("job0123456789 ", 12)
	s.Write([]byte(job))
	s.Write([]byte("\r\x1b[H\x1b[2J$ echo"))
	if got := strings.Join(logicalLines(s), "\n"); !strings.Contains(got, "job0123456789 job") || !strings.HasPrefix(got, "1\n2\n") {
		t.Errorf("output without a line break is gone: %q", got)
	}
	// The same job printing the same characters again after a clear
	// does not make its first output a copy: the shell's drawing came
	// with the clear, and was not that.
	zeros := strings.Repeat("0", 150)
	s.Write([]byte("\r\x1b[H\x1b[2J$ "))
	s.Write([]byte(zeros))
	s.Write([]byte("\r\x1b[H\x1b[2J$ "))
	s.Write([]byte(zeros))
	if got := strings.Count(strings.Join(logicalLines(s), ""), "0"); got < 150+150-4*20 {
		t.Errorf("%d zeros are left of 300, less the cleared screen of 80", got)
	}
	// Not even when as many of them come in the clear's own Write: rows
	// that read the same over and over are never taken for a copy.
	s.Write([]byte("\r\x1b[H\x1b[2J$ " + zeros))
	s.Write([]byte("\r\x1b[H\x1b[2J$ " + zeros))
	if got := strings.Count(strings.Join(logicalLines(s), ""), "0"); got < 300 {
		t.Errorf("%d zeros are left after two more rounds", got)
	}
	// bash clears twice for Ctrl+L, and may draw more than once in one
	// Write: one copy of a tall line's top at most, not one each time.
	s.Write([]byte("\x1b[H\x1b[2J\x1b[H\x1b[2J" + line))
	before := strings.Count(strings.Join(logicalLines(s), " "), "$ echo w000")
	for range 5 {
		s.Write([]byte("\x1b[H\x1b[2J\x1b[H\x1b[2J" + line + "\x1b[H\x1b[2J" + line))
	}
	if got := strings.Count(strings.Join(logicalLines(s), " "), "$ echo w000"); got > before {
		t.Errorf("%d drawings of the line are in the text, were %d", got, before)
	}
	// A program that is not at a prompt clears as it says.
	s.Write([]byte("\x1b[?2004l\r\nrun\r\n\x1b[H\x1b[2Jtop"))
	if got := strings.Join(logicalLines(s), "\n"); strings.Contains(got, "run") {
		t.Errorf("a program's clear kept its screen: %q", got)
	}
}

// Ctrl+L at the prompt erases the output above it: none of it is to be
// found in the history, now or later (#254). A clear that bash 5.3 sends
// because of a line taller than the window is not the user's, and keeps it.
func TestPromptClearErases(t *testing.T) {
	const clear = "\x1b[H\x1b[2J"
	gone := func(t *testing.T, s *Screen, after string) {
		t.Helper()
		if got := strings.Join(logicalLines(s), "\n"); strings.Contains(got, "secret") {
			t.Errorf("%s: %q", after, got)
		}
	}
	tall := "$ echo " + strings.Repeat("0123456789 ", 40)
	for _, prompt := range []string{"$ ", "user@host ~\r\n$ ", "\x1b]133;A\a$ \x1b]133;B\a", "\x1b]133;A;redraw=0\a$ \x1b]133;B\a"} {
		s := NewScreen(40, 6, &Options{Scrollback: 100})
		s.SetClearKeeps(false)
		s.Write([]byte("secret 1\r\nsecret 2\r\n\x1b[?2004h" + prompt))
		s.Write([]byte(clear + prompt))
		if s.HistoryLen() != 0 {
			t.Errorf("prompt %q: %d lines in the history", prompt, s.HistoryLen())
		}
		gone(t, s, "Ctrl+L")
		// Nothing brings them back.
		s.Write([]byte(tall))
		s.Resize(20, 4)
		s.Write([]byte("\x1b[?2004l\r\n" + strings.Repeat("out\r\n", 20)))
		gone(t, s, "later")
	}

	// The clear and the drawing in Writes of their own, or a piece that
	// could be followed by another and is not.
	for name, pieces := range map[string][]string{
		"split":       {clear, "$ "},
		"full piece":  {clear + strings.Repeat("\x1b[m", 337) + "\x1b[0m$ ", "l", "s", " "},
		"enter":       {clear + strings.Repeat("\x1b[m", 337) + "\x1b[0m$ ", "\x1b[?2004l\r\n" + strings.Repeat("out\r\n", 20)},
		"clear all":   {clear + "\x1b[3J$ "},
		"command":     {clear + "$ ls\x1b]133;C\a\r\n" + strings.Repeat("out\r\n", 20)},
		"job":         {clear + "$ \r\n" + strings.Repeat("out\r\n", 20)},
		"line killed": {clear + "$ \x1b[K", "l", "s", "x", strings.Repeat("long ", 100)},
		"typing":      {clear + "$ abcdefghijkl", "m", "n", "o", strings.Repeat("long ", 100)},
		"twice":       {clear + clear + "$ "},
	} {
		s := NewScreen(40, 6, &Options{Scrollback: 100})
		s.Write([]byte("secret 1\r\nsecret 2\r\n\x1b[?2004h$ "))
		if name == "line killed" {
			s.Write([]byte("echo a long line that was typed"))
		}
		if n := len(pieces[0]); strings.Contains(pieces[0], "[m") && n%stdioBuf != 0 {
			t.Fatalf("%s: a piece of %d bytes", name, n)
		}
		for _, p := range pieces {
			s.Write([]byte(p))
		}
		gone(t, s, name)
		if len(s.cleared.rows) != 0 {
			t.Errorf("%s: the rows are still held", name)
		}
	}

	// The pty's height is that of the size a redraw took.
	s := NewScreen(20, 5, &Options{Scrollback: 100})
	s.SetShellEditing(true)
	s.PtySized(20)
	s.Write([]byte("\x1b[?2004h$ "))
	s.ResizeAtRedraw(20, 20)
	s.Write([]byte("\r\x1b[K$ \x1b[?2004l\r\nsecret\r\n\x1b[?2004h$ " + strings.Repeat("0123456789", 15)))
	s.Write([]byte(clear + "$ " + strings.Repeat("0123456789", 15)))
	gone(t, s, "after ResizeAtRedraw")

	// The bash 5.3 kind, whole and in pieces, with a prompt mark and the
	// last command's output on the rows.
	for _, cut := range []int{0, 1024, 1023} {
		s := NewScreen(100, 20, &Options{Scrollback: 100})
		s.Write([]byte("\x1b]133;A\a$ \x1b]133;B\acmd\r\n\x1b]133;C\aout 1\r\nout 2\r\n\x1b]133;D;3\a\x1b[?2004h\x1b]133;A\a$ "))
		s.TakeScrolled()
		b := []byte(clear + "\x1b]133;A\a$ echo " + strings.Repeat("0123456789 ", 250))
		if cut > 0 {
			s.Write(b[:cut])
			b = b[cut:]
		}
		s.Write(b)
		got := logicalLines(s)
		if len(got) != 4 || !slices.Equal(got[:3], []string{"$ cmd", "out 1", "out 2"}) {
			t.Fatalf("pieces of %d: %q", cut, got)
		}
		if n := s.TakeScrolled(); n != s.HistoryLen() {
			t.Errorf("pieces of %d: %d lines scrolled, %d in the history", cut, n, s.HistoryLen())
		}
		m := s.PromptMarks(0, s.LastLine())
		if len(m) != 2 || m[0].Line != 0 || m[0].Exit != 3 || m[1].Line != 3 {
			t.Errorf("pieces of %d: marks %+v", cut, m)
		}
		if a, z, ok := s.LastOutput(); !ok || s.Text(a, z) != "out 1\nout 2" {
			t.Errorf("pieces of %d: last output %q", cut, s.Text(a, z))
		}
	}
}

// What a clear at the prompt took off the screen comes back as it was,
// however the drawing that shows it was not the user's clear arrives.
func TestPromptClearPutsBack(t *testing.T) {
	const clear = "\x1b[H\x1b[2J"
	var paste strings.Builder
	for i := range 700 {
		fmt.Fprintf(&paste, "w%03d ", i)
	}
	tall := clear + "$ x" + paste.String()

	// Any size of read, also with something in front of the clear.
	for _, cut := range []int{9, 13, 40, 700, 1000, 1500, 4095} {
		s := NewScreen(60, 30, &Options{Scrollback: 1000})
		s.Write([]byte("out 1\r\nout 2\r\n\x1b[?2004h$ "))
		b := []byte("x" + tall)
		for len(b) > cut {
			s.Write(b[:cut])
			if b = b[cut:]; cut < keyEcho {
				cut = 700 // only the first read is short, as over ssh
			}
		}
		s.Write(b)
		if got := logicalLines(s); len(got) != 3 || got[0] != "out 1" || got[1] != "out 2" {
			t.Errorf("reads of %d: %.80q", cut, got)
		}
	}

	// The grid is taller than the window the shell knows and fills.
	s := NewScreen(60, 8, &Options{Scrollback: 1000})
	s.PtySized(60)
	s.Write([]byte("out 1\r\nout 2\r\n\x1b[?2004h$ "))
	s.Resize(60, 30)
	s.Write([]byte(tall[:600]))
	if got := logicalLines(s); len(got) != 3 || got[0] != "out 1" {
		t.Errorf("a grid taller than the pty: %.80q", got)
	}

	// The rows, the marks, images and positions on them, and a line that
	// goes on from the history in them.
	setup := func() *Screen {
		s, _ := newGfxScreen(20, 6)
		s.SetScrollback(1000)
		s.Write([]byte("\x1b]133;A\a$ \x1b]133;B\aone\r\n\x1b]133;C\a" + strings.Repeat("0123456789", 5) +
			"\r\n\x1b[41mred\x1b[K\x1b[m\r\n\x1b_Ga=T,f=24,s=1,v=1,c=2,r=1,C=1;AAAA\x1b\\\x1b_Ga=T,i=9,q=2,f=24,s=1,v=1,c=2,r=1,C=1;AAAA\x1b\\pic" +
			"\x1b_Ga=T,i=8,q=2,f=24,s=1,v=1,p=1,P=9,H=5;AAAA\x1b\\\x1b_Ga=p,i=9,p=2,q=2,P=8,Q=1,V=-1\x1b\\\r\n12345678901234567890x\r\x1b[K\r\n" +
			"\x1b]133;D;1\a\x1b]133;A\a\x1b[?2004h$ "))
		return s
	}
	s, want := setup(), setup()
	if s.hist.total == 0 || !s.lineWrapped(s.hist.total-1) {
		t.Fatal("no line goes on from the history")
	}
	n := s.primary.lines
	var rows [][]Cell
	for i := range s.hist.n {
		rows = append(rows, s.hist.at(i))
	}
	rows = append(rows, copyLines(n[:s.cur.y])...)
	s.Write([]byte(strings.Replace(tall, "$ x", "\x1b]133;A\a$ x", 1)))
	for i, l := range rows {
		if !slices.Equal(s.AbsLine(int64(i)), l) {
			t.Errorf("row %d is %v, was %v", i, s.AbsLine(int64(i)), l)
		}
	}
	if got, want := fmt.Sprint(s.PromptMarks(0, 1000)), fmt.Sprint(want.PromptMarks(0, 1000)); got != want {
		t.Errorf("prompts %s, were %s", got, want)
	}
	a, z, ok := s.OutputAt(0)
	a2, z2, ok2 := want.OutputAt(0)
	if ok != ok2 || a != a2 || z != z2 {
		t.Errorf("output of the first prompt %v to %v, %v; was %v to %v, %v", a, z, ok, a2, z2, ok2)
	}
	if g := s.gfx.relative; len(g) != 2 || g[0].root() != s.gfx.placements[1] || g[1].parent != g[0] {
		t.Errorf("%d images relative to another, want 2", len(g))
	}
	checkRelative(t, s)
	if g, w := s.gfx.placements, want.gfx.placements; len(g) != 2 || g[0].line != w[0].line || g[1].line != w[1].line || s.gfx.bytes != want.gfx.bytes {
		t.Errorf("%d images, %d bytes, want 2 and %d", len(g), s.gfx.bytes, want.gfx.bytes)
	}
}

// bash 5.3 typing: at each key a clear and all of a line taller than
// the window again, in pieces of the shell's output buffer when a fast
// reader takes them one by one. No copy of the line's top stays.
func TestPromptClearSplitDrawing(t *testing.T) {
	for _, cut := range []int{0, 1024, 2048, 4096} {
		s := NewScreen(111, 14, &Options{Scrollback: 1000})
		s.Write([]byte("out1\r\nout2\r\n\x1b[?2004h"))
		var line strings.Builder
		line.WriteString("rad$ echo")
		for i := range 215 {
			fmt.Fprintf(&line, " word%02d", i)
		}
		s.Write([]byte(line.String())) // typed: it scrolls its top away
		for i := range 40 {
			fmt.Fprintf(&line, "%c", 'a'+i%26)
			b := []byte("\x1b[H\x1b[2J" + line.String())
			for cut > 0 && len(b) > cut {
				s.Write(b[:cut])
				b = b[cut:]
			}
			s.Write(b)
		}
		got := strings.Join(logicalLines(s), "\n")
		if n := strings.Count(got, "word00 "); n != 1 {
			t.Errorf("pieces of %d: the line's top is there %d times", cut, n)
		}
		if !strings.HasPrefix(got, "out1\nout2\n") {
			t.Errorf("pieces of %d: the output is gone: %.40q", cut, got)
		}
	}
}

// A burst left open is over when more rows have scrolled away than the
// old drawing had in the history: blank output without a line break
// after it is not looked through again at every Write.
func TestPromptClearBurstEnds(t *testing.T) {
	s := NewScreen(80, 24, &Options{Scrollback: 100000})
	line := "$ echo " + strings.Repeat("word ", 500)
	s.Write([]byte("\x1b[?2004h" + line))
	b := []byte("\x1b[H\x1b[2J" + line)
	s.Write(b[:1024])
	if !s.prompt.copyBurst {
		t.Fatal("the burst is not open after a full piece")
	}
	blank := []byte(strings.Repeat(" ", 4096))
	for range 40 {
		s.Write(blank)
	}
	if s.prompt.copyBurst || s.prompt.copyTo != 0 {
		t.Error("the burst is still open after 2000 blank rows")
	}
}

func TestRepeats(t *testing.T) {
	typed := "$ echo"
	for i := range 120 {
		typed += fmt.Sprintf(" word%02d", i)
	}
	for _, c := range []struct {
		name, text string
		want       bool
	}{
		{"numbered words", typed, false},
		{"a short line", "$ echo hi", false},
		{"dots", "$ " + strings.Repeat(".", 400), true},
		{"dots after a long prompt", strings.Repeat("p", 50) + "$ " + strings.Repeat(".", 400), true},
		{"a short pattern", "$ " + strings.Repeat("ab", 10), true},
		{"a repeated line", "$ " + strings.Repeat("Downloading package 12 of 40 ", 30), true},
		{"a repeated line with a counter", "$ " + strings.Repeat("progress: 100% of the file  ", 9) + strings.Repeat("progress: 101% of the file  ", 9), true},
		{"the same word typed again and again", "$ echo " + strings.Repeat("word ", 60), true},
		{"numbered paths", "$ ls " + func() (l string) {
			for i := range 60 {
				l += fmt.Sprintf("/home/user/projects/photos/2026/december/img_%04d.jpeg ", i)
			}
			return l
		}(), false},
		{"long numbered paths", "$ ls " + func() (l string) {
			for i := range 30 {
				l += fmt.Sprintf("/srv/data/archive/backups/weekly/%s/snapshot-%05d.tar.zst ", strings.Repeat("x", 90), i)
			}
			return l
		}(), false},
		{"prose", "$ git commit -m 'the quick brown fox jumps over the lazy dog and then " +
			"runs back home before the rain starts falling on the old tin roof again'", false},
	} {
		if got := repeats([]rune(c.text)); got != c.want {
			t.Errorf("%s: repeats = %v, want %v", c.name, got, c.want)
		}
	}
}

// bash 5.3 with a prompt of two rows: it ends the first one with a line
// break, as a job does that prints beside the line. The output above, and
// the job's, stay when bash clears for a line taller than the window. It
// draws the prompt's first row only after Ctrl+L, which erases as ever.
func TestPromptClearTwoRowPrompt(t *testing.T) {
	const clear = "\x1b[H\x1b[2J"
	line := "$ echo"
	for i := range 60 {
		line += fmt.Sprintf(" w%03d", i)
	}
	for _, c := range []struct {
		name, prompt, job string
		want              []string
	}{
		{"two rows", "dir\r\r\n$ ", "", []string{"out 1", "out 2", "dir", line}},
		{"mark", "\x1b]133;A\adir\r\r\n$ ", "", []string{"out 1", "out 2", "dir", line}},
		{"mark redraw=0", "\x1b]133;A;redraw=0\adir\r\r\n$ ", "", []string{"out 1", "out 2", "dir", line}},
		{"mark redraw=0, one row", "\x1b]133;A;redraw=0\a$ ", "", []string{"out 1", "out 2", line}},
		{"job", "$ ", "job 1\r\njob 2\r\n", []string{"out 1", "out 2", "$ job 1", "job 2", line}},
	} {
		s := NewScreen(40, 6, &Options{Scrollback: 100})
		s.Write([]byte("out 1\r\nout 2\r\n\x1b[?2004h" + c.prompt + c.job))
		for range 3 {
			s.Write([]byte(clear + line))
			if got := logicalLines(s); !slices.Equal(got, c.want) {
				t.Errorf("%s: got %q, want %q", c.name, got, c.want)
			}
		}

		s = NewScreen(40, 6, &Options{Scrollback: 100})
		s.Write([]byte("out 1\r\nout 2\r\n\x1b[?2004h" + c.prompt + c.job))
		s.Write([]byte(clear + c.prompt + "ls"))
		if got := strings.Join(logicalLines(s), "\n"); strings.Contains(got, "out") || strings.Contains(got, "job") {
			t.Errorf("%s: Ctrl+L left %q", c.name, got)
		}
		// Nor does a line that is recalled then, and fills the window,
		// bring any of it back.
		for _, next := range []string{line, "for i in a; do\r\n\recho 1\r\n\recho 2\r\n\recho 3\r\n\recho 4\r\n\rdone"} {
			s = NewScreen(40, 6, &Options{Scrollback: 100})
			s.Write([]byte("out 1\r\nout 2\r\n\x1b[?2004h" + c.prompt))
			s.Write([]byte("job 1\r\njob 2\r\n"))
			s.Write([]byte(clear + c.prompt))
			s.Write([]byte(next))
			if got := strings.Join(logicalLines(s), "\n"); strings.Contains(got, "out") || strings.Contains(got, "job") {
				t.Errorf("%s: Ctrl+L and a recalled line left %q", c.name, got)
			}
		}
	}
}

// With a prompt marked redraw=0 bash 5.3 goes on after its clear: each size
// it clears for, and each it does not, leaves the output whole.
func TestPromptClearThenResize(t *testing.T) {
	const clear = "\x1b[H\x1b[2J"
	line := "$ echo one two three four five six seven eight nine ten eleven twelve"
	s := NewScreen(80, 6, &Options{Scrollback: 100})
	s.PtySized(80)
	s.SetShellEditing(true)
	s.Write([]byte("out 1\r\nout 2\r\n\x1b[?2004h\x1b]133;A;redraw=0\adir\r\r\n" + line))
	for i := range 3 {
		s.Resize(10, 6)
		s.PtySized(10)
		s.Write([]byte("\r\x1b[K\r" + clear + line))
		s.Resize(80, 6)
		s.PtySized(80)
		s.Write([]byte("\r\x1b[K" + strings.Repeat("\r\x1b[A\x1b[K", 5) + "\r" + line))
		got := logicalLines(s)
		if len(got) < 4 || !slices.Equal(got[:3], []string{"out 1", "out 2", "dir"}) || got[len(got)-1] != line {
			t.Errorf("round %d: got %q", i, got)
		}
	}
}

// The window is made smaller and larger again before bash 5.3 has answered.
// It clears for the small one, which its line does not fit in, and the grid
// is large again, so the line does not fill it. bash has erased its old
// line first, though, which it does not for Ctrl+L (recorded from 5.3.15).
func TestPromptClearLateForASize(t *testing.T) {
	const clear = "\x1b[H\x1b[2J"
	for _, prompt := range []string{"$ ", "dir\r\r\n$ "} {
		start := func() *Screen {
			s := NewScreen(60, 20, &Options{Scrollback: 100})
			s.SetShellEditing(true)
			s.PtySized(60)
			s.Write([]byte("out 1\r\nout 2\r\n\x1b[?2004h" + prompt + strings.Repeat("0123456789", 28)))
			for _, cols := range []int{40, 60} {
				s.Resize(cols, 6+(cols-40)*14/20)
				s.PtySized(cols)
			}
			return s
		}
		line := "$ " + strings.Repeat("0123456789", 28)
		s := start()
		s.Write([]byte(strings.Repeat("\r\x1b[K\r\x1b[A\x1b[K", 4) + "\r" + clear + line))
		s.Write([]byte(strings.Repeat("\r\x1b[K\r\x1b[A\x1b[K", 4) + "\r" + line))
		got := logicalLines(s)
		if len(got) < 3 || !slices.Equal(got[:2], []string{"out 1", "out 2"}) || got[len(got)-1] != line {
			t.Errorf("prompt %q: got %q", prompt, got)
		}
		// Ctrl+L when bash has not answered the sizes at all.
		s = start()
		s.Write([]byte(clear + prompt + "ls"))
		if got := strings.Join(logicalLines(s), "\n"); strings.Contains(got, "out") {
			t.Errorf("prompt %q: Ctrl+L left %q", prompt, got)
		}
	}
}

// zsh draws a second time for one size (TRAPWINCH with reset-prompt), and
// goes up by more rows than there are of its prompt now: the output above
// stays. So does a job's output on the prompt's row that is taller than the
// window; zsh's own old drawing there goes.
func TestResizeAtRedrawDrawnTwice(t *testing.T) {
	start := func(cols, rows int, line string) *Screen {
		s := NewScreen(cols, rows, &Options{Scrollback: 100})
		s.SetShellEditing(true)
		s.SetShell(ShellZsh)
		s.Write([]byte("one\r\ntwo\r\n\r\x1b[J% \x1b[?2004h" + line))
		return s
	}
	check := func(s *Screen, what string, want ...string) {
		t.Helper()
		if got := logicalLines(s); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", what, got, want)
		}
	}
	line := strings.Repeat("0123456789", 4)
	s := start(20, 8, line)
	s.ResizeAtRedraw(60, 8)
	s.Write([]byte("\r\r\x1b[2A\x1b[J% " + line))
	check(s, "first", "one", "two", "% "+line)
	s.Write([]byte("\r\r\x1b[2A\x1b[J% " + line)) // it still counts three rows
	check(s, "second", "one", "two", "% "+line)

	s = start(60, 8, line)
	s.ResizeAtRedraw(10, 3)
	s.Write([]byte("\r\r\x1b[J% " + line))
	s.Write([]byte("\r\r\x1b[4A\x1b[J% " + line))
	check(s, "taller than the window", "one", "two", "% "+line)
	s.Write([]byte(strings.Repeat("job ", 20)))
	s.Write([]byte("\r\r\x1b[4A\x1b[J% " + line))
	if got := strings.Join(logicalLines(s), "\n"); strings.Count(got, "job") < 10 {
		t.Errorf("the job's output is gone: %q", got)
	}
}

// Something that writes above zsh's prompt, such as a clock in a status
// row, still gets there after a resize.
func TestResizeAtRedrawRowAbovePrompt(t *testing.T) {
	s := NewScreen(40, 8, &Options{Scrollback: 100})
	s.SetShellEditing(true)
	s.SetShell(ShellZsh)
	s.Write([]byte("out\r\n10:15\r\n\r\x1b[J% \x1b[?2004hls"))
	s.ResizeAtRedraw(50, 8)
	s.Write([]byte("\r\r\x1b[J% ls"))
	s.Write([]byte("\x1b7\x1b[1A\r\x1b[K10:16\x1b8"))
	if got, want := logicalLines(s), []string{"out", "10:16", "% ls"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The drawing after bash's own clear comes in two Writes, cut inside
// readline's line break (bash 5.3.15 on a busy machine). The rows put back
// after the first Write must not hide that the break is readline's own, or
// the next resize wraps the line apart and bash goes up into the output.
func TestPromptClearCutInBreak(t *testing.T) {
	const prompt = "\x1b[32malice@alpha\x1b[0m \x1b[34m~/some/long/directory/name/for/wrapping\x1b[0m (git-branch-name) $ "
	up := "\r\x1b[K" + strings.Repeat("\r\x1b[A\x1b[K", 4) + "\r"
	for _, cut := range []string{"", "\r", "\r\n", "\r\n\r"} {
		s := NewScreen(127, 4, &Options{Scrollback: 100})
		s.SetShellEditing(true)
		s.PtySized(127)
		s.Write([]byte("out 1\r\nout 2\r\nout 3\r\n\x1b[?2004h" + prompt + "echo unfinished input line that is typed and not sent"))
		for range 3 {
			s.Resize(31, 4)
			s.PtySized(31)
			s.Write([]byte("\r\x1b[K\r\x1b[H\x1b[2J" + prompt + "echo unfinished input" + cut))
			s.Write([]byte(strings.TrimPrefix("\r\n\r", cut) + " line that is typed and not sent"))
			s.Resize(127, 4)
			s.PtySized(127)
			s.Write([]byte(up + prompt + "echo unfinished input line that is typed and not sent"))
		}
		if got := logicalLines(s); len(got) < 4 || !slices.Equal(got[:3], []string{"out 1", "out 2", "out 3"}) {
			t.Errorf("cut %q: got %q", cut, got)
		}
	}
}

// wholeWide reports a wide character that lost its second half.
func wholeWide(t *testing.T, s *Screen) {
	t.Helper()
	for n := s.FirstLine(); n <= s.LastLine(); n++ {
		l := s.AbsLine(n)
		for x, c := range l {
			if c.Width == 2 && (x+1 >= len(l) || l[x+1].Width != 0) {
				t.Errorf("line %d, column %d: %q has no second half", n, x, s.CellText(c))
			}
		}
	}
}

// Rows of a job's output that a redraw held back and put into the history
// again are laid out as Resize lays lines out: wide characters keep both
// halves, a coloured bar reaches the new edge and takes one row, blanks
// that can be seen stay, and a wrapped line is joined without the blank a
// wide character left at the end of a row (#307).
func TestPutBackLaysRowsOutAsResizeDoes(t *testing.T) {
	const job = "status 漢字\r\n\x1b[44mbar\x1b[K\x1b[m\r\ncafe\u0301 漢\r\n" +
		"u\x1b[4m   \x1b[m\r\nabcdefghijklmnopqrs漢x\r\none\r\ntwo\r\n"
	want := []string{"$", "status 漢字", "bar", "caf\u00e9 漢", "u", "abcdefghijklmnopqrs漢x", "one", "$"} // the shell erased "two"
	for _, cols := range []int{12, 24} {
		s := NewScreen(20, 2, &Options{Scrollback: 100})
		s.PtySized(20)
		s.SetShellEditing(true)
		s.Write([]byte("\x1b[?2004h$ \r\n" + job))
		s.ResizeAtRedraw(cols, 2)
		s.Write([]byte("\r\x1b[K\r\x1b[A\x1b[K\r$ ")) // the shell goes up a row
		s.PtySized(cols)
		s.SettleRedraw()
		wholeWide(t, s)
		if got := logicalLines(s); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%d columns: got %q, want %q", cols, got, want)
		}
		bars, under := 0, 0
		for n := s.FirstLine(); n <= s.LastLine(); n++ {
			l := s.AbsLine(n)
			if l[0].Style.BG != 0 || l[len(l)-1].Style.BG != 0 {
				bars++
				if l[0].Rune != 'b' || l[len(l)-1].Style.BG == 0 {
					t.Errorf("%d columns: line %d of the bar: %v", cols, n, l)
				}
			}
			for _, c := range l {
				if c.Style.Attr&AttrUnderline != 0 {
					under++
				}
			}
		}
		if bars != 1 || under != 3 {
			t.Errorf("%d columns: %d rows of the bar, %d underlined blanks", cols, bars, under)
		}
	}
}

// What a narrower Resize cut off a job's rows at bash's prompt comes back
// when bash draws again, also the second half of a wide character and
// blanks that can be seen. The job left its last line unended, so bash
// draws on that row (#307).
func TestRestoreCutKeepsWideCharsAndBlanks(t *testing.T) {
	for _, c := range []struct{ name, job, want string }{
		{"wide characters", strings.Repeat("日本", 12), strings.Repeat("日本", 10)},
		{"reverse blanks", "a" + strings.Repeat(" ", 28) + "\x1b[7m     \x1b[m" + strings.Repeat(" ", 6) + "end", "a"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := NewScreen(40, 8, &Options{Scrollback: 100})
			s.PtySized(40)
			s.Write([]byte("\x1b[?2004h$ \r\n" + c.job))
			reversed := func() (k int) {
				for n := s.FirstLine(); n <= s.LastLine(); n++ {
					for _, c := range s.AbsLine(n) {
						if c.Style.Attr&AttrReverse != 0 {
							k++
						}
					}
				}
				return k
			}
			before := reversed()
			s.SetShellEditing(true)
			s.Resize(30, 8)
			s.PtySized(30)
			s.Write([]byte("\r\x1b[K\r$ "))
			wholeWide(t, s)
			if got := logicalLines(s); !strings.Contains(strings.Join(got, ""), c.want) {
				t.Errorf("text is gone: %q", got)
			}
			if k := reversed(); k != before {
				t.Errorf("%d reversed blanks, want %d", k, before)
			}
		})
	}
}

// Cutting a row loses something unless only blanks go that are there to
// fill it: those at the end of a line, and in a row that goes on in the next
// the plain ones, which reflower.keep pads it with.
func TestCutLoses(t *testing.T) {
	for _, c := range []struct {
		name, in string
		k        int
		want     bool
	}{
		{"text", "abcdef", 4, true},
		{"blanks", "abcd", 4, false},
		{"text before blanks", "abcde", 4, true},
		{"a bar", "\x1b[44mab\x1b[K", 4, false},
		{"underlined blanks", "abcd\x1b[4m  ", 4, true},
		{"a wrapped row", "abcdefghijx", 4, true},
		{"a wrapped row ending in blanks", "abcd      x", 4, false},
		{"a wrapped row ending in coloured blanks", "abcd\x1b[44m      x", 4, true},
		{"a wide character that did not fit", "abcdefghi漢", 9, false},
	} {
		s := NewScreen(10, 3, nil)
		s.Write([]byte(c.in))
		if got := cutLoses(s.AbsLine(0), c.k); got != c.want {
			t.Errorf("%s: %q cut to %d: %v", c.name, c.in, c.k, got)
		}
	}
}
