//go:build linux || darwin

package lineedit

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/termtest"
)

// TestSuspend checks Ctrl+Z: the process stops with the terminal
// restored and draws the line again only when it is continued. The
// editor runs in a process of its own, which can be stopped.
func TestSuspend(t *testing.T) {
	if os.Getenv("LINEEDIT_SUSPEND_CHILD") != "" {
		tty := os.NewFile(3, "tty")
		e, err := New(&Options{In: tty, Out: tty, Prompt: "> "})
		if err != nil {
			os.Exit(2)
		}
		line, err := e.ReadLine(context.Background())
		fmt.Printf("got %q %v\n", line, err)
		os.Exit(0)
	}
	// A caught signal is at its default in a new program, also where
	// SIGTSTP was ignored above the test.
	tstp := make(chan os.Signal, 1)
	signal.Notify(tstp, syscall.SIGTSTP)
	defer signal.Stop(tstp)
	tm := termtest.New(t, 40, 8, nil)
	var out strings.Builder
	cmd := exec.Command(os.Args[0], "-test.run=^TestSuspend$")
	cmd.Env = append(os.Environ(), "LINEEDIT_SUSPEND_CHILD=1", "TERM=xterm-256color", "TMUX=", "XTERM_VERSION=")
	cmd.ExtraFiles = []*os.File{tm.TTY}
	cmd.Stdout = &out
	// A process group of its own, with its parent in another: not
	// orphaned, so SIGTSTP stops it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stuck := time.AfterFunc(20*time.Second, func() { cmd.Process.Kill() })
	defer stuck.Stop()
	defer cmd.Process.Kill()
	tm.WaitText(wait, ">")
	tm.Type("a")
	tm.WaitText(wait, "> a")
	on := func() int { return strings.Count(string(tm.Raw()), "\x1b[?2004h") }
	for i := range 3 {
		tm.Type("\x1a")
		var ws syscall.WaitStatus
		if _, err := syscall.Wait4(cmd.Process.Pid, &ws, syscall.WUNTRACED, nil); err != nil || !ws.Stopped() {
			t.Fatalf("not stopped: %v, %v", ws, err)
		}
		time.Sleep(50 * time.Millisecond) // what was written is read
		if on() != i+1 {
			t.Fatalf("stop %d: the editor took the terminal back before it stopped: %q", i, tm.Raw())
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGCONT); err != nil {
			t.Fatal(err)
		}
		tm.WaitFor(wait, "the line again", func([]string) bool { return on() == i+2 })
		tm.WaitFor(wait, "the line again", func(l []string) bool { return l[i+1] == "> a" })
	}
	tm.Type("b\r")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if want := "got \"ab\" <nil>\n"; out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}
