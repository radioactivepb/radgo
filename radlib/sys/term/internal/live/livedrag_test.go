package live

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// chunks keeps each write of the program apart: the terminal takes one at a
// size, and another size may come between two.
type chunks struct{ w [][]byte }

func (c *chunks) Write(p []byte) (int, error) {
	c.w = append(c.w, bytes.Clone(p))
	return len(p), nil
}

// liveDrag is drag for a Live region: the window changes size while the
// program's writes and the terminal's answers are on their way, and keys
// are typed. It counts the draws made before the size had settled.
func liveDrag(seed uint64, opt simOpt) (res dragResult, draws int) {
	rng := rand.New(rand.NewPCG(seed, 118))
	w, h := 20+rng.IntN(80), 8+rng.IntN(30)
	tm := newSimTerm(w, h, opt)
	twin := newSimTerm(w, h, opt)
	var log strings.Builder
	fmt.Fprintf(&log, "seed %d, %v, %dx%d\n", seed, opt, w, h)
	for i := range 3 + rng.IntN(40) {
		line := fmt.Sprintf("#%03d", i) + strings.Repeat("0", rng.IntN(2*w)*rng.IntN(2)) + "\r\n"
		tm.Write([]byte(line))
		twin.Write([]byte(line))
	}
	out := &chunks{}
	p := &dragProg{prompt: "»» ", tm: tm}
	if rng.IntN(3) == 0 {
		p.prompt = "status of things\n»» "
	}
	for range rng.IntN(4) * rng.IntN(50) {
		p.text += string(rune('a' + rng.IntN(26)))
	}
	p.pos = len(p.text)
	if rng.IntN(4) == 0 {
		p.pos = rng.IntN(len(p.text) + 1)
	}
	p.r = New(out, w, h, ansi.Runes)
	p.r.noReflow, p.r.late = !opt.reflow, false
	p.r.Size = func() (int, int, bool) { return tm.w, tm.h, true }
	p.r.Live = true
	due, seen := 0, 0
	p.r.Asked = func() { due++ }
	room := func() {
		n := strings.Count(p.prompt, "\n") + len(ansi.Rows("»» "+p.text, w, ansi.Runes)) + 1
		if h < n+1 || h < len(p.r.rows) {
			res.tight = true
		}
	}
	take := func() bool {
		if len(out.w) == 0 {
			return false
		}
		b := out.w[0]
		out.w = out.w[1:]
		fmt.Fprintf(&log, "  terminal %dx%d, cursor %d,%d top %d, gets %q\n", tm.w, tm.h, tm.x, tm.y, tm.top, b)
		tm.Write(b)
		if !res.lostOut && outputCells(tm.text()) != outputCells(twin.text()) {
			res.lostOut = true
			fmt.Fprintf(&log, "  OUTPUT LOST\n")
		}
		return true
	}
	render := func() {
		p.render()
		if p.r.Resizing() && p.r.Parked() {
			draws++
		}
	}
	answer := func() bool {
		if seen == len(tm.answers) {
			return false
		}
		a := tm.answers[seen]
		seen++
		due--
		if due == 0 {
			p.r.Answer(a[0], a[1])
			if p.r.Parked() {
				render()
			}
		}
		return true
	}
	render()
	for take() {
	}
	quits := 0 // the resize after which no answer comes any more
	if seed%8 == 0 {
		quits = 1 + rng.IntN(40)
	}
	hear := func() {
		if p.r.Resize(w, h) {
			p.r.Probe()
			if p.r.Parked() {
				render()
			}
		}
	}
	for range 1 + rng.IntN(4) {
		dw, dh := rng.IntN(7)-3, rng.IntN(5)-2
		for range 2 + rng.IntN(25) {
			w = min(max(w+dw+rng.IntN(3)-1, 12), 140)
			h = min(max(h+dh+rng.IntN(3)-1, 6), 50)
			tm.Resize(w, h)
			twin.Resize(w, h)
			fmt.Fprintf(&log, "  resize %dx%d\n", w, h)
			room()
			if quits--; quits == 0 {
				p.r.StopLive()
			}
			if tm.edge && !p.r.Parked() {
				res.edge = true
			}
			for range rng.IntN(5) {
				switch rng.IntN(4) {
				case 0:
					hear()
				case 1, 2:
					take()
				case 3:
					answer()
				}
			}
			if rng.IntN(6) == 0 && p.r.Resizing() && p.r.Parked() {
				p.text += "k"
				if p.pos == len(p.text)-1 {
					p.pos++
				}
				fmt.Fprintf(&log, "  key\n")
				room()
				render()
			}
		}
		hear()
		for take() || answer() {
		}
		if !p.r.Settle() {
			panic("Settle: false at one size")
		}
		p.render()
		for take() {
		}
	}
	rows := tm.text()
	cells, run, last := 0, 0, len(rows)-1
	for last > 0 && rows[last] == "" {
		last--
	}
	for _, row := range rows[:last+1] {
		n, m := regionCells(row)
		cells += n
		res.marks += m
		if run++; row != "" {
			run = 0
		}
		res.blank = max(res.blank, run)
	}
	want, wantMarks := regionCells(strings.Join(p.r.rows, ""))
	res.stale = cells - want
	res.marks -= wantMarks
	if cx := ansi.Width(p.r.rows[p.r.crow][:0], ansi.Runes) + p.r.ccol; tm.x != min(cx, tm.w-1) {
		res.stale++
		fmt.Fprintf(&log, "the cursor is in column %d, want %d\n", tm.x, cx)
	}
	fmt.Fprintf(&log, "screen %dx%d top %d cursor %d,%d:\n%s\n", tm.w, tm.h, tm.top, tm.x, tm.y, strings.Join(rows, "\n"))
	res.log = log.String()
	return res, draws
}

// TestDragLive drags the window about under a prompt that is drawn all the
// while, and checks as TestDragQuiet does what is left at the end (#118).
func TestDragLive(t *testing.T) {
	n := uint64(1000)
	if testing.Short() {
		n = 400
	}
	for _, opt := range simOpts {
		t.Run(fmt.Sprintf("%+v", opt), func(t *testing.T) {
			t.Parallel()
			skipped, draws, bad, lost := 0, 0, 0, 0
			first, firstLost := "", false
			for seed := range n {
				r, d := liveDrag(seed, opt)
				draws += d
				if r.lostOut {
					lost++
				}
				if r.lostOut || !r.tight && !r.edge && (r.marks != 0 || r.stale != 0 || r.blank > 0) {
					bad++
					if first == "" || r.lostOut && !firstLost || r.lostOut == firstLost && len(r.log) < len(first) {
						first, firstLost = r.log, r.lostOut
					}
				}
				if r.tight || r.edge {
					skipped++
				}
			}
			t.Logf("%d drags, %d not checked for copies, %d with a copy, %d draws while the size changed", n, skipped, bad, draws)
			// A copy of the region's top may stay where the window grew so
			// fast that the cursor went past it. Output is never erased.
			if lost > 0 || bad > int(n)/100 {
				t.Errorf("%d drags left something behind and %d of them erased output, such as\n%s", bad, lost, first)
			}
			if skipped > int(n)/2 || draws < int(n) {
				t.Error("too few drags were checked, or too few draws came during them")
			}
		})
	}
}
