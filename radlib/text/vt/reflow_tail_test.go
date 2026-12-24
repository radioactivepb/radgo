package vt

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// randomOutput is what programs and a shell might print on a screen of
// cols by rows: lines of every length, wide characters, colours, erases,
// cursor moves, prompt marks and images.
func randomOutput(rnd *rand.Rand, cols, rows, n int) string {
	var b strings.Builder
	for range n {
		switch rnd.Intn(16) {
		case 0, 1, 2:
			fmt.Fprintf(&b, "line %d\r\n", rnd.Intn(1000))
		case 3, 4:
			b.WriteString(strings.Repeat("0123456789", rnd.Intn(3*cols)/10+1)[:rnd.Intn(10)+1])
			b.WriteString(strings.Repeat("abcdefg ", rnd.Intn(3*cols)/8))
		case 5:
			b.WriteString(strings.Repeat("x", cols)) // exactly to the edge
		case 6:
			for range rnd.Intn(2 * cols) {
				b.WriteString([]string{"漢", "字", "a", "é", "👩‍👩‍👧"}[rnd.Intn(5)])
			}
		case 7:
			fmt.Fprintf(&b, "\x1b[%d;%dm", 40+rnd.Intn(8), 30+rnd.Intn(8))
		case 8:
			b.WriteString("\x1b[m")
		case 9:
			fmt.Fprintf(&b, "\x1b[%d%c", rnd.Intn(3), "KJ"[rnd.Intn(2)])
		case 10:
			fmt.Fprintf(&b, "\x1b[%d;%dH", rnd.Intn(rows)+1, rnd.Intn(cols)+1)
		case 11:
			b.WriteString("\r\n\x1b]133;A\a\x1b[?2004h$ \x1b]133;B\acmd\x1b[?2004l\r\n\x1b]133;C\a")
		case 12:
			fmt.Fprintf(&b, "\r\n\x1b]133;D;%d\a", rnd.Intn(3))
		case 13:
			fmt.Fprintf(&b, "\x1b_Ga=T,f=24,s=1,v=1,c=%d,r=%d;AAAA\x1b\\", rnd.Intn(3)+1, rnd.Intn(4)+1)
		case 14:
			fmt.Fprintf(&b, "\x1b[%d%c", rnd.Intn(4)+1, "PXLM@A"[rnd.Intn(6)])
		case 15:
			b.WriteString("\r\n\x1b[?2004huser@host\r\n$ typed")
		}
	}
	return b.String()
}

// screenState is all of s that a resize touches. Looking at all of the
// history leaves what is cold of it so.
func screenState(s *Screen, track []*Pos) map[string]any {
	if h := s.hist; h.cold != nil {
		c := *h.cold
		c.memo, c.w, c.enc = [len(c.memo)]coldRows{}, reflower{}, history{}
		s.hist.cold, s.hist.slab, s.hist.cache = &c, nil, nil
		defer func() { s.hist = h }()
	}
	m := map[string]any{
		"history": s.hist.n, "total": s.hist.total,
		"cursor": s.cur, "saved": s.primary.saved, "edge": s.lastAtEdge,
		"marks": fmt.Sprint(s.marks), "markInfo": fmt.Sprint(s.markInfo),
		"output": s.output, "input": s.input, "prompt": s.prompt.at, "forCols": s.prompt.forCols,
	}
	if s.outputState == 0 {
		delete(m, "output")
	}
	for i := range s.hist.n {
		m[fmt.Sprint("history row ", i)] = s.hist.at(i)
		m[fmt.Sprint("history row shown ", i)] = append([]Cell(nil), s.hist.get(i)...)
	}
	for y, l := range s.primary.lines {
		m[fmt.Sprint("row ", y)] = append([]Cell(nil), l...)
	}
	for i, p := range s.gfx.placements {
		m[fmt.Sprint("image ", i)] = [2]int64{p.line, int64(p.Col)}
	}
	for i, p := range track {
		m[fmt.Sprint("position ", i)] = *p
	}
	return m
}

// At an unchanged width only the newest line of the history is laid out
// again. The result is that of laying out all of it (#255).
func TestReflowTailIsFullReflow(t *testing.T) {
	defer func() { reflowAll = false }()
	seeds := 1000
	if testing.Short() {
		seeds = 300
	}
	tails := 0
	for seed := range seeds {
		rnd := rand.New(rand.NewSource(int64(seed)))
		cols, rows := 2+rnd.Intn(30), 1+rnd.Intn(8)
		limit := []int{5, 40, 1000}[rnd.Intn(3)]
		var s [2]*Screen
		var track [2][]*Pos
		out := randomOutput(rnd, cols, rows, 5+rnd.Intn(80))
		editing, alt := rnd.Intn(2) == 0, rnd.Intn(8) == 0
		pty := cols + rnd.Intn(3)*rnd.Intn(5)
		for i := range s {
			s[i] = NewScreen(cols, rows, &Options{Scrollback: limit})
			s[i].SetShellEditing(editing)
			s[i].Write([]byte(out))
			if alt {
				s[i].Write([]byte("\x1b[?1049halt"))
			}
			// What an erase or a cursor move left in the history (a wrapped
			// line that goes on in a blank row, say) is laid out once.
			reflowAll = true
			s[i].reflow(cols, rows, nil, nil, nil)
			s[i].ptyCols = pty
		}
		first, last := s[0].FirstLine(), s[0].LastLine()
		for range 6 {
			p := Pos{Line: first + rnd.Int63n(last-first+1), Col: rnd.Intn(cols)}
			for i := range s {
				q := p
				track[i] = append(track[i], &q)
			}
		}
		for i := range s { // one on the cell a wide character left free moves on
			s[i].reflow(cols, rows, track[i], nil, nil)
		}
		for step := range 6 {
			more := randomOutput(rnd, cols, rows, rnd.Intn(2)*rnd.Intn(3))
			tell := rnd.Intn(4) == 0
			rows = max(rows+rnd.Intn(8)-2, 1)
			for i := range s {
				reflowAll = true
				if more != "" {
					s[i].Write([]byte(more))
					for n := range s[i].hist.n { // no row decoded before the last resize is left
						if g, w := s[i].hist.get(n), s[i].hist.at(n); !slices.Equal(g, w) {
							t.Fatalf("seed %d, step %d: history row %d is shown as\n%v\nand is\n%v", seed, step, n, g, w)
						}
					}
					s[i].reflow(s[i].cols, s[i].rows, track[i], nil, nil)
				}
				reflowAll = i == 1
				if i == 0 && s[i].hist.tailStart(tailMax) > 0 {
					tails++
				}
				if tell {
					s[i].PtySized(cols, track[i]...)
				}
				s[i].Resize(cols, rows, track[i]...)
			}
			got, want := screenState(s[0], track[0]), screenState(s[1], track[1])
			for k, w := range want {
				if g := got[k]; !reflect.DeepEqual(g, w) {
					t.Fatalf("seed %d, step %d, to %dx%d, editing %v, alternate %v: %s is\n%v\nwant\n%v", seed, step, cols, rows, editing, alt, k, g, w)
				}
			}
			if len(got) != len(want) {
				t.Fatalf("seed %d, step %d: %d things, want %d", seed, step, len(got), len(want))
			}
		}
	}
	if tails < seeds {
		t.Errorf("only %d resizes left some of the history alone", tails)
	}
}

// One line with more rows in the history than tailStart goes back over:
// the rows keep their places and come back to a taller screen.
func TestReflowTailLongLine(t *testing.T) {
	s := NewScreen(10, 4, &Options{Scrollback: 10000})
	var b strings.Builder
	for i := range 3 * tailMax {
		fmt.Fprintf(&b, "%09d.", i)
	}
	s.Write([]byte("start\r\n" + b.String()))
	want := strings.Join(logicalLines(s), "\n")
	n := s.HistoryLen()
	for rows := 5; rows < 40; rows++ {
		s.Resize(10, rows)
		if got := strings.Join(logicalLines(s), "\n"); got != want {
			t.Fatalf("%d rows: the text has changed", rows)
		}
		if s.HistoryLen() != n-rows+4 {
			t.Fatalf("%d rows: %d lines in the history, want %d", rows, s.HistoryLen(), n-rows+4)
		}
		checkGrid(t, s)
	}
	s.Resize(25, 10)
	if got := strings.Join(logicalLines(s), "\n"); got != want {
		t.Error("25 columns: the text has changed")
	}
}

// A drag of the lower window edge, a row at a time, with a long history.
func BenchmarkResizeTaller(b *testing.B) {
	for _, n := range []int{10000, 100000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			s := NewScreen(120, 30, &Options{Scrollback: n})
			for i := range n + 100 {
				fmt.Fprintf(s, "line %d of the output of some program, about sixty characters\r\n", i)
			}
			for i := 0; b.Loop(); i++ {
				s.Resize(120, 31+i%40)
			}
		})
	}
}

// The newest history row comes back to the screen when what it goes on in
// has changed, and can change with it. Once it is in the history again it
// is shown as it is then, not as it was decoded before.
func TestReflowTailRowShownAnew(t *testing.T) {
	s := NewScreen(3, 3, &Options{Scrollback: 100})
	s.Write([]byte("1\r\n2\r\nab漢\r\n3\r\n4"))
	last := s.HistoryLen() - 1
	if got := s.hist.get(last); !isSpacer(got[2]) {
		t.Fatalf("the newest history row is %v, want one that ends in a spacer", got)
	}
	s.Write([]byte("\x1b[Hxy\x1b[K\x1b[J")) // over the wide character, and nothing below
	s.Resize(3, 5)
	if got := s.Text(Pos{Line: int64(last)}, Pos{Line: int64(last) + 1, Col: 2}); got != "abxy" {
		t.Errorf("got %q, want %q", got, "abxy")
	}
	s.Write([]byte("\x1b[5;1H\n\n")) // the row is in the history again
	if got := s.hist.get(last); got[2].Rune != 'x' {
		t.Errorf("the row is shown as %v", got)
	}
}
