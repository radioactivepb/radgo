package vt

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// bashAnswer is what bash sent once its pty had the size cols by rows; 0
// by 0 is what it echoed of a typed line.
type bashAnswer struct {
	cols, rows int
	out        string
}

// bash32 was recorded on a bare pty with macOS's own bash, 3.2.57, started
// with --norc --noprofile and a made-up prompt. This bash erases the row
// the cursor is on first and only then goes up to where its line starts,
// by the rows the line had at the old size. It erases none of the rows it
// goes over.
var bash32 = []struct {
	name  string
	sizes []bashAnswer
}{
	{"one row", []bashAnswer{
		{100, 24, "\x1b[?1034hp> "},
		{0, 0, "echo hi"},
		{60, 24, "\r\x1b[Kp> echo hi"},
		{100, 24, "\r\x1b[Kp> echo hi"},
		{60, 10, "\r\x1b[Kp> echo hi"},
		{60, 24, "\r\x1b[Kp> echo hi"},
		{5, 24, "\r\x1b[Kp> ech\rho hi \r"},
		{60, 24, "\r\x1b[K\x1b[A\x1b[Ap> echo hi"},
	}},
	{"wrapped", []bashAnswer{
		{40, 24, "\x1b[?1034hp> "},
		{0, 0, "echo word00 word01 word02 word03 word \r04 word05 word06 word07 word08 word09 wo \rrd10 word11"},
		{30, 24, "\r\x1b[K\x1b[A\x1b[Ap> echo word00 word01 word02 wo\rord03 word04 word05 word06 word\rd07 word08 word09 word10 word11\r1"},
		{20, 24, "\r\x1b[K\x1b[A\x1b[A\x1b[Ap> echo word00 word01\r1 word02 word03 word0\r04 word05 word06 word\rd07 word08 word09 wor\rrd10 word11"},
		{60, 24, "\r\x1b[K\x1b[A\x1b[A\x1b[A\x1b[Ap> echo word00 word01 word02 word03 word04 word05 word06 word\rd07 word08 word09 word10 word11"},
		{100, 24, "\r\x1b[K\x1b[Ap> echo word00 word01 word02 word03 word04 word05 word06 word07 word08 word09 word10 word11"},
		{40, 24, "\r\x1b[Kp> echo word00 word01 word02 word03 word0\r04 word05 word06 word07 word08 word09 wor\rrd10 word11"},
		{40, 2, "\r\x1b[K\x1b[A\x1b[Ap> echo word00 word01 word02 word03 word0\r04 word05 word06 word07 word08 word09 wor\rrd10 word11"},
		{40, 24, "\r\x1b[K\x1b[A\x1b[Ap> echo word00 word01 word02 word03 word0\r04 word05 word06 word07 word08 word09 wor\rrd10 word11"},
	}},
	{"wrapped, jumps", []bashAnswer{
		{100, 24, "\x1b[?1034hp> "},
		{0, 0, "echo word00 word01 word02 word03 word04 word05 word06 word07 word08 word09 word10 word11"},
		{8, 1, "\r\x1b[Kp> echo w\rword00 wo\rord01 wor\rrd02 word\rd03 word0\r04 word05\r5 word06 \r word07 w\rword08 wo\rord09 wor\rrd10 word\rd11"},
		{100, 24, "\r\x1b[K\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[Ap> echo word00 word01 word02 word03 word04 word05 word06 word07 word08 word09 word10 word11"},
		{8, 1, "\r\x1b[Kp> echo w\rword00 wo\rord01 wor\rrd02 word\rd03 word0\r04 word05\r5 word06 \r word07 w\rword08 wo\rord09 wor\rrd10 word\rd11"},
		{100, 24, "\r\x1b[K\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[A\x1b[Ap> echo word00 word01 word02 word03 word04 word05 word06 word07 word08 word09 word10 word11"},
	}},
	{"two rows of prompt", []bashAnswer{
		{100, 24, "\x1b[?1034htop\r\nq> "},
		{0, 0, "echo hi"},
		{60, 24, "\r\x1b[Kq> echo hi"},
		{5, 24, "\r\x1b[Kq> ech\rho hi \r"},
		{100, 24, "\r\x1b[K\x1b[A\x1b[Aq> echo hi"},
	}},
	{"nothing typed", []bashAnswer{
		{100, 24, "\x1b[?1034hp> "},
		{0, 0, ""},
		{60, 24, "\r\x1b[Kp> "},
		{2, 24, "\r\x1b[Kp> \r "},
		{100, 24, "\r\x1b[K\x1b[Ap> "},
	}},
}

// TestResizeAtRedrawBash32: the screen takes each size so that bash 3.2's
// moves up still fit, and every line printed before is left, with the
// prompt after them once (radgo #105).
func TestResizeAtRedrawBash32(t *testing.T) {
	for _, c := range bash32 {
		t.Run(c.name, func(t *testing.T) {
			s := NewScreen(c.sizes[0].cols, c.sizes[0].rows, &Options{Scrollback: 1000})
			var want []string
			for i := range 30 {
				l := fmt.Sprintf("line %d", i)
				want = append(want, l)
				fmt.Fprintf(s, "%s\r\n", l)
			}
			var prompt []string
			for i, a := range c.sizes {
				if a.cols != 0 && i > 0 {
					s.SetShellEditing(true)
					s.ResizeAtRedraw(a.cols, a.rows)
				}
				s.Write([]byte(a.out))
				if s.ResizePending() {
					t.Fatalf("%d by %d is not taken", a.cols, a.rows)
				}
				got := logicalLines(s)
				if i == 1 { // the line as typed
					prompt = got[len(want):]
				}
				if i < 2 {
					continue
				}
				if w := append(slices.Clone(want), prompt...); !slices.Equal(got, w) {
					t.Fatalf("at %d by %d:\n%s\n-- want:\n%s", a.cols, a.rows, lastLines(got), lastLines(w))
				}
			}
		})
	}
}

// lastLines is the last 8 of l.
func lastLines(l []string) string { return strings.Join(l[max(0, len(l)-8):], "\n") }

// TestResizeBash32CountsTooMany: with colours in the prompt bash 3.2 puts
// the breaks of its rows elsewhere than the terminal does, and when the
// window is wide again it goes up by a row more than its line has. With
// plain Resize it must not get into the output above (#298; recorded from
// bash 3.2, which erases only the last row of its old drawing).
func TestResizeBash32CountsTooMany(t *testing.T) {
	const (
		host = "\x1b[32malice@alpha\x1b[0m "
		line = host + "\x1b[34m~/some/long/directory/name/for/wrapping\x1b[0m (git-branch-name) $ echo unfinished input line that is typed and not sent"
		up   = "\x1b[A"
	)
	for _, c := range []struct {
		cols         int
		narrow, wide string
	}{
		{46, "\r\x1b[K" + host + "\x1b[34m~/some/long/directory/name/for/wrapping\rg\x1b[0m (git-branch-name) $ echo unfinished input\rt line that is typed and not sent",
			"\r\x1b[K" + up + up + line},
		{31, "\r\x1b[K" + host + "\x1b[34m~/some/long/directory/na\rame/for/wrapping\x1b[0m (git-branch\rh-name) $ echo unfinished input \r line that is typed and not sent\rt",
			"\r\x1b[K" + up + up + up + up + line},
	} {
		s := NewScreen(127, 30, &Options{Scrollback: 100})
		s.PtySized(127)
		s.Write([]byte("out 1\r\nout 2\r\n" + line))
		s.SetShellEditing(true)
		for range 3 {
			s.Resize(c.cols, 30)
			s.PtySized(c.cols)
			s.Write([]byte(c.narrow))
			s.Resize(127, 30)
			s.PtySized(127)
			s.Write([]byte(c.wide))
		}
		if got := logicalLines(s); len(got) < 3 || !slices.Equal(got[:2], []string{"out 1", "out 2"}) {
			t.Errorf("%d columns: got %q", c.cols, got)
		}
	}
}

// A shell that does not draw again for a new size (dash) leaves it open
// whose the next way up is: here a job's, which updates the first of its
// three rows. Every row stays where it is.
func TestResizeJobGoesUp(t *testing.T) {
	s := NewScreen(80, 12, &Options{Scrollback: 100})
	s.PtySized(80)
	s.SetShellEditing(true)
	s.Write([]byte("$ \r\n\r\x1b[Klayer1: 0\r\n\r\x1b[Klayer2: 0\r\n\r\x1b[Klayer3: 0\r\n"))
	s.Resize(60, 12)
	s.PtySized(60)
	s.Write([]byte("\x1b[3A\r\x1b[Klayer1: complete\r\x1b[3Bstatus done"))
	if got, want := logicalLines(s), []string{"$", "layer1: complete", "layer2: 0", "layer3: 0", "status done"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
