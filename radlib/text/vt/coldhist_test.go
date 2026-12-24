package vt

import (
	"fmt"
	"maps"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// blankOutput prints lines that end in blanks of all kinds, wrap in them,
// or have had cells deleted from a wrapped row: what a width in between
// leaves a trace on.
func blankOutput(rnd *rand.Rand, cols, n int) string {
	var b strings.Builder
	for range n {
		switch rnd.Intn(9) {
		case 0:
			b.WriteString("\r\n")
		case 1, 2:
			fmt.Fprintf(&b, "\x1b[%dm", []int{0, 0, 41, 42, 7, 4}[rnd.Intn(6)])
		case 3, 4:
			b.WriteString(strings.Repeat(" ", rnd.Intn(2*cols)))
		case 5:
			b.WriteString(strings.Repeat("ab ", rnd.Intn(cols)))
		case 6:
			b.WriteString("\x1b[K")
		case 7:
			b.WriteString([]string{"漢", "漢字漢字", "é"}[rnd.Intn(3)])
		case 8:
			fmt.Fprintf(&b, "\x1b[A\x1b[%dG\x1b[%d%c\r\n", rnd.Intn(cols)+1, rnd.Intn(3)+1, "P@"[rnd.Intn(2)])
		}
	}
	return b.String()
}

func compareScreens(t *testing.T, got, want map[string]any, format string, args ...any) {
	t.Helper()
	keys := slices.Sorted(maps.Keys(want))
	slices.SortStableFunc(keys, func(a, b string) int { return len(a) - len(b) })
	for _, k := range keys {
		w := want[k]
		if g := got[k]; !reflect.DeepEqual(g, w) {
			t.Fatalf("%s is\n%v\nwant\n%v\n%s", k, g, w, fmt.Sprintf(format, args...))
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%s: %d things, want %d", fmt.Sprintf(format, args...), len(got), len(want))
	}
}

// Whatever is printed, resized and looked at in whatever order, a history
// that is laid out when it is looked at is the one that was laid out whole
// at every step (#126).
func TestReflowColdIsFullReflow(t *testing.T) {
	defer func() { reflowLater = true }()
	seeds := 800
	if testing.Short() {
		seeds = 200
	}
	cold := 0
	for seed := range seeds {
		rnd := rand.New(rand.NewSource(int64(seed)))
		cols, rows := 2+rnd.Intn(30), 1+rnd.Intn(8)
		limit := []int{5, 40, 300, 3000}[rnd.Intn(4)]
		editing, repaints := rnd.Intn(2) == 0, rnd.Intn(8) == 0
		most := []int{8, 30, 200}[rnd.Intn(3)] // how wide it gets
		var s [2]*Screen
		var track [2][]*Pos
		var log []string
		for i := range s {
			s[i] = NewScreen(cols, rows, &Options{Scrollback: limit})
			s[i].SetShellEditing(editing)
			s[i].SetRepaintsOnResize(repaints)
		}
		both := func(what string, f func(s *Screen, track []*Pos) any) {
			t.Helper()
			log = append(log, what)
			reflowLater = true
			a := f(s[0], track[0])
			reflowLater = false
			b := f(s[1], track[1])
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("seed %d: %s gives\n%v\nwant\n%v\nafter %s", seed, what, a, b, log)
			}
		}
		output := func(n int) {
			out := randomOutput(rnd, cols, rows, n)
			if rnd.Intn(2) == 0 {
				out = blankOutput(rnd, cols, n)
			}
			both(fmt.Sprintf("print %q", out), func(s *Screen, _ []*Pos) any { s.Write([]byte(out)); return nil })
		}
		output(5 + rnd.Intn(300))
		for range 25 {
			switch rnd.Intn(14) {
			case 0, 1, 2:
				output(rnd.Intn(30))
			case 3:
				if rnd.Intn(4) == 0 {
					both("alternate screen", func(s *Screen, _ []*Pos) any { s.Write([]byte("\x1b[?1049h")); return nil })
				} else {
					both("primary screen", func(s *Screen, _ []*Pos) any { s.Write([]byte("\x1b[?1049l")); return nil })
				}
			case 4:
				first, last := s[0].FirstLine(), s[0].LastLine()
				p := Pos{first + rnd.Int63n(last-first+1), rnd.Intn(cols + 2)}
				for i := range s {
					q := p
					track[i] = append(track[i], &q)
				}
			case 5:
				offset := rnd.Intn(s[1].HistoryLen() + 1)
				both(fmt.Sprint("look at ", offset), func(s *Screen, _ []*Pos) any {
					var view [][]Cell
					for y := range rows {
						view = append(view, slices.Clone(s.ViewLine(y, offset)))
					}
					return view
				})
			case 6:
				m, _ := NewMatcher(Query{Text: []string{"line", "ab ab", "漢字", "0"}[rnd.Intn(4)]})
				from, dir := Pos{s[0].FirstLine() + int64(rnd.Intn(50)), 0}, rnd.Intn(2)*2-1
				both("find", func(s *Screen, _ []*Pos) any { mt, ok := s.Find(m, from, dir); return fmt.Sprint(mt, ok) })
			case 7:
				if rnd.Intn(4) == 0 {
					limit = rnd.Intn(400)
					both(fmt.Sprint("scrollback ", limit), func(s *Screen, _ []*Pos) any { s.SetScrollback(limit); return nil })
				} else if n := s[0].HistoryLen(); n > 0 {
					k := int64(rnd.Intn(min(n, 60)) + 1)
					both(fmt.Sprint("drop newest ", k), func(s *Screen, track []*Pos) any { s.dropHistoryFrom(s.hist.total-k, track); return nil })
				}
			case 8:
				rows = 1 + rnd.Intn(12)
				both(fmt.Sprint("rows ", rows), func(s *Screen, track []*Pos) any { s.Resize(cols, rows, track...); return nil })
			default:
				cols, rows = 2+rnd.Intn(most), max(1, rows+rnd.Intn(5)-2)
				if rnd.Intn(20) == 0 {
					cols = 1
				}
				both(fmt.Sprintf("resize %dx%d", cols, rows), func(s *Screen, track []*Pos) any { s.Resize(cols, rows, track...); return nil })
				if s[0].hist.cold != nil {
					cold++
				}
			}
			if rnd.Intn(3) == 0 {
				compareScreens(t, screenState(s[0], track[0]), screenState(s[1], track[1]), "seed %d, %s", seed, log)
			}
		}
		compareScreens(t, screenState(s[0], track[0]), screenState(s[1], track[1]), "seed %d, %s", seed, log)
	}
	if cold < 3*seeds {
		t.Errorf("only %d resizes left rows for later", cold)
	}
}

// The same under a console that paints the screen again after each size,
// with pieces of the repaint that make the screen look for its start in
// the old rows more than once.
func TestRepaintColdIsFullReflow(t *testing.T) {
	defer func() { reflowLater = true }()
	seeds := 300
	if testing.Short() {
		seeds = 60
	}
	cold := 0
	for seed := range seeds {
		rnd := rand.New(rand.NewSource(int64(seed)))
		cols, rows := 2+rnd.Intn(40), 1+rnd.Intn(12)
		c := [2]*console{newConsole(cols, rows), newConsole(cols, rows)}
		var track [2][]*Pos
		both := func(f func(c *console, track []*Pos)) {
			for i := range c {
				reflowLater = i == 0
				f(c[i], track[i])
			}
		}
		print := func(n int) {
			out := blankOutput(rnd, cols, n)
			if rnd.Intn(2) == 0 {
				out = randomOutput(rnd, cols, rows, n)
			}
			both(func(c *console, _ []*Pos) { c.print(out) })
		}
		print(rnd.Intn(300))
		for range 12 {
			first, last := c[0].term.FirstLine(), c[0].term.LastLine()
			p := Pos{first + rnd.Int63n(last-first+1), rnd.Intn(cols)}
			for i := range c {
				q := p
				track[i] = append(track[i], &q)
			}
			if rnd.Intn(4) > 0 {
				cols = 2 + rnd.Intn(60)
			}
			rows = 1 + rnd.Intn(14)
			piece, done := []int{0, 0, 5, 40}[rnd.Intn(4)], rnd.Intn(2) == 0
			both(func(c *console, track []*Pos) {
				c.size(cols, rows, track...)
				c.send(piece)
				if done {
					c.term.RepaintDone()
				}
			})
			if c[0].term.hist.cold != nil {
				cold++
			}
			if rnd.Intn(3) == 0 {
				compareScreens(t, screenState(c[0].term, track[0]), screenState(c[1].term, track[1]), "seed %d", seed)
			}
			print(rnd.Intn(20))
		}
		compareScreens(t, screenState(c[0].term, track[0]), screenState(c[1].term, track[1]), "seed %d", seed)
	}
	if cold < 3*seeds {
		t.Errorf("only %d resizes left rows for later", cold)
	}
}

// What goes through a long history after a change of width has it laid out
// once and not each time.
func TestFindSettlesHistory(t *testing.T) {
	s := NewScreen(40, 5, &Options{Scrollback: 5000})
	for i := range 3000 {
		fmt.Fprintf(s, "line %d\r\n", i)
	}
	s.Resize(30, 5)
	if s.hist.cold == nil {
		t.Fatal("a change of width laid out the whole history")
	}
	m, err := NewMatcher(Query{Text: "line 7"})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := s.Find(m, Pos{Line: s.LastLine()}, -1); !ok || s.hist.cold != nil {
		t.Errorf("found %v, %v, and rows left for later: %v", got, ok, s.hist.cold != nil)
	}
}

// A drag of the side of the window with a long history, three columns a
// step.
func BenchmarkResizeNarrower(b *testing.B) {
	for _, n := range []int{10000, 100000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			s := NewScreen(120, 30, &Options{Scrollback: n})
			for i := range n + 100 {
				fmt.Fprintf(s, "line %d of the output of some program, %s\r\n", i, strings.Repeat("word ", i%30))
			}
			for i := 0; b.Loop(); i++ {
				s.Resize(60+3*(i%30), 30)
			}
		})
	}
}

// Looking through a history that was laid out for a narrower window keeps
// a few rows and not all that were looked at, also when a line that was
// rewritten on the way is longer than any window.
func TestColdRowsKept(t *testing.T) {
	s := NewScreen(100, 30, &Options{Scrollback: 100000})
	fmt.Fprintf(s, "\x1b[44m%s\x1b[K\x1b[m\r\n", strings.Repeat("0123456789", 30000))
	for i := range 20000 {
		fmt.Fprintf(s, "line %d\r\n", i)
	}
	for _, cols := range []int{75, 74} { // the text fills its last row at 75
		s.Resize(cols, 30)
	}
	c := s.hist.cold
	if c == nil {
		t.Fatal("a change of width laid out the whole history")
	}
	for i := range c.src {
		if n := c.src[i].n; n > 1000 {
			t.Fatalf("a source row of %d cells", n)
		}
	}
	for offset := s.HistoryLen(); offset > s.HistoryLen()-1200; offset -= 30 {
		for y := range 30 {
			s.ViewLine(y, offset)
		}
	}
	if s.hist.cold != c {
		t.Fatal("a look at a small part laid out the rest")
	}
	n := 0
	for _, l := range c.w.free {
		n += cap(l)
	}
	if n > 20000 {
		t.Errorf("%d cells kept", n)
	}
}
