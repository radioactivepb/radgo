package vt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// How fish begins and ends drawing for a new size. 3.7 has no prompt marks. 4
// also turns bracketed paste off and on again: 4.0 on after it has drawn, 4.2
// before that.
var fishDraws = []struct{ name, start, before, prompt, after string }{
	{"3.7", "\x1b[?2004h", "", "$ ", ""},
	{"4.0", "\x1b[?2004h", "\x1b[?2004l\x1b[?2004h\x1b[?2004l", "\x1b]133;A;special_key=1\a$ ", "\x1b[?2004h"},
	{"4.2", "\x1b[?2004h", "\x1b[?2004l\x1b[?2004h", "\x1b]133;A;click_events=1\a$ ", ""},
}

// fish goes back up by the rows its last drawing took at the width it had
// then, which can be more than the grid has for them: after a Resize to a wider
// window, or when the window went on while fish drew. The output above the
// prompt must stay.
func TestResizeFishKeepsOutput(t *testing.T) {
	const out = "out 1\nout 2\nout 3\nout 4\n"
	for _, fish := range fishDraws {
		for seed := range int64(400) {
			rng := rand.New(rand.NewSource(seed))
			cols := 20 + rng.Intn(30)
			typed := strings.Repeat("abcdefghi ", 9)[:5+rng.Intn(80)] + "."
			row := 0 // the cursor's, as fish counts
			draw := func(width int) string {
				row = (len(typed) + 2) / width
				var place string // it goes back to the first column by way of the row above
				if x := (len(typed) + 2) % width; row > 0 && x > 0 {
					place = fmt.Sprintf("\x1b[A\r\r\n\x1b[%dC", x)
				} else if x > 0 {
					place = fmt.Sprintf("\r\x1b[%dC", x)
				} else {
					place = "\r\n"
				}
				return fish.prompt + typed + "\x1b[J" + place + fish.after
			}
			s := NewScreen(cols, 10, &Options{Scrollback: 100})
			s.SetShellEditing(true)
			s.PtySized(cols)
			s.Write([]byte(strings.ReplaceAll(out, "\n", "\r\n") + fish.start + draw(cols)))
			var did []int
			last := cols
			for range 6 {
				cols = max(12, cols+rng.Intn(13)-6)
				did = append(did, cols)
				s.Resize(cols, 10)
				s.PtySized(cols)
				told := cols
				if rng.Intn(2) == 0 { // the drag goes on before fish draws
					cols = max(12, cols+rng.Intn(5)-2)
					did = append(did, -cols)
					s.Resize(cols, 10)
				}
				if told == last {
					continue // the system tells it nothing
				}
				last = told
				up := strings.Repeat("\x1b[A", row)
				s.Write([]byte(fish.before + "\r\r" + up + draw(told)))
			}
			got := s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: cols})
			if !strings.HasPrefix(got, out) {
				t.Errorf("fish %s, seed %d, %q, widths %v: output is lost:\n%s", fish.name, seed, typed, did, got)
				break
			}
		}
	}
}

// As recorded from fish 3.7: its CR on a row that is not full does not put it on
// a row of its own (#528).
func TestResizeFishShortRow(t *testing.T) {
	s := NewScreen(31, 11, &Options{Scrollback: 100})
	s.SetShellEditing(true)
	s.PtySized(31)
	size := func(cols int) { s.Resize(cols, 11); s.PtySized(cols) }
	const line = "$ w0 w1w2w3 w4 w5 w6w7w8wz"
	s.Write([]byte("out1.\r\nout2.\r\n\x1b[?2004h" + line + "\r\x1b[26C"))
	size(24)
	s.Resize(22, 11)
	s.Resize(20, 11)
	s.Write([]byte("\r\r" + line + "\x1b[J\x1b[A\r\r\n\x1b[C\x1b[C"))
	size(18)
	s.Write([]byte("\r\r\x1b[A" + line + "\x1b[J\x1b[A\r\r\n\x1b[8C"))
	got := s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: 18})
	if !strings.HasPrefix(got, "out1.\nout2.\n") || !strings.HasSuffix(strings.TrimSpace(got), line) {
		t.Errorf("got\n%s", got)
	}
}

// Once the line is entered, a command may go up above the prompt, also where
// the shell isn't known, as over ssh.
func TestCommandGoesAbovePrompt(t *testing.T) {
	for name, enter := range map[string]string{
		"bash": "\r\n\x1b[?2004l\r",
		"zsh":  "\x1b[?2004l\r\r\n",
		"fish": "\x1b[?2004lx\r\x1b[3C\r\n",
	} {
		s := NewScreen(20, 8, nil)
		s.SetShellEditing(true)
		s.PtySized(20)
		s.Write([]byte("one\r\ntwo\r\n\x1b]133;A\a\x1b[?2004h$ x" + enter + "\x1b[3Ahere"))
		if got, _, _ := strings.Cut(s.Text(Pos{}, Pos{Line: 7, Col: 20}), "\n"); got != "here" {
			t.Errorf("%s: the first row is %q", name, got)
		}
	}
}
