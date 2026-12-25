package vt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// A window dragged small and back to the size the shell knows: it is not
// told, so what Resize makes of its line is what stays. The text, the cursor
// on it and a position in it have to be where they were, whatever sizes were
// on the way, also those too short for the line, where it is laid out as a
// whole (#335).
func TestResizeSmallAndBackUnanswered(t *testing.T) {
	const short, long = "echo unfinished inp", "echo unfinished input line that is typed and not sent"
	for _, c := range []struct {
		name, prompt string
		zsh          bool
	}{
		{"bash", "\x1b[?2004h$ ", false},
		{"bash, 2 rows", "\x1b[?2004hradon@radon ~/dir\r\r\n> $ ", false},
		{"bash, 3 rows", "\x1b[?2004hradon@radon a\r\r\nb row\r\r\n$ ", false},
		{"fish", "\x1b[?2004h\r$ ", false},
		{"fish, 2 rows", "\x1b[?2004h\rradon@radon ~/dir\r\n> $ ", false},
		{"zsh", "\r\x1b[J$ \x1b[K\x1b[?2004h", true},
		{"zsh, 2 rows", "\r\x1b[Jradon@radon ~/dir\r\n> $ \x1b[K\x1b[?2004h", true},
	} {
		for _, typed := range []string{short, long} {
			for seed := range int64(300) {
				r := rand.New(rand.NewSource(seed))
				s, _ := newTest(40, 6)
				s.SetScrollback(500)
				s.SetEraseStartsPrompt(c.zsh)
				s.PtySized(40)
				for i := range 20 {
					feed(s, fmt.Sprintf("L%02d.\r\n", i))
				}
				feed(s, c.prompt)
				at := Pos{s.hist.total + int64(s.cur.y), s.cur.x} // the first character typed
				feed(s, typed)
				s.SetShellEditing(true)
				if len(typed) > 36 {
					at.Line = s.hist.total + int64(s.cur.y) - 1
				}
				all := allText(s)
				var sizes []string
				for range 1 + r.Intn(3) {
					cols, rows := 8+r.Intn(50), 2+r.Intn(10)
					sizes = append(sizes, fmt.Sprintf("%dx%d", cols, rows))
					s.Resize(cols, rows, &at)
				}
				s.Resize(40, 6, &at)
				if got := allText(s); got != all {
					t.Fatalf("%s: over %s to 40x6: got\n%s\nwant\n%s", c.name, strings.Join(sizes, ", "), got, all)
				}
				// Up to the cursor it is what was typed.
				end := Pos{s.hist.total + int64(s.cur.y), s.cur.x - 1}
				if got := s.Text(at, end); got != typed {
					t.Fatalf("%s: over %s to 40x6: from the start to the cursor it says %q", c.name, strings.Join(sizes, ", "), got)
				}
			}
		}
	}
}

// bash goes back up to the last row of its prompt only. In a window too short
// for all of it the rows above that one stay out of its reach, also before
// anything but the turning on of bracketed paste has shown where the prompt
// starts. Recorded with bash 5.2.
func TestResizeBashKeepsPromptTop(t *testing.T) {
	const line = "> $ igpfobkjjqbnbrzblcrdtgkqi"
	s, _ := newTest(10, 4)
	s.SetScrollback(100)
	s.PtySized(10)
	feed(s, "before\r\n\x1b[?2004hradon@radon ~/dir\r\r\n"+line)
	s.SetShellEditing(true)
	s.Resize(25, 4)
	s.PtySized(25)
	feed(s, "\r\x1b[K\r\x1b[A\x1b[K\r\x1b[A\x1b[K\r"+line)
	if got := allText(s); !strings.Contains(got, "before\nradon@radon ~/dir\n> $ igpf") {
		t.Errorf("got\n%s", got)
	}
}

// The cursor waits at the right edge to wrap, with rows of the line below it.
// The row that Resize adds for it is none of the line's, and no row may come
// twice.
func TestResizeBackBelowFullRow(t *testing.T) {
	const out = "out0\r\nout1\r\n\x1b]133;A\a\x1b[?2004habc\r\ndefghijk\r\nl\x1b[2A\rZZZZZZZ"
	for _, sizes := range [][][2]int{{{6, 4}}, {{9, 9}, {8, 4}}, {{6, 1}}, {{5, 1}, {6, 12}}, {{3, 2}, {12, 3}}} {
		s, _ := newTest(7, 10)
		s.SetScrollback(100)
		s.PtySized(7)
		s.SetShellEditing(true)
		feed(s, out)
		for _, z := range append(sizes, [2]int{7, 10}) {
			s.Resize(z[0], z[1])
		}
		got := allText(s)
		for _, w := range []string{"out0", "out1", "abc", "ZZZZZZZ", "k", "l"} {
			if n := strings.Count(got, w); n > 1 {
				t.Errorf("over %v: %q is there %d times:\n%s", sizes, w, n, got)
			}
		}
	}
}

// As TestResizeBackBelowFullRow, with the row for the cursor among those that
// a low window pushed off the bottom (cutBelow).
func TestResizeBackCutBelowFullRow(t *testing.T) {
	full := strings.Repeat("Z", 21)
	s, _ := newTest(21, 3)
	s.SetScrollback(100)
	s.PtySized(21)
	s.SetShellEditing(true)
	feed(s, "\x1b]133;A\a\x1b[?2004habcdefghijklmnopqrstu\r\nvwxyzabcdefghijklmnop\r\nqrs\x1b[1A\r"+full)
	for _, z := range [][2]int{{28, 1}, {16, 3}, {21, 3}} {
		s.Resize(z[0], z[1])
	}
	if got := allText(s); strings.Count(got, full) != 1 {
		t.Errorf("the full row is not there once:\n%s", got)
	}
}
