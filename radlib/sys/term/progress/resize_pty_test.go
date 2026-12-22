//go:build linux || darwin

package progress_test

import (
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/term/internal/resizetest"
	"git.radon.win/radon/radgo/radlib/sys/term/progress"
)

const resizeEnv = "PROGRESS_TEST_RESIZE_BARS"

// TestResizeBars is not a test: it is the program TestResizeScrollback
// runs in a pty. Three bars move until SIGUSR1 comes, then they end and
// stay as lines.
func TestResizeBars(t *testing.T) {
	if os.Getenv(resizeEnv) == "" {
		t.Skip("run by TestResizeScrollback")
	}
	d := progress.New(&progress.Options{Out: os.Stdout, Mode: progress.Live, ASCII: true})
	bars := []*progress.Bar{d.Bar("alpha", 1000, nil), d.Bar("beta", 1000, nil), d.Bar("gamma", 1000, nil)}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGUSR1)
	for n := int64(0); ; n++ {
		select {
		case <-stop:
			for _, b := range bars {
				b.Set(1000, 1000)
				b.Done()
			}
			d.Close()
			os.Exit(0) // without the test's own PASS and coverage lines
		case <-time.After(10 * time.Millisecond):
			for _, b := range bars {
				b.Set(n%900, 1000)
			}
		}
	}
}

// TestResizeScrollback drags the window of a terminal in which three
// bars move, ends the bars and reads the whole scrollback: every line
// printed before the bars once and in order, then one line for each
// bar, and no piece of a bar or blank row among them (#105).
func TestResizeScrollback(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for some seconds")
	}
	for _, d := range resizetest.Drags {
		t.Run(d.Name, func(t *testing.T) {
			if d.OneRowRest {
				// Three bars do not fit in one row: see
				// resizetest.Drag.OneRowRest. To be taken out when
				// text/vt brings rows back.
				t.Skip("text/vt does not bring rows back from its scrollback when only the height grows")
			}
			t.Parallel()
			c := exec.Command(os.Args[0], "-test.run=^TestResizeBars$")
			c.Env = append(os.Environ(), resizeEnv+"=1")
			p := resizetest.Start(t, c)
			p.Busy = true
			p.Settle(200*time.Millisecond, func(all string) bool { return strings.Contains(all, "gamma") })
			p.Drag(d.Steps)
			c.Process.Signal(syscall.SIGUSR1)
			p.Busy = false
			p.Settle(resizetest.Stop, func(all string) bool { return strings.Count(all, "1000/1000") >= 3 })
			rows := p.Rows()
			if len(rows) != resizetest.Markers+3 {
				t.Fatalf("%d rows below the lines, want the 3 bars:\n%s", len(rows)-resizetest.Markers, strings.Join(rows[min(len(rows), resizetest.Markers-3):], "|\n"))
			}
			for i, label := range []string{"alpha", "beta", "gamma"} {
				if r := rows[resizetest.Markers+i]; !strings.Contains(r, label) || !strings.Contains(r, "1000/1000") {
					t.Errorf("row %d below the lines is %q, want the finished bar %s:\n%s", i+1, r, label, strings.Join(rows[resizetest.Markers-3:], "|\n"))
				}
			}
			if bad := p.Below(rows[resizetest.Markers:]); bad != "" {
				t.Error(bad) // the lines above the bars
			}
		})
	}
}
