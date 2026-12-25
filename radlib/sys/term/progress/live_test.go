//go:build linux || darwin

package progress

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/termtest"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

const wait = 3 * time.Second

func liveDisplay(t *testing.T, cols, rows int) (*Display, *termtest.Term) {
	t.Helper()
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("LC_ALL", "C.UTF-8")
	// The screen reflows and tells its size at once, whatever terminal
	// the tests run in (see live.New).
	t.Setenv("XTERM_VERSION", "")
	t.Setenv("TMUX", "")
	tm := termtest.New(t, cols, rows, nil)
	d := New(&Options{Out: tm.TTY, Mode: Auto, Interval: 10 * time.Millisecond})
	if !d.live {
		t.Fatal("not live on a pty")
	}
	t.Cleanup(func() { d.Close() })
	return d, tm
}

func TestLive(t *testing.T) {
	d, tm := liveDisplay(t, 50, 10)
	a := d.Bar("alpha", 10, nil)
	b := d.Spinner("beta")
	a.Add(5)
	b.Add(7)
	tm.WaitText(wait, " 50% 5/10")
	tm.WaitText(wait, "beta 7")
	l := tm.Lines()
	if !strings.HasPrefix(l[0], "alpha [█████") || !strings.Contains(l[1], "beta 7") {
		t.Errorf("screen:\n%s", strings.Join(l, "\n"))
	}
	d.Writer().Write([]byte("log line\n"))
	tm.WaitText(wait, "log line")
	a.Add(5)
	a.Done()
	tm.WaitFor(wait, "alpha done above", func(l []string) bool {
		return l[0] == "log line" && strings.HasPrefix(l[1], "✓ alpha 10/10") && strings.Contains(l[2], "beta 7")
	})
	b.SetText("\x1b[1mbold\x1b[m")
	tm.WaitText(wait, "beta 7 bold")
	d.Close()
	tm.WaitFor(wait, "the lines after Close", func(l []string) bool {
		return l[0] == "log line" && strings.HasPrefix(l[1], "✓ alpha") && strings.Contains(l[2], "beta 7 bold") && strings.TrimSpace(l[3]) == ""
	})
	tm.WaitFor(wait, "cursor below the lines", func([]string) bool {
		x, y := tm.Cursor()
		return x == 0 && y == 3
	})
}

func TestLiveFit(t *testing.T) {
	d, tm := liveDisplay(t, 40, 5)
	var bars []*Bar
	for i := range 6 {
		b := d.Bar(strings.Repeat("x", 30)+string(rune('a'+i)), 100, nil)
		b.Add(int64(i))
		bars = append(bars, b)
	}
	tm.WaitText(wait, "… and 3 more")
	for _, l := range tm.Lines() {
		if len([]rune(l)) > 39 {
			t.Errorf("row too wide: %q", l)
		}
	}
	tm.Resize(30, 5)
	// The pty is not this process's terminal, so the kernel tells it
	// nothing. The rows wrap, so the display's top is above the window,
	// and it draws again only after patience.
	syscall.Kill(syscall.Getpid(), syscall.SIGWINCH)
	tm.WaitFor(patience+wait, "narrow rows", func(l []string) bool {
		bars := 0
		for _, r := range l {
			if len([]rune(r)) > 29 {
				return false
			}
			if strings.HasPrefix(r, "xxx") && strings.Contains(r, "%") {
				bars++
			}
		}
		return bars == 3 && strings.Contains(strings.Join(l, "\n"), "… and 3 more")
	})
	for _, b := range bars {
		b.Done()
	}
	d.Close()
}

func TestLiveRemove(t *testing.T) {
	d, tm := liveDisplay(t, 40, 6)
	a := d.Bar("gone", 2, &BarOptions{Remove: true})
	k := d.Bar("kept", 2, nil)
	tm.WaitText(wait, "gone")
	a.Done()
	tm.WaitFor(wait, "gone removed", func(l []string) bool {
		return !strings.Contains(strings.Join(l, "\n"), "gone") && strings.HasPrefix(l[0], "kept")
	})
	k.Fail("no space")
	tm.WaitText(wait, "✗ kept: no space")
	d.Close()
}

func TestLiveWriterLines(t *testing.T) {
	d, tm := liveDisplay(t, 40, 6)
	b := d.Bar("bar", 10, nil)
	tm.WaitText(wait, "bar")
	w := d.Writer()
	w.Write([]byte("copied "))
	w.Write([]byte("a.txt\nnext "))
	tm.WaitText(wait, "copied a.txt")
	b.Done()
	d.Close()
	tm.WaitFor(wait, "partial line flushed", func(l []string) bool {
		return l[0] == "copied a.txt" && strings.HasPrefix(l[1], "✓ bar") && l[2] == "next"
	})
}

func TestLiveIdleKeepsLine(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	tm := termtest.New(t, 40, 6, nil)
	tm.TTY.WriteString("Fetching: ")
	d := New(&Options{Out: tm.TTY, Interval: 5 * time.Millisecond})
	time.Sleep(60 * time.Millisecond)
	d.Close()
	tm.WaitText(wait, "Fetching:")
	if strings.Contains(string(tm.Raw()), "\x1b[J") {
		t.Errorf("an idle display erased the line: %q", tm.Raw())
	}
}

func TestLiveCloseAll(t *testing.T) {
	d, tm := liveDisplay(t, 40, 4)
	for i := range 6 {
		d.Bar(fmt.Sprint("bar", i), 10, nil)
	}
	tm.WaitText(wait, "and 4 more")
	d.Close()
	tm.WaitFor(wait, "all bars as lines", func(l []string) bool {
		// Six lines on four rows: the screen scrolled to the last three.
		return strings.HasPrefix(l[0], "bar3") && strings.HasPrefix(l[2], "bar5") && !strings.Contains(strings.Join(l, ""), "more")
	})
}

func TestLivePartialCap(t *testing.T) {
	d, tm := liveDisplay(t, 40, 6)
	d.Bar("bar", 10, nil)
	data := []byte(strings.Repeat("é", 2600)) // 5200 bytes, no line break
	for len(data) > 0 {
		n := min(999, len(data))
		d.Writer().Write(data[:n])
		data = data[n:]
	}
	d.Close()
	tm.WaitText(wait, "bar")
	if strings.ContainsRune(string(tm.Raw()), '\uFFFD') || strings.Contains(strings.Join(tm.Lines(), ""), "\uFFFD") {
		raw := string(tm.Raw())
		i := strings.IndexRune(raw, '\uFFFD')
		t.Errorf("a rune was cut at %d: %q", i, raw[max(0, i-40):min(len(raw), i+40)])
	}
}

func TestLiveWriteDuringClose(t *testing.T) {
	for range 20 {
		d, tm := liveDisplay(t, 40, 8)
		b := d.Bar("bar", 10, nil)
		tm.WaitText(wait, "bar")
		done := make(chan struct{})
		go func() {
			for i := range 50 {
				fmt.Fprintf(d.Writer(), "log %d\n", i)
			}
			close(done)
		}()
		d.Close()
		<-done
		b.Add(1)
		tm.WaitFor(wait, "no line glued to a bar", func(l []string) bool {
			for _, r := range l {
				if strings.Contains(r, "bar") && strings.Contains(r, "log") {
					return false
				}
			}
			return true
		})
	}
}

// Bars keep one copy of each row while the window is dragged about, a
// bar that ends and output written meanwhile land above them once, and
// the cursor is shown again (#105).
func TestLiveResizeDrag(t *testing.T) {
	for seed := range uint64(3) {
		d, tm := liveDisplay(t, 60, 20)
		fmt.Fprintln(d.Writer(), "before")
		a := d.Bar("alpha", 10, nil)
		b := d.Bar("beta", 10, nil)
		c := d.Spinner("gamma")
		a.Add(3)
		b.Add(4)
		c.Add(5)
		tm.WaitText(wait, "gamma 5")
		rng := rand.New(rand.NewPCG(seed, 105))
		w, h := 60, 20
		for i := range 60 {
			w = min(max(w+rng.IntN(9)-5, 30), 80)
			h = min(max(h+rng.IntN(5)-2, 12), 28)
			// No draw is on its way to the terminal when the size changes:
			// one that was sent for the size before can leave a copy of a
			// bar, which no program can help.
			d.mu.Lock()
			drain(t, tm)
			tm.Resize(w, h)
			d.mu.Unlock()
			// The pty is not this process's controlling terminal, so
			// send the resize signal by hand.
			syscall.Kill(os.Getpid(), syscall.SIGWINCH)
			time.Sleep(time.Millisecond) // lets the display hear some of the sizes
			switch i {
			case 20:
				fmt.Fprintln(d.Writer(), "during")
			case 40:
				b.Add(6)
				b.Done()
			}
		}
		tm.WaitFor(wait, "one copy of each row", func(l []string) bool {
			if len(l) < 6 || l[0] != "before" {
				return false
			}
			// "during" and the bar that ended, in either order.
			above := l[1] + "\n" + l[2]
			return strings.Contains(above, "during") && strings.Contains(above, "✓ beta 10/10") &&
				strings.HasPrefix(l[3], "alpha [") && strings.Contains(l[4], "gamma 5") &&
				strings.TrimSpace(strings.Join(l[5:], "")) == ""
		})
		tm.WaitFor(wait, "the cursor shown after the bars", func([]string) bool {
			_, y := tm.Cursor()
			shown := false
			tm.Screen(func(s *vt.Screen) { shown = s.Modes().CursorVisible })
			return y == 4 && shown
		})
		d.Close()
	}
}

// Bars in a window made too short for them stand still, so that the
// rows that scrolled off its top are not left as a copy, and are drawn
// in the rows there are when the window stays that short (#105).
// drain waits until the screen has all that was written to the terminal.
func drain(t *testing.T, tm *termtest.Term) {
	t.Helper()
	n := bytes.Count(tm.Raw(), []byte("drain"))
	fmt.Fprint(tm.TTY, "\x1b]0;drain\a")
	tm.WaitFor(wait, "the output so far", func([]string) bool { return bytes.Count(tm.Raw(), []byte("drain")) > n })
}

// The window gets a second size just after the display has asked for the
// first, once or twice, as on a busy computer. The bars were wrapped at the first and are
// not at the second, so a draw that goes by the first goes up too far. The
// lines above the bars stay, whatever the display has to write (#523).
func TestLiveResizeBetween(t *testing.T) {
	for name, write := range map[string]func(*Display, *Bar){
		"redraw": func(*Display, *Bar) {},
		"Writer": func(d *Display, _ *Bar) { fmt.Fprintln(d.Writer(), "during") },
		"Done":   func(_ *Display, b *Bar) { b.Done() },
	} {
		for _, looks := range []int{1, 2} {
			t.Run(fmt.Sprint(name, looks), func(t *testing.T) {
				d, tm := liveDisplay(t, 60, 20)
				fmt.Fprintln(d.Writer(), "before")
				d.Bar("alpha", 10, nil)
				b := d.Bar("beta", 10, nil)
				d.Spinner("gamma")
				tm.WaitText(wait, "gamma")
				d.mu.Lock()
				drain(t, tm)
				size, n := d.region.Size, 0
				d.region.Size = func() (int, int, bool) {
					cols, rows, ok := size()
					if cols != 50 {
						return cols, rows, ok
					}
					if n++; n == looks {
						tm.Resize(60, 20)
						tm.Resize(59, 20)
					}
					return cols, rows, ok
				}
				tm.Resize(50, 20)
				d.mu.Unlock()
				write(d, b)
				tm.WaitFor(wait, "the bars at the new width", func(l []string) bool {
					if name == "redraw" {
						return strings.HasPrefix(l[1], "alpha") && len([]rune(l[1])) == 58
					}
					return strings.Contains(l[1], "during") || strings.Contains(l[1], "✓ beta")
				})
				if l := tm.Lines(); l[0] != "before" {
					t.Errorf("the line above the bars is gone:\n%s", strings.Join(l, "\n"))
				}
			})
		}
	}
}

func TestLiveTooShort(t *testing.T) {
	d, tm := liveDisplay(t, 50, 10)
	a := d.Bar("alpha", 10, nil)
	d.Bar("beta", 10, nil)
	d.Bar("gamma", 10, nil)
	tm.WaitText(wait, "gamma")
	tm.Resize(50, 1)
	time.Sleep(settleWait + 200*time.Millisecond)
	a.Add(5)
	time.Sleep(200 * time.Millisecond)
	if l := tm.Lines(); !strings.Contains(l[0], "gamma") {
		t.Errorf("the bars were drawn again in a window of one row: %q", l)
	}
	d.mu.Lock()
	d.now = func() time.Time { return time.Now().Add(patience) }
	d.mu.Unlock()
	tm.WaitFor(wait, "the bars counted on the one row", func(l []string) bool { return strings.Contains(l[0], "3 more") })
	// A taller window shows them all again.
	tm.Resize(50, 10)
	tm.WaitFor(wait, "all bars again", func(l []string) bool {
		return strings.Contains(strings.Join(l, "\n"), "alpha") && strings.Contains(strings.Join(l, "\n"), "gamma")
	})
}

// shortDisplay shows three bars in a window that is then made one row
// high, so that their top is out of reach. clock moves the display's
// time on.
func shortDisplay(t *testing.T) (d *Display, tm *termtest.Term, bars []*Bar, clock func(time.Duration)) {
	t.Helper()
	d, tm = liveDisplay(t, 50, 10)
	var ahead time.Duration // guarded by d.mu
	d.mu.Lock()
	d.now = func() time.Time { return time.Now().Add(ahead) }
	d.mu.Unlock()
	for _, l := range []string{"alpha", "beta", "gamma"} {
		bars = append(bars, d.Bar(l, 10, nil))
	}
	tm.WaitText(wait, "gamma")
	tm.Resize(50, 1)
	return d, tm, bars, func(by time.Duration) {
		d.mu.Lock()
		ahead += by
		d.mu.Unlock()
	}
}

// inOrder reports whether each of want starts one line of l, in order.
func inOrder(l []string, want ...string) bool {
	n := 0
	for _, r := range l {
		for i, w := range want {
			if strings.HasPrefix(r, w) {
				if i != n {
					return false
				}
				n++
			}
		}
	}
	return n == len(want)
}

// Finished bars and Writer lines wait while the bars' top is out of
// reach, also when all the bars have ended (#127).
func TestLiveHold(t *testing.T) {
	d, tm, bars, _ := shortDisplay(t)
	drawn := len(tm.Raw())
	w := d.Writer()
	for i, b := range bars {
		if n, err := fmt.Fprintf(w, "log %d\npart %d ", i, i); n != 13 || err != nil {
			t.Fatalf("Write: %d, %v", n, err)
		}
		b.Done()
	}
	time.Sleep(settleWait + 200*time.Millisecond)
	if more := string(tm.Raw()[drawn:]); strings.Contains(more, "log") || strings.Contains(more, "✓") {
		t.Errorf("written into a window of one row: %q", more)
	}
	tm.Resize(50, 20)
	tm.WaitFor(wait, "the held lines", func(l []string) bool {
		return inOrder(l, "log 0", "✓ alpha", "part 0 log 1", "✓ beta", "part 1 log 2", "✓ gamma")
	})
	d.Close()
	tm.WaitFor(wait, "the partial line last", func(l []string) bool { return inOrder(l, "✓ gamma", "part 2") })
}

// Held output is written when the bars have waited long enough, with no
// call to the display, and when more than maxHeld is held.
func TestLiveHoldEnds(t *testing.T) {
	d, tm, bars, clock := shortDisplay(t)
	fmt.Fprintln(d.Writer(), "waits")
	bars[0].Done()
	clock(patience)
	// The lines scroll off the window's one row: look at what was sent.
	sent := func(text string) {
		t.Helper()
		tm.WaitFor(wait, text+" sent", func([]string) bool { return strings.Contains(string(tm.Raw()), text) })
	}
	sent("waits")
	sent("✓ alpha")

	d, tm, _, _ = shortDisplay(t)
	drawn := len(tm.Raw())
	fmt.Fprintln(d.Writer(), "first")
	if strings.Contains(string(tm.Raw()[drawn:]), "first") {
		t.Error("not held")
	}
	line := strings.Repeat("x", 1<<10-1) + "\n"
	for range maxHeld/len(line) + 1 {
		d.Writer().Write([]byte(line))
	}
	d.mu.Lock()
	n := d.heldSize
	d.mu.Unlock()
	if n != 0 {
		t.Errorf("%d bytes still held", n)
	}
	sent("first")
	sent("xxxx")
}
