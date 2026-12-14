package vt

import (
	"fmt"
	"math/rand"
	"testing"
)

// lateShell is twoLinePrompt with the shell's lateness made explicit: the
// pty is given a width (tell), and the shell draws for the width the pty
// then has only when draw is called, any number of grid sizes later.
// This is the race internal/resizetest runs against real shells with
// real timers, replayed here step by step so that it is the same on
// every run.
type lateShell struct {
	*twoLinePrompt
	cols  int // the grid's width
	given int // the pty's width
}

func newLateShell(marks bool) *lateShell {
	return &lateShell{twoLinePrompt: newTwoLinePrompt(marks), cols: 40, given: 40}
}

func (l *lateShell) resize(cols int) {
	l.s.Resize(cols, 8)
	l.cols = cols
}

// tell gives the pty the grid's width, as the front end does once a size
// has held for a moment.
func (l *lateShell) tell() {
	l.s.PtySized(l.cols)
	l.given = l.cols
}

// draw is the shell acting on the last width the pty was given, if it
// hasn't yet: up over the prompt as it counts it, erase, draw.
func (l *lateShell) draw() {
	if l.given == l.knows {
		return
	}
	if up := l.rowsAt(l.knows); up > 0 {
		feed(l.s, fmt.Sprintf("\x1b[%dA", up))
	}
	l.knows = l.given
	l.twoLinePrompt.draw()
}

// A drag that stops now and then just long enough for the pty to be told,
// and goes on before, while or after the shell draws for that size. At
// the end, with the window back at its width and the shell told, the
// screen is as it was: no copy of the prompt left behind and no output
// above it erased.
func TestReflowDragWithLateShell(t *testing.T) {
	seeds := int64(300)
	if testing.Short() {
		seeds = 30
	}
	for _, marks := range []bool{true, false} {
		for seed := range seeds {
			rnd := rand.New(rand.NewSource(seed))
			l := newLateShell(marks)
			var log []string
			step := func(what string, f func()) {
				log = append(log, what)
				f()
				checkGrid(t, l.s)
			}
			for range 8 {
				// One stretch of the drag towards a width, a column at
				// a time; the timer fires on some steps, and the shell
				// gets round to drawing on others.
				target := 5 + rnd.Intn(36)
				for l.cols != target {
					next := l.cols + 1
					if l.cols > target {
						next = l.cols - 1
					}
					step(fmt.Sprintf("resize %d", next), func() { l.resize(next) })
					if rnd.Intn(5) == 0 {
						step("tell", l.tell)
					}
					if rnd.Intn(4) == 0 {
						step("draw", l.draw)
					}
				}
			}
			for l.cols != 40 {
				next := l.cols + 1
				if l.cols > 40 {
					next = l.cols - 1
				}
				step(fmt.Sprintf("resize %d", next), func() { l.resize(next) })
			}
			step("tell", l.tell)
			step("draw", l.draw)
			if got := allText(l.s); got != promptText {
				t.Errorf("marks %v, seed %d:\n%s\n-- want:\n%s\n-- after: %v", marks, seed, got, promptText, log)
			}
			if t.Failed() {
				return
			}
		}
	}
}
