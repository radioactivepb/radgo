package vt

import (
	"strings"
	"testing"
)

// A background job's output stands between a marked prompt and the line bash
// draws. Resize keeps such rows in place, as they could be the prompt's. When
// bash draws its line again, a text that went on in the next row is one piece
// again in a wider window, whole again in a narrower one, and nothing of it
// is lost (#151).
func TestJobRowsLaidOutAgain(t *testing.T) {
	const text = "the quick brown fox jumps over the dog"
	rows := func(s *Screen) (all []string) {
		for n := s.FirstLine(); n <= s.LastLine(); n++ {
			all = append(all, strings.TrimRight(s.Text(Pos{n, 0}, Pos{n, s.cols - 1}), " "))
		}
		return all
	}
	for _, tt := range []struct {
		name       string
		cols, rows int
		want       string // the rows from the prompt on, blank ones at the end left out
		y          int    // the cursor's row
	}{
		{"wider", 30, 6, "$|the quick brown fox jumps over| the dog|$", 5},
		{"in one row", 50, 6, "$|" + text + "|$", 4},
		{"narrower", 12, 6, "$|the quick br|own fox jump|s over the d|og|$", 0},
		{"wider and taller", 50, 12, "$|" + text + "|$", 5},
		{"wider and lower", 50, 2, "$|" + text + "|$", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := NewScreen(20, 6, &Options{Scrollback: 100})
			s.PtySized(20)
			s.SetShellEditing(true)
			s.Write([]byte("older 1\r\nolder 2\r\nolder 3\r\n\x1b]133;A\a\x1b[?2004h$ \r\n" + text))
			s.Write([]byte("\r\x1b_Ga=T,i=1,f=32,s=1,v=1,q=2,C=1;/////w==\x1b\\\r\n")) // on "jumps"
			s.Resize(tt.cols, tt.rows)
			s.PtySized(tt.cols)
			s.Write([]byte("\r\x1b[K$ "))

			all := rows(s)
			got := strings.TrimRight(strings.Join(all, "|"), "|")
			if want := "older 1|older 2|older 3|" + tt.want; got != want {
				t.Errorf("got  %q\nwant %q", got, want)
			}
			if s.cur.y != tt.y || s.cur.x != 2 || rows(s)[s.hist.n+s.cur.y] != "$" {
				t.Errorf("the cursor is at row %d, column %d", s.cur.y, s.cur.x)
			}
			pl := s.gfx.placements[0]
			if l := all[pl.line-s.FirstLine()]; !strings.Contains(l, "jump") {
				t.Errorf("the image is on the row %q", l)
			}
			if m := s.PromptMarks(0, s.LastLine()); len(m) != 1 || all[m[0].Line-s.FirstLine()] != "$" {
				t.Errorf("prompt marks %+v", m)
			}
			s.Write([]byte("x\r\nnext"))
			if all := rows(s); all[s.hist.n+s.cur.y] != "next" || all[s.hist.n+s.cur.y-1] != "$ x" {
				t.Errorf("typed on: %q", all)
			}
		})
	}
}

// zsh counts the rows above the one it draws on, so they stay as they are.
func TestJobRowsStayUnderZsh(t *testing.T) {
	s := NewScreen(20, 6, &Options{Scrollback: 100})
	s.PtySized(20)
	s.SetShellEditing(true)
	s.Write([]byte("\x1b]133;A\a\x1b[?2004h$ \r\nthe quick brown fox jumps\r\n"))
	s.Resize(40, 6)
	s.PtySized(40)
	s.Write([]byte("\r\x1b[J$ "))
	if got := s.Text(Pos{1, 0}, Pos{2, 39}); !strings.HasPrefix(got, "the quick brown fox  ") || !strings.HasSuffix(got, "jumps") {
		t.Errorf("%q", got)
	}
}
