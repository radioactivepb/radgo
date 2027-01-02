package vt

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Drags of a window with a shell at its prompt, while a job prints 20 numbered
// lines: bash 5.2 and zsh 5.9 on Linux, recorded as for TestRecordedDrags. The shell
// goes up by the rows of its own drawing only, from where the job has left the
// cursor, and erased the job's last lines each time. All of them stay, and so does
// the output from before (#839).
func TestJobLinesStayInDrags(t *testing.T) {
	files, err := filepath.Glob("testdata/job-*.txt")
	if err != nil || len(files) == 0 {
		t.Fatal("no recordings: ", err)
	}
	for _, name := range files {
		for _, late := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/late=%v", strings.TrimSuffix(filepath.Base(name), ".txt"), late), func(t *testing.T) {
				b, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				s, _ := newTest(60, 14)
				s.SetScrollback(1000)
				s.PtySized(60)
				s.SetShell(ShellBash)
				if strings.Contains(name, "zsh") {
					s.SetShell(ShellZsh)
				}
				var all strings.Builder
				for i, l := range strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")), "\n") {
					what, rest, _ := strings.Cut(l, " ")
					if what == "write" {
						out, err := strconv.Unquote(rest)
						if err != nil {
							t.Fatalf("line %d: %v", i+1, err)
						}
						all.WriteString(out)
						feed(s, out)
						continue
					}
					var w, h int
					if _, err := fmt.Sscan(rest, &w, &h); err != nil {
						t.Fatalf("line %d: %v", i+1, err)
					}
					s.SetShellEditing(true)
					switch {
					case what == "resize" && !late:
						s.Resize(w, h)
					case what == "pty" && late:
						s.ResizeAtRedraw(w, h)
						fallthrough
					case what == "pty":
						s.PtySized(w)
					}
				}
				// In order, and without the blanks at the ends of rows.
				got, from := strings.ReplaceAll(strings.ReplaceAll(allText(s), "\n", ""), " ", ""), 0
				want := regexp.MustCompile(`(?:JOB1\d\d|line \d\d of the output)\r\n`).FindAllString(all.String(), -1)
				if len(want) < 30 {
					t.Fatalf("only %d lines in the recording", len(want))
				}
				for _, l := range want {
					l = strings.ReplaceAll(strings.TrimSpace(l), " ", "")
					at := strings.Index(got[from:], l)
					if at < 0 {
						t.Fatalf("%q is gone or out of place:\n%s", l, allText(s))
					}
					from += at + len(l)
				}
			})
		}
	}
}

// A Resize cuts the rows from the prompt on, for the shell writes them again. With
// a job's lines among them zsh draws below those, and they get their text back in
// place.
func TestJobLineCutByResize(t *testing.T) {
	s, _ := newTest(20, 6)
	s.SetScrollback(100)
	s.SetShell(ShellZsh)
	s.PtySized(20)
	const prompt = "~/dir % typed words"
	feed(s, "out\r\n\r"+zshPrompt+prompt+"\x1b[K\x1b[?2004h")
	s.SetShellEditing(true)
	feed(s, "JOB1\r\nJOB2\r\n")
	s.Resize(18, 6)
	s.PtySized(18)
	feed(s, "\r\r"+zshPrompt+prompt)
	expect(t, s, "out\n~/dir % typed word\nsJOB1\nJOB2\n~/dir % typed word\ns")
}

// A line of bash's that ends at the right edge has a line break of its own after it,
// and the next drawing begins like one after a job's. That leaves no copy.
func TestBashFullRowIsNoJob(t *testing.T) {
	const line = "\ralice@linux ~/dir $ "
	for _, late := range []bool{false, true} {
		s, _ := newTest(40, 6)
		s.SetScrollback(100)
		s.SetShell(ShellBash)
		s.PtySized(40)
		feed(s, "out\r\n\x1b[?2004h"+line[1:])
		s.SetShellEditing(true)
		for _, sz := range []struct {
			cols int
			out  string
		}{
			{20, "\r\x1b[K" + line + "\r\n\r"},
			{40, "\r\x1b[K\r\x1b[A\x1b[K" + line},
		} {
			if late {
				s.ResizeAtRedraw(sz.cols, 6)
			} else {
				s.Resize(sz.cols, 6)
			}
			s.PtySized(sz.cols)
			feed(s, sz.out)
		}
		if got := strings.Join(logicalLines(s), "|"); got != "out|alice@linux ~/dir $" {
			t.Errorf("late %v: %q", late, got)
		}
	}
}
