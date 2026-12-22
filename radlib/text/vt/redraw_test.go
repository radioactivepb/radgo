package vt

import (
	"bufio"
	"fmt"
	"os"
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
