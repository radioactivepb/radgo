package live

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// dragProg is a program that keeps a prompt and typed text in a Region,
// as the line editor does. Its output waits in buf until the test hands
// it to the terminal.
type dragProg struct {
	r      *Region
	buf    bytes.Buffer
	prompt string // may hold line feeds
	text   string
	pos    int // the cursor, in runes of text
	tm     *simTerm
	edge   bool // see dragResult.edge
}

// render draws the prompt and text, as the line editor does: not while
// the terminal is being resized.
func (p *dragProg) render() {
	if p.r.Resizing() && !(p.r.Live && p.r.Parked()) {
		return
	}
	if p.tm.edge && p.r.moved {
		p.edge = true
	}
	cols := p.r.Cols()
	var rows []string
	var cont []bool
	add := func(cut []string) {
		for i := range cut {
			cont = append(cont, i+1 < len(cut))
		}
		rows = append(rows, cut...)
	}
	lines := strings.Split(p.prompt, "\n")
	for _, l := range lines[:len(lines)-1] {
		add(ansi.Rows(l, cols, ansi.Runes))
	}
	last := lines[len(lines)-1]
	tr := []rune(p.text)
	all := ansi.Rows(last+p.text, cols, ansi.Runes)
	c := ansi.Rows(last+string(tr[:p.pos]), cols, ansi.Runes)
	crow, ccol := len(rows)+len(c)-1, ansi.Width(c[len(c)-1], ansi.Runes)
	if ccol >= cols {
		crow, ccol = crow+1, 0
		if crow >= len(rows)+len(all) {
			all = append(all, "")
		}
	}
	add(all)
	p.r.Draw(rows, cont, crow, ccol)
}

// regionCells counts the cells of s that are a prompt's or typed text:
// letters, the prompt mark and wide characters. Output lines hold only
// digits and '#'.
func regionCells(s string) (n, marks int) {
	for _, r := range s {
		switch {
		case r == '»':
			marks++
			n++
		case r >= 'a' && r <= 'z', wideRune(r):
			n++
		}
	}
	return n, marks
}

func outputCells(rows []string) string {
	var b strings.Builder
	for _, row := range rows {
		for _, r := range row {
			if r >= '0' && r <= '9' || r == '#' {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

type dragResult struct {
	marks   int  // prompt marks on the screen and in the scrollback
	stale   int  // cells of old prompts and text
	lostOut bool // output above the prompt was erased
	blank   int  // longest run of blank rows above the last text
	// tight: at some size the window had fewer rows than the region
	// (and one more), so part of the region may have scrolled away,
	// where nothing can erase it.
	tight bool
	// raced: the size changed while output of the program was on its
	// way, or the program drew before it heard of the last size.
	raced bool
	// edge: the program drew after a reflow that left the cursor just
	// after text that filled its row, on a terminal that moves it to
	// the next row then. The region takes it to be on the text's row,
	// as on other terminals, and one row of the old drawing stays.
	edge bool
	log  string
}

// drag runs one random drag: some output, a prompt with typed text,
// then size changes that the program hears of late and that go on while
// its output is on the way.
func drag(seed uint64, opt simOpt, busy bool) dragResult {
	rng := rand.New(rand.NewPCG(seed, 105))
	// A quiet drag keeps the window at sizes people use. A busy one
	// may also make it tiny.
	minW, minH := 12, 6
	if busy {
		minW, minH = 4, 2
	}
	w, h := 20+rng.IntN(80), 6+rng.IntN(30)
	tm := newSimTerm(w, h, opt)
	twin := newSimTerm(w, h, opt) // the same terminal without the program
	var log strings.Builder
	fmt.Fprintf(&log, "seed %d, %v, %dx%d\n", seed, opt, w, h)
	for i := range 3 + rng.IntN(40) {
		line := fmt.Sprintf("#%03d", i) + strings.Repeat("0", rng.IntN(2*w)*rng.IntN(2)) + "\r\n"
		tm.Write([]byte(line))
		twin.Write([]byte(line))
	}
	p := &dragProg{prompt: "»» ", tm: tm}
	if rng.IntN(3) == 0 {
		p.prompt = "status of things\n»» "
	}
	var text []rune
	for range rng.IntN(4) * rng.IntN(60) {
		if rng.IntN(12) == 0 {
			text = append(text, '漢')
		} else {
			text = append(text, rune('a'+rng.IntN(26)))
		}
	}
	p.text, p.pos = string(text), len(text)
	if rng.IntN(4) == 0 {
		p.pos = rng.IntN(len(text) + 1)
	}
	p.r = New(&p.buf, w, h, ansi.Runes)
	p.r.noReflow, p.r.late = !opt.reflow, false
	if !busy || rng.IntN(2) == 0 {
		// The program can ask for the size. If not, it only knows
		// the last size it heard of (as under tmux, which tells late).
		p.r.Size = func() (int, int, bool) { return tm.w, tm.h, true }
	} else {
		p.r.late = true
	}
	res := dragResult{}
	room := func() {
		n := strings.Count(p.prompt, "\n") + len(ansi.Rows("»» "+p.text, w, ansi.Runes)) + 1
		// A terminal that does not reflow keeps the rows as drawn
		// for another width.
		if h < n || !opt.reflow && h < len(p.r.rows) {
			res.tight = true
		}
	}
	room()
	deliver := func() {
		b := p.buf.Bytes()
		if len(b) == 0 {
			return
		}
		fmt.Fprintf(&log, "  terminal %dx%d, cursor %d,%d top %d, gets %q\n", tm.w, tm.h, tm.x, tm.y, tm.top, b)
		before := tm.text()
		bx, by, bt := tm.x, tm.y, tm.top
		tm.Write(b)
		if !res.lostOut && outputCells(tm.text()) != outputCells(twin.text()) {
			res.lostOut = true
			fmt.Fprintf(&log, "  OUTPUT LOST by %q\n  at %dx%d top %d cursor %d,%d, region %q at %d up %d, screen before:\n%s\n", b, tm.w, tm.h, bt, bx, by, p.r.rows, p.r.at, p.r.up, strings.Join(before[max(0, by-12):], "\n"))
		}
		p.buf.Reset()
	}
	p.render()
	deliver()

	hear := func() {
		if p.r.Resize(w, h) {
			fmt.Fprintf(&log, "  program hears %dx%d\n", w, h)
		}
	}
	resize := func() {
		tm.Resize(w, h)
		twin.Resize(w, h)
		fmt.Fprintf(&log, "  resize %dx%d\n", w, h)
		room()
		if p.buf.Len() > 0 {
			res.raced = true // output is on its way
		}
	}
	// The drag: a few moves, each mostly in one direction and a few
	// cells a step, with a pause after each.
	for range 1 + rng.IntN(4) {
		dw, dh := rng.IntN(7)-3, rng.IntN(5)-2
		for range 2 + rng.IntN(25) {
			w = min(max(w+dw+rng.IntN(3)-1, minW), 140)
			h = min(max(h+dh+rng.IntN(3)-1, minH), 50)
			resize()
			if rng.IntN(4) > 0 {
				hear()
			}
			if rng.IntN(3) == 0 {
				deliver()
			}
			if busy && rng.IntN(6) == 0 {
				// A key or output above during the drag. The
				// program may not have heard of the last size.
				fmt.Fprintf(&log, "  key or output\n")
				if tm.w != p.r.cols || tm.h != p.r.height {
					res.raced = true
				}
				if rng.IntN(2) == 0 {
					line := fmt.Sprintf("#9%02d", rng.IntN(100))
					if tm.edge && p.r.moved {
						p.edge = true
					}
					p.r.WriteAbove([]byte(line))
					twinAbove(twin, line)
				} else {
					p.text += "k"
					if p.pos == len([]rune(p.text))-1 {
						p.pos++
					}
					p.render()
				}
			}
		}
		// The pause: the program hears the last size and, a moment
		// later, settles and draws.
		deliver()
		hear()
		if !p.r.Settle() && !p.r.Settle() {
			panic("Settle: false twice at one size")
		}
		p.render()
		if busy && rng.IntN(10) == 0 {
			// The drag went on at just that moment.
			w, h = step(rng, w, h)
			resize()
		}
		deliver()
	}
	hear()
	if !p.r.Settle() && !p.r.Settle() {
		panic("Settle: false twice at one size")
	}
	p.render()
	deliver()

	rows := tm.text()
	res.edge = p.edge
	cells := 0
	run := 0
	last := len(rows) - 1
	for last > 0 && rows[last] == "" {
		last--
	}
	for _, row := range rows[:last+1] {
		n, m := regionCells(row)
		cells += n
		res.marks += m
		if row == "" {
			run++
			res.blank = max(res.blank, run)
		} else {
			run = 0
		}
	}
	want, wantMarks := regionCells(strings.Join(p.r.rows, ""))
	res.stale = cells - want
	res.marks -= wantMarks
	res.lostOut = res.lostOut || outputCells(rows) != outputCells(twin.text())
	fmt.Fprintf(&log, "screen %dx%d top %d cursor %d,%d:\n%s\n", tm.w, tm.h, tm.top, tm.x, tm.y, strings.Join(rows, "\n"))
	res.log = log.String()
	return res
}

// twinAbove writes a line of output to the terminal that has no
// region: where its cursor is, at the end of the output.
func twinAbove(t *simTerm, line string) { t.Write([]byte(line + "\r\n")) }

func step(rng *rand.Rand, w, h int) (int, int) {
	return min(max(w+rng.IntN(7)-3, 4), 140), min(max(h+rng.IntN(5)-2, 2), 50)
}

var simOpts = []simOpt{
	{reflow: true, pull: true}, {reflow: true, pull: true, nextRow: true},
	{reflow: true}, {reflow: true, nextRow: true},
	{pull: true}, {},
}

// TestDragQuiet drags the window about while a prompt with typed text
// waits, on every kind of terminal, and checks what is left when the
// drag ends: one prompt, no copies of it, the output above it whole and
// no blank rows added (#105).
func TestDragQuiet(t *testing.T) {
	n := uint64(4000)
	if testing.Short() {
		n = 500
	}
	for _, opt := range simOpts {
		// Each kind of terminal on a processor of its own: the drags
		// share nothing.
		t.Run(fmt.Sprintf("%+v", opt), func(t *testing.T) {
			t.Parallel()
			tight, edge := 0, 0
			for seed := range n {
				r := drag(seed, opt, false)
				if r.raced {
					t.Fatalf("seed %d: a quiet drag raced", seed)
				}
				if r.tight {
					tight++
				}
				if r.edge {
					edge++
				}
				if r.lostOut || !r.tight && !r.edge && (r.marks != 0 || r.stale != 0 || r.blank > 0) {
					t.Fatalf("seed %d: %d stale prompts, %d stale cells, output erased: %v, %d blank rows\n%s", seed, r.marks/2, r.stale, r.lostOut, r.blank, r.log)
				}
			}
			t.Logf("%d drags; not checked for copies: %d that made the window shorter than the region, %d with the cursor at the edge", n, tight, edge)
			if tight+edge > int(n)/4 {
				t.Error("too few drags were checked")
			}
		})
	}
}

func (r dragResult) bad() bool { return r.marks != 0 || r.stale != 0 || r.lostOut || r.blank > 3 }

func TestDragStats(t *testing.T) {
	if os.Getenv("LIVE_DRAG_STATS") == "" {
		t.Skip("set LIVE_DRAG_STATS=1 to print what busy drags leave behind")
	}
	for _, opt := range simOpts {
		const n = 3000
		type stat struct{ n, bad, marks, stale, lost, blank int }
		var st [3]stat
		for seed := range uint64(n) {
			r := drag(seed, opt, true)
			k := 0
			if r.raced {
				k = 1
			}
			if r.tight {
				k = 2
			}
			s := &st[k]
			s.n++
			if r.bad() {
				s.bad++
			}
			s.marks += r.marks / 2
			if r.stale != 0 {
				s.stale++
			}
			if r.lostOut {
				s.lost++
			}
			s.blank = max(s.blank, r.blank)
		}
		for k, s := range st {
			t.Logf("%-22v %-6s bad %4d/%4d: %d stale prompts, %d runs with stale cells, %d runs that erased output, longest blank run %d", opt, []string{"calm", "raced", "tight"}[k], s.bad, s.n, s.marks, s.stale, s.lost, s.blank)
		}
	}
}
