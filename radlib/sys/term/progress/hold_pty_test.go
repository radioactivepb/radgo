//go:build linux || darwin

package progress_test

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/term/internal/resizetest"
	"git.radon.win/radon/radgo/radlib/sys/term/progress"
)

const holdEnv = "PROGRESS_TEST_HOLD"

// TestHoldBars is not a test: it is the program TestResizeHold runs in
// a pty. Three bars move until SIGUSR1 comes; then each ends after a
// Writer line, and Close runs at once ("close") or at SIGUSR2.
func TestHoldBars(t *testing.T) {
	mode := os.Getenv(holdEnv)
	if mode == "" {
		t.Skip("run by TestResizeHold")
	}
	d := progress.New(&progress.Options{Out: os.Stdout, Mode: progress.Live, ASCII: true})
	var bars []*progress.Bar
	for _, l := range []string{"alpha", "beta", "gamma"} {
		bars = append(bars, d.Bar(l, 100, nil))
	}
	end, quit := make(chan os.Signal, 1), make(chan os.Signal, 1)
	signal.Notify(end, syscall.SIGUSR1)
	signal.Notify(quit, syscall.SIGUSR2)
	for n := int64(0); ; n++ {
		select {
		case <-end:
		case <-time.After(10 * time.Millisecond):
			for _, b := range bars {
				b.Set(n%90, 100)
			}
			continue
		}
		break
	}
	for i, b := range bars {
		fmt.Fprintf(d.Writer(), "log %d\n", i)
		b.Set(100, 100)
		b.Done()
	}
	fmt.Fprint(d.Writer(), "last\n")
	if mode != "close" {
		<-quit
	}
	d.Close()
	os.Exit(0) // without the test's own PASS and coverage lines
}

// TestResizeHold ends bars and writes lines while the window rests at a
// size too small for the bars (#127).
func TestResizeHold(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for some seconds")
	}
	// The lines below the markers, in order; a finished bar's line may
	// be cut or go on with the time it took.
	want := []string{"log 0", "done alpha", "log 1", "done beta", "log 2", "done gamma", "last"}
	for _, c := range []struct {
		name, mode string
		rest       time.Duration // at 20x1, after the bars ended
		copies     bool          // the top bars may stay as a copy
	}{
		{"short rest", "stay", 200 * time.Millisecond, false},
		{"rest longer than patience", "stay", 4 * time.Second, true},
		{"closed while held", "close", 200 * time.Millisecond, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(os.Args[0], "-test.run=^TestHoldBars$")
			cmd.Env = append(os.Environ(), holdEnv+"="+c.mode)
			p := resizetest.Start(t, cmd)
			p.Busy = true
			p.Settle(200*time.Millisecond, func(all string) bool { return strings.Contains(all, "gamma") })
			p.Drag(resizetest.Path(resizetest.StartW, resizetest.StartH, 20, 1, 20, resizetest.Stop))
			cmd.Process.Signal(syscall.SIGUSR1)
			time.Sleep(c.rest)
			p.Drag(resizetest.Path(20, 1, resizetest.StartW, resizetest.StartH, 20, resizetest.Stop))
			if c.mode != "close" {
				cmd.Process.Signal(syscall.SIGUSR2)
				p.Busy = false
			}
			p.Settle(resizetest.Stop, func(all string) bool { return strings.Contains(all, "last") })
			rows := p.Rows()
			if bad := p.Below(rows[min(len(rows), resizetest.Markers):]); bad != "" {
				t.Fatal(bad) // the lines above the bars
			}
			got := rows[resizetest.Markers:]
			if c.copies {
				// Among what is left of the bars as they moved: each
				// line once, and in order. The first can end up on the
				// row of a bar's copy.
				all := resizetest.Squeeze(strings.Join(got, "\n"))
				at := -1
				for _, w := range want {
					w = resizetest.Squeeze(w)
					if i := strings.Index(all, w); strings.Count(all, w) != 1 || i < at {
						t.Errorf("%q is not there once and in order:\n%s", w, strings.Join(rows[resizetest.Markers-3:], "|\n"))
					} else {
						at = i
					}
				}
			} else if !slices.EqualFunc(got, want, strings.HasPrefix) {
				t.Errorf("lines %q, want %q:\n%s", got, want, strings.Join(rows[resizetest.Markers-3:], "|\n"))
			}
		})
	}
}
