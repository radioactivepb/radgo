package vt

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// What a job printed at the prompt is held while the shell draws again for a
// new size. A selection or an image on those rows is back on its text when
// they are, also after more than one size (#327).
func TestHeldRowsKeepPositions(t *testing.T) {
	const job = "status 漢字 done\r\nabcdefghijklmnopqrs漢xyz\r\none\r\ntwo\r\n"
	for _, sizes := range [][]int{{12}, {24}, {20}, {12, 24}, {30, 9, 20}} {
		s := NewScreen(20, 2, &Options{Scrollback: 100})
		s.PtySized(20)
		s.SetShellEditing(true)
		s.Write([]byte("older\r\n\x1b[?2004h$ \r\n" + job[:len("status 漢字 done\r\n")]))
		s.Write([]byte("\x1b7\x1b[H\x1b_Ga=T,i=1,f=32,s=1,v=1,q=2;/////w==\x1b\\\x1b8"))
		s.Write([]byte(job[len("status 漢字 done\r\n"):]))
		img := s.Images(0)
		if len(s.gfx.placements) != 1 {
			t.Fatal("no image", img)
		}
		under := func(p Pos) string { return s.CellText(s.AbsLine(p.Line)[p.Col]) }
		imgOn := under(Pos{s.gfx.placements[0].line, 0})
		var pos []*Pos
		var want []string
		for n := s.FirstLine(); n <= s.LastLine(); n++ {
			for x, c := range s.AbsLine(n) {
				if c.Width != 0 && c.Rune > ' ' && c.Rune != 't' && c.Rune != 'w' { // the shell erases "two"
					p := &Pos{n, x}
					pos, want = append(pos, p), append(want, under(*p))
				}
			}
		}
		for _, cols := range sizes {
			s.ResizeAtRedraw(cols, 2, pos...)
			s.Write([]byte("\r\x1b[K\r\x1b[A\x1b[K\r$ ")) // the shell goes up a row
			s.PtySized(cols)
		}
		if len(s.prompt.held) == 0 {
			t.Fatalf("%v: no rows are held", sizes)
		}
		// A selection made meanwhile stays where it was made.
		mine := &Pos{}
		*pos[len(pos)-1] = Pos{s.FirstLine(), 3}
		mine, pos, want = pos[len(pos)-1], pos[:len(pos)-1], want[:len(want)-1]
		s.SettleRedraw()
		if got := under(*mine); got != "e" {
			t.Errorf("%v: a new position moved to %+v, %q", sizes, *mine, got)
		}
		for i, p := range pos {
			if want[i] == "o" || want[i] == "$" {
				continue // of the erased row and the prompt
			}
			if got := under(*p); got != want[i] {
				t.Errorf("%v: position %d is on %q at %+v, want %q", sizes, i, got, *p, want[i])
			}
		}
		if got := under(Pos{s.gfx.placements[0].line, 0}); got != imgOn {
			t.Errorf("%v: the image is on the row of %q, want %q", sizes, got, imgOn)
		}
	}
}

// Whatever comes while rows are held, nothing panics, and an image stays in
// the columns that are there.
func TestHeldPositionsRandom(t *testing.T) {
	for seed := range uint64(400) {
		r := rand.New(rand.NewPCG(seed, 327))
		s := NewScreen(5+r.IntN(30), 1+r.IntN(5), &Options{Scrollback: 5 + r.IntN(40)})
		s.SetShellEditing(true)
		s.Write([]byte("\x1b[?2004h$ "))
		var a, b Pos
		for range 30 {
			switch r.IntN(7) {
			case 0, 1:
				s.ResizeAtRedraw(1+r.IntN(40), 1+r.IntN(6), &a, &b)
			case 2:
				s.Write([]byte("\r\x1b[K\r\x1b[A\x1b[K\r$ "))
			case 3:
				s.SettleRedraw()
			case 4:
				a = Pos{s.FirstLine() + r.Int64N(s.LastLine()-s.FirstLine()+1), r.IntN(s.cols)}
			case 5:
				s.Write([]byte("\x1b_Ga=T,i=1,f=32,s=1,v=1,q=2;/////w==\x1b\\"))
			default:
				for i := range r.IntN(5) {
					s.Write(fmt.Appendf(nil, "job %d 漢字 with a text\r\n", i))
				}
			}
			for _, pl := range s.gfx.placements {
				if pl.Col < 0 || pl.Col >= s.cols {
					t.Fatalf("seed %d: an image at column %d of %d", seed, pl.Col, s.cols)
				}
			}
		}
	}
}
