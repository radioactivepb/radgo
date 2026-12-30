package vt

import (
	"math/rand"
	"strings"
	"testing"
)

// These drags return to the original size before the shell is told.
// Compare the logical text including scrollback, even with a cursor
// above the final row of input.
func TestDiagonalResizeSeeded(t *testing.T) {
	seeds := int64(2000)
	if testing.Short() {
		seeds = 100
	}
	for seed := range seeds {
		r := rand.New(rand.NewSource(seed))
		w := 10 + r.Intn(41)
		s, _ := newTest(w, 20)
		s.SetShell(ShellZsh)
		s.SetShellEditing(true)
		s.SetScrollback(1000)
		s.PtySized(w)
		line := strings.Repeat("abcdefgh", 1+r.Intn(20))
		feed(s, "old\r\n\r\x1b[J\x1b]133;A\auser@home\r\n# "+line+"\x1b[?2004h")
		if r.Intn(2) == 0 {
			feed(s, "\x1b[1A")
		}
		want := allText(s)
		var seq [][2]int
		for range 10 {
			a, b := 2+r.Intn(60), 1+r.Intn(8)
			seq = append(seq, [2]int{a, b})
			s.Resize(a, b)
		}
		s.Resize(w, 20)
		checkGrid(t, s)
		s.PtySized(w)
		if got := allText(s); got != want {
			t.Fatalf("seed%d width%d %v got%q want%q", seed, w, seq, got, want)
		}
	}
}

func TestDiagonalResizeShellInput(t *testing.T) {
	for _, sh := range []ShellKind{ShellZsh, ShellBash, ShellOther} {
		for _, line := range []string{"# " + strings.Repeat("abcdef ", 11), "# " + strings.Repeat("ab界cd ", 11), "# ls -d /", "# " + strings.Repeat("x", 38)} {
			for _, back := range []string{"", "\x1b[3D", "\x1b[1A"} {
				s, _ := newTest(40, 10)
				s.SetShell(sh)
				s.SetShellEditing(true)
				s.SetScrollback(1000)
				s.PtySized(40)
				feed(s, "$ echo hi\r\nhi\r\n\r\x1b[J\x1b]133;A\auser@home\r\n"+line+"\x1b[?2004h"+back)
				want := allText(s)
				r := rand.New(rand.NewSource(784))
				for i := range 100 {
					var seq [][2]int
					for range 6 {
						w, h := 2+r.Intn(48), 1+r.Intn(9)
						seq = append(seq, [2]int{w, h})
						s.Resize(w, h)
					}
					s.Resize(40, 10)
					checkGrid(t, s)
					s.PtySized(40)
					if got := allText(s); got != want {
						t.Errorf("sh%d %q %q i%d %v got %q", sh, line, back, i, seq, got)
						break
					}
				}
			}
		}
	}
}
