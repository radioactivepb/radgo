//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

package gpu

import (
	"image"
	"math"
	"runtime"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// TestNothingStays opens a card, draws, loses it, takes another one and closes
// it, again and again, as in an app that runs for weeks. Goroutines, and what
// the process has open, must not grow with it.
func TestNothingStays(t *testing.T) {
	const cycles = 4
	round := func() {
		for i := range cycles {
			ok := t.Run("cycle", func(t *testing.T) {
				a := newFixture(t, 2)
				draw := func(w *surface) {
					begin(t, w, image.Pt(100, 100), image.Rect(0, 0, 100, 100)).Clear(gfx.RGB(1, 2, 3))
				}
				w := a.window(render.WindowOptions{})
				draw(w)
				if i%2 == 0 {
					end(t, w, nil, nil)
				}
				kill(t, w.card.Device) // or in the middle of a frame
				w.Close()
				w = a.window(render.WindowOptions{})
				draw(w)
				end(t, w, nil, nil)
				w.Close()
				a.d.Close()
			})
			if !ok {
				t.FailNow()
			}
		}
	}
	// What is there now. Things may take a moment to end, and handles that
	// nobody uses wait for the garbage collector.
	count := func(goroutines, open int) (int, int) {
		for end := time.Now().Add(2 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			runtime.GC()
			g, o := runtime.NumGoroutine(), held(t)
			if g <= goroutines && o <= open || time.Now().After(end) {
				return g, o
			}
		}
	}
	// Drivers keep things for later, more of them when other programs use the
	// card too, and that takes some rounds to settle. So only what grows by one
	// or more each cycle, in every round, stays.
	round()
	time.Sleep(500 * time.Millisecond)
	g, o := count(math.MaxInt, math.MaxInt)
	for range 8 {
		round()
		g2, o2 := count(g+cycles/2, o+cycles/2)
		if g2 <= g+cycles/2 && o2 <= o+cycles/2 {
			return
		}
		t.Logf("%d goroutines after %d, %d things open after %d", g2, g, o2, o)
		g, o = g2, o2
	}
	b := make([]byte, 1<<20)
	t.Errorf("something stays with every card; the goroutines:\n%s", b[:runtime.Stack(b, true)])
}
