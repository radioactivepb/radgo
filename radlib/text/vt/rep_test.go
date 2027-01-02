package vt

import (
	"fmt"
	"math/rand"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// repPair is a screen whose REP counts rows, and one that prints every
// character. They must stay the same, whatever comes in.
type repPair struct {
	quick, plain *Screen
	in           []string // what has been done, for the report
}

func newRepPair(cols, rows, scrollback int) *repPair {
	mk := func() *Screen {
		return NewScreen(cols, rows, &Options{Scrollback: scrollback, OnReply: func([]byte) {}, TextSizing: true, MaxImageBytes: fuzzImageBytes})
	}
	return &repPair{quick: mk(), plain: mk(), in: []string{fmt.Sprintf("%dx%d, %d", cols, rows, scrollback)}}
}

func (p *repPair) both(what string, f func(*Screen)) {
	p.in = append(p.in, what)
	f(p.quick)
	fastPath = false
	defer func() { fastPath = true }()
	f(p.plain)
}

func (p *repPair) write(in string) {
	p.both(strconv.Quote(in), func(s *Screen) { s.Write([]byte(in)) })
}

func (p *repPair) check(t *testing.T) {
	t.Helper()
	a, b := p.quick, p.plain
	differ := func(what string, x, y any) {
		t.Helper()
		if !reflect.DeepEqual(x, y) {
			t.Fatalf("%s differs: %v, printing gives %v\nafter %s", what, x, y, strings.Join(p.in, " "))
		}
	}
	differ("cursor", a.cur, b.cur)
	differ("history length", a.hist.n, b.hist.n)
	differ("history total", a.hist.total, b.hist.total)
	differ("state", []any{a.lastRune, a.lastCell, a.lastAtEdge, a.gb, a.scrolled, a.shift},
		[]any{b.lastRune, b.lastCell, b.lastAtEdge, b.gb, b.scrolled, b.shift})
	differ("dirty rows", a.dirty, b.dirty)
	for name, g := range map[string][2]*buffer{"main": {a.primary, b.primary}, "alternate": {a.alt, b.alt}} {
		for y := range g[0].lines {
			if !sameCells(g[0].lines[y], g[1].lines[y]) {
				differ(fmt.Sprintf("row %d of the %s screen", y, name), g[0].lines[y], g[1].lines[y])
			}
		}
	}
	for i := range a.hist.n {
		if x, y := a.hist.get(i), b.hist.get(i); !sameCells(x, y) {
			differ(fmt.Sprintf("history line %d of %d", i, a.hist.n), x, y)
		}
	}
	differ("marks", a.marks, b.marks)
	differ("clusters", a.clusters.text, b.clusters.text)
	places := func(s *Screen) (out []string) {
		s.dropScrolledOff()
		for _, v := range s.gfx.placements {
			out = append(out, fmt.Sprint(v.line, v.Col, v.Cols, v.Rows, v.alt))
		}
		return out
	}
	differ("images", places(a), places(b))
}

var repChars = []string{
	"x", " ", "q", "_", "é", "─", "漢", "字", "\U0001F600", "e\u0301", "漢\u0301",
	"\U0001F1E9", "\U0001F1E9\U0001F1EA", "\u1100", "\u0d4e", "\U0001F3FD", "\U0001F468\u200d\U0001F469", "क",
}

func repCount(r *rand.Rand, cols, rows int) int {
	switch r.Intn(8) {
	case 0:
		return r.Intn(4)
	case 1:
		return cols + r.Intn(5) - 2
	case 2, 3:
		return r.Intn(3 * cols)
	case 4, 5:
		return r.Intn(2*cols*rows + 10)
	case 6:
		return cols*(rows+r.Intn(40)) + r.Intn(cols+1)
	}
	if r.Intn(4) == 0 {
		return 65535
	}
	return r.Intn(5000)
}

// One REP over every screen size, with each thing that changes where text
// goes, from the start, middle and end of rows.
func TestRepeatMatchesPrinting(t *testing.T) {
	setups := []string{
		"", "\x1b[4h", "\x1b[?7l", "\x1b[4h\x1b[?7l", "\x1b[?2027h", "\x1b[?2027h\x1b[4h", "\x1b[?2027h\x1b[?7l",
		"\x1b[2;4r", "\x1b[1;3r", "\x1b[3;9r", "\x1b[?69h\x1b[2;5s", "\x1b[?69h\x1b[1;4s", "\x1b[?69h\x1b[3;99s",
		"\x1b[?69h\x1b[2;4r\x1b[2;3s", "\x1b[?69h\x1b[1;3r\x1b[2;6s\x1b[4h", "\x1b[?69h\x1b[2;6s\x1b[?7l",
		"\x1b[?1049h", "\x1b[?1049h\x1b[2;4r", "\x1b[?1049h\x1b[?69h\x1b[2;4s", "\x1b(0", "\x1b)0\x0e", "\x1b*0\x1bN",
		"\x1b[41m", "\x1b]8;;http://x\x07\x1b[1;32m",
	}
	r := rand.New(rand.NewSource(1))
	for _, cols := range []int{1, 2, 3, 4, 5, 6, 7, 10, 13} {
		for _, rows := range []int{1, 2, 3, 5, 8} {
			for _, setup := range setups {
				for range 3 {
					p := newRepPair(cols, rows, []int{0, 3, 50, 2000}[r.Intn(4)])
					// Old output, in part the same as what comes.
					ch := repChars[r.Intn(len(repChars))]
					for range r.Intn(2 * rows) {
						p.write([]string{"ab漢cd\r\n", strings.Repeat(ch, r.Intn(2*cols)) + "\r\n", "\x1b[44m0123456789\x1b[m"}[r.Intn(3)])
					}
					p.write(setup)
					if r.Intn(4) == 0 {
						p.both("SetAmbiguousWide", func(s *Screen) { s.SetAmbiguousWide(true) })
					}
					p.write(fmt.Sprintf("\x1b[%d;%dH", 1+r.Intn(rows), 1+r.Intn(cols)))
					p.write(ch)
					p.write("\x1b[" + strconv.Itoa(repCount(r, cols, rows)) + "b")
					p.check(t)
					// Again, on the screen it left.
					p.both("ClearDirty", (*Screen).ClearDirty)
					if r.Intn(2) == 0 {
						p.write(fmt.Sprintf("\x1b[%d;%dH", 1+r.Intn(rows), 1+r.Intn(cols)))
					}
					p.write("\x1b[" + strconv.Itoa(repCount(r, cols, rows)) + "b")
					p.check(t)
				}
			}
		}
	}
}

// REP among everything else that moves, erases and changes modes.
func TestRepeatRandom(t *testing.T) {
	pieces := []string{
		"hello ", "日本", "\r", "\n", "\r\n", "\b", "\t", "\x1b[4h", "\x1b[4l", "\x1b[?7l", "\x1b[?7h",
		"\x1b[?2027h", "\x1b[?2027l", "\x1b[?69h", "\x1b[?69l", "\x1b[2;5s", "\x1b[3;9s", "\x1b[2;4r", "\x1b[r", "\x1b[?6h", "\x1b[?6l",
		"\x1b[?1049h", "\x1b[?1049l", "\x1b(0", "\x1b(B", "\x1b[31;42m", "\x1b[m", "\x1b]8;;http://x\x07", "\x1b]8;;\x07",
		"\x1b[2@", "\x1b[3P", "\x1b[L", "\x1b[2M", "\x1b[S", "\x1b[2T", "\x1b[2X", "\x1b[K", "\x1b[1K", "\x1b[J", "\x1b[2J", "\x1b[3J",
		"\x1bM", "\x1bD", "\x1b6", "\x1b9", "\x1b7", "\x1b8", "\x1b#8", "\x1bc", "\x1b[!p",
		"\x1b]133;A\x07$ ", "\x1b]133;B\x07", "\x1b]133;C\x07", "\x1b]133;D;0\x07", "\x1b[?2004h",
		"\x1b]66;s=2;A\x07", "\x1b]66;s=3:w=2;bc\x07", "\x1b]66;w=2;d\x07",
		"\x1b_Ga=T,f=24,s=1,v=1,c=2,r=2,C=1;AAAA\x1b\\", "\x1b_Ga=T,f=24,s=1,v=1,c=3,r=30;AAAA\x1b\\",
	}
	for seed := range int64(1500) {
		r := rand.New(rand.NewSource(seed))
		cols, rows := 1+r.Intn(16), 1+r.Intn(7)
		if seed%10 == 0 {
			cols, rows = 40+r.Intn(60), 10+r.Intn(20)
		}
		p := newRepPair(cols, rows, []int{0, 1, 7, 100, 1000}[r.Intn(5)])
		p.in = append(p.in, fmt.Sprint("seed", seed))
		ch := repChars[r.Intn(len(repChars))]
		sized, images := r.Intn(4) == 0, r.Intn(4) == 0
		if r.Intn(8) == 0 { // a pseudo console, which repaints after a resize
			p.both("SetRepaintsOnResize", func(s *Screen) { s.SetRepaintsOnResize(true) })
		}
		if shell := ShellKind(r.Intn(3)); shell != ShellOther {
			p.both(fmt.Sprintf("SetShell(%d)", shell), func(s *Screen) { s.SetShell(shell) })
		}
		if r.Intn(4) == 0 {
			p.both("SetAmbiguousWide", func(s *Screen) { s.SetAmbiguousWide(true) })
		}
		for range 5 + r.Intn(40) {
			switch r.Intn(12) {
			case 0, 1, 2, 3:
				p.write("\x1b[" + strconv.Itoa(repCount(r, cols, rows)) + "b")
			case 4:
				p.write(ch)
			case 5:
				p.write(repChars[r.Intn(len(repChars))])
			case 6:
				p.write(fmt.Sprintf("\x1b[%d;%dH", 1+r.Intn(rows), 1+r.Intn(cols)))
			case 7:
				w, h := 1+r.Intn(16), 1+r.Intn(7)
				switch r.Intn(8) {
				case 0:
					p.both(fmt.Sprintf("Resize(%d,%d)", w, h), func(s *Screen) { s.Resize(w, h) })
					cols, rows = w, h
				case 1:
					p.both(fmt.Sprintf("ResizeAtRedraw(%d,%d)", w, h), func(s *Screen) { s.ResizeAtRedraw(w, h) })
					p.write([]string{"\x1b[?25l\x1b[H", "\r\x1b[J", "\x1b[H", "\r"}[r.Intn(4)])
					cols, rows = p.quick.Size()
				case 2:
					p.both(fmt.Sprintf("PtySized(%d)", w), func(s *Screen) { s.PtySized(w) })
				case 3:
					p.both("RepaintDone", (*Screen).RepaintDone)
				default:
					p.both("ClearDirty", (*Screen).ClearDirty)
				}
			default:
				in := pieces[r.Intn(len(pieces))]
				if !sized && strings.HasPrefix(in, "\x1b]66") || !images && strings.HasPrefix(in, "\x1b_G") {
					continue
				}
				p.write(in)
			}
			p.check(t)
		}
	}
}

// A wider screen lays the history out again only as it is read; REP can put
// lines after it before that.
func TestRepeatAfterReflow(t *testing.T) {
	for _, limit := range []int{40, 500, 3000} {
		p := newRepPair(20, 5, limit)
		for i := range 2000 {
			p.write(fmt.Sprintf("line %d of some output that wraps\r\n", i))
		}
		p.both("Resize(13,5)", func(s *Screen) { s.Resize(13, 5) })
		if limit > 1000 && p.quick.hist.cold == nil {
			t.Fatal("all of the history is laid out")
		}
		for _, n := range []int{100, 700, 65535} {
			p.write("x\x1b[" + strconv.Itoa(n) + "b")
			p.check(t)
		}
	}
}

// The images that scroll are moved as far as by printing.
func TestRepeatImages(t *testing.T) {
	img := func(rows int) string {
		return "\x1b_Ga=T,f=24,s=1,v=1,c=2,C=1,r=" + strconv.Itoa(rows) + ";AAAA\x1b\\"
	}
	for _, setup := range []string{"", "\x1b[1;4r", "\x1b[2;5r", "\x1b[?1049h", "\x1b[?69h\x1b[1;6s", "\x1b[?69h\x1b[2;5r\x1b[2;8s", "\x1b[?1049h\x1b[3;5r"} {
		for _, at := range []string{"1;1", "3;2", "6;3", "8;9"} {
			for _, rows := range []int{1, 3, 40} {
				for _, n := range []int{25, 90, 500, 5000} {
					p := newRepPair(10, 8, 100)
					p.write(setup + "\x1b[" + at + "H" + img(rows) + "\x1b[2;1Ha\x1b[" + strconv.Itoa(n) + "b")
					p.check(t)
				}
			}
		}
	}
}

// 4 KB of REP took up to 2.6 s (issue 555).
func TestRepeatTime(t *testing.T) {
	for _, c := range repCases {
		s := NewScreen(c.cols, 50, &Options{Scrollback: 10000, TextSizing: true})
		s.Write([]byte(c.pre))
		b := []byte(strings.Repeat(c.rep, 4096/len(c.rep)))
		start := time.Now()
		s.Write(b)
		if d := time.Since(start); d > Slowly(500*time.Millisecond) {
			t.Errorf("%s: took %v", c.name, d)
		}
	}
}

// Between margins every row that scrolls copies the region: a large one with
// old rows in it, or a screen that changes with each REP, took seconds too.
func TestRepeatTimeWideMargins(t *testing.T) {
	s := NewScreen(500, 150, nil)
	s.Write([]byte("\x1b[?69h\x1b[1;499sx"))
	b := []byte(strings.Repeat("\x1b[7m\x1b[65535b\x1b[m\x1b[65535b", 200))
	start := time.Now()
	s.Write(b)
	if d := time.Since(start); d > Slowly(1500*time.Millisecond) {
		t.Errorf("took %v", d)
	}
}

// Rows of different text between margins, with blocks of another size
// outside of them, across them and inside.
func TestRepeatMarginsOldRows(t *testing.T) {
	for _, block := range []string{"", "\x1b[%d;9H\x1b]66;w=2;d\x07", "\x1b[%d;9H\x1b]66;s=2;d\x07", "\x1b[%d;6H\x1b]66;s=2:w=2;d\x07", "\x1b[%d;4H\x1b]66;s=2;d\x07"} {
		for _, region := range []string{"", "\x1b[2;7r", "\x1b[1;6r"} {
			for _, mode := range []string{"", "\x1b[4h"} {
				for _, ch := range []string{"x", "漢"} {
					for n := 1; n < 60; n++ {
						p := newRepPair(12, 8, 20)
						for y := 1; y <= 8; y++ {
							p.write(fmt.Sprintf("\x1b[%d;1Hrow %d 漢字ab", y, y))
						}
						if block != "" {
							p.write(fmt.Sprintf(block, 3) + fmt.Sprintf(block, 6))
						}
						p.write(region + "\x1b[?69h\x1b[3;7s" + mode + "\x1b[6;4H" + ch)
						p.both("ClearDirty", (*Screen).ClearDirty)
						p.write("\x1b[" + strconv.Itoa(n) + "b")
						p.check(t)
					}
				}
			}
		}
	}
}

var repCases = []struct {
	name     string
	cols     int
	pre, rep string
}{
	{"narrow", 200, "x", "\x1b[65535b"},
	{"wide", 200, "漢", "\x1b[65535b"},
	{"insert", 200, "\x1b[4hx", "\x1b[65535b"},
	{"insert wide", 200, "\x1b[4h漢", "\x1b[65535b"},
	{"two columns", 2, "漢", "\x1b[65535b"},
	{"margins", 200, "\x1b[?69h\x1b[2;3s\x1b[2;3Ha", "\x1b[65535b"},
	{"margins beside sized text", 200, "\x1b[50;9H\x1b]66;w=2;d\x07\x1b[?69h\x1b[2;3s\x1b[50;2Ha", "\x1b[65535b"},
	{"alternate screen", 200, "\x1b[?1049hx", "\x1b[65535b"},
	{"no autowrap", 200, "\x1b[?7lx", "\x1b[65535b"},
	{"flags", 200, "\x1b[?2027h\U0001F1E9", "\x1b[65535b"},
	{"joining", 200, "\x1b[?2027h\u1100", "\x1b[65535b"},
	{"from home", 200, "x", "\x1b[H\x1b[65535b"},
	{"another character", 200, "", "x\x1b[65535by\x1b[65535b"},
	{"short", 200, "x", "\x1b[20b"},
}

// Each is 4 KB of output.
func BenchmarkRepeat(b *testing.B) {
	for _, c := range repCases {
		b.Run(c.name, func(b *testing.B) {
			s := NewScreen(c.cols, 50, &Options{Scrollback: 10000, TextSizing: true})
			s.Write([]byte(c.pre))
			d := []byte(strings.Repeat(c.rep, 4096/len(c.rep)))
			b.SetBytes(int64(len(d)))
			for b.Loop() {
				s.Write(d)
			}
		})
	}
}

// A block of another size stays where it is while the row under it is
// printed over and over.
func TestRepeatBesideSizedText(t *testing.T) {
	for _, mode := range []string{"", "\x1b[4h", "\x1b[?7l"} {
		for _, at := range []string{"6;1", "6;3", "6;9", "3;1"} {
			p := newRepPair(12, 6, 20)
			p.write("\x1b[6;5H\x1b]66;w=3;ab\x07\x1b[3;5H\x1b]66;s=2;c\x07\x1b[1;4r" + mode + "\x1b[" + at + "H")
			for _, n := range []int{3, 40, 5000} {
				p.write("x\x1b[" + strconv.Itoa(n) + "b")
				p.check(t)
			}
		}
	}
}

// The widths a line editor counts, also none, and a table of clusters with no
// room for a flag.
func TestRepeatOddWidths(t *testing.T) {
	for _, w := range []int{0, 1, 2} {
		p := newRepPair(9, 4, 30)
		p.both("editor", func(s *Screen) { s.editorWidth = func(rune) int { return w } })
		p.write("\x1b]133;A\x07é\x1b[500b")
		p.check(t)
	}
	defer func(old int) { maxClusters = old }(maxClusters)
	maxClusters = 1
	p := newRepPair(9, 4, 30)
	p.write("\x1b[?2027he\u0301\u0302 \U0001F1E9\x1b[500b")
	p.check(t)
}

// Characters that find the table of clusters full join again once enough of
// them have asked for room (see refill), also when REP prints them.
func TestRepeatFullTable(t *testing.T) {
	defer func(old int) { maxClusters = old }(maxClusters)
	maxClusters = 160
	for _, ch := range []string{"\u0d4e", "\U0001F1E9"} {
		for _, n := range []int{10, 50, 300, 5000} {
			p := newRepPair(20, 10, 0)
			fill := "\x1b[?2027h"
			for i := range maxClusters {
				fill += string(rune('a'+i%26)) + string(rune(0x316+i/26)) + "\u0338"
			}
			p.write(fill + ch + ch + ch + "\x1b[2J\x1b[H" + ch)
			for range 3 {
				p.write("\x1b[" + strconv.Itoa(n) + "b")
				p.check(t)
				if a, b := p.quick.clusters.wait, p.plain.clusters.wait; a != b {
					t.Fatalf("%q, %d times: %d misses to wait for, printing gives %d", ch, n, a, b)
				}
			}
		}
	}
}
