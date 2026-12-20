//go:build linux || darwin

package progress

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/termtest"
)

const wait = 3 * time.Second

func liveDisplay(t *testing.T, cols, rows int) (*Display, *termtest.Term) {
	t.Helper()
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("LC_ALL", "C.UTF-8")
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
	tm.WaitFor(wait, "narrow rows", func(l []string) bool {
		for _, r := range l {
			if len([]rune(r)) > 29 {
				return false
			}
		}
		return strings.Contains(strings.Join(l, "\n"), "… and 3 more")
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

func TestLivePartialShown(t *testing.T) {
	d, tm := liveDisplay(t, 40, 6)
	d.Bar("bar", 10, nil)
	w := d.Writer()
	w.Write([]byte("Continue? [y/N] "))
	tm.WaitFor(wait, "prompt below the bar", func(l []string) bool {
		x, _ := tm.Cursor()
		return strings.HasPrefix(l[0], "bar") && l[1] == "Continue? [y/N]" && x == 16
	})
	w.Write([]byte("10%\r20%\r30%"))
	tm.WaitFor(wait, "status rewritten", func(l []string) bool { return l[1] == "30%" })
}
