//go:build unix

package terminal

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The program stands still for longer than it waits for a shell to draw for a
// new size, as on an overloaded machine or while it is stopped. The shell
// has answered meanwhile. That is still an answer: the typed line is not left
// on the screen twice. The test stops a process of its own for that, in which
// it runs a second time.
func TestViewResizeWhileStopped(t *testing.T) {
	const env = "RADGO_TEST_RESIZE_STOPPED"
	if os.Getenv(env) != "" {
		resizeStopped(t)
		return
	}
	needPty(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestViewResizeWhileStopped$", "-test.v", "-test.timeout=2m")
	cmd.Env = append(os.Environ(), env+"=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stops := 0
	var log strings.Builder
	for sc := bufio.NewScanner(out); sc.Scan(); {
		var shell int
		if n, _ := fmt.Sscanf(sc.Text(), "stop me, shell %d", &shell); n == 0 {
			fmt.Fprintf(&log, "%.200s\n", sc.Text())
			continue
		}
		stops++
		cmd.Process.Signal(syscall.SIGSTOP)
		syscall.Kill(-shell, syscall.SIGCONT)
		time.Sleep(sizeWait + 500*time.Millisecond)
		cmd.Process.Signal(syscall.SIGCONT)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("%v:\n%s", err, log.String())
	} else if stops == 0 && !strings.Contains(log.String(), "--- SKIP") {
		t.Errorf("it was never stopped:\n%s", log.String())
	}
}

func resizeStopped(t *testing.T) {
	r := newShellRig(t, "bash", longLine(400))
	want := r.text()
	shell, err := r.v.ptyF.ForegroundPgrp()
	if err != nil {
		t.Skip(err)
	}
	for _, size := range [][2]int{{rigMinW, rigMinH}, {rigW, rigH}} {
		// The shell gets its new size, and answers it only when this
		// process no longer runs.
		syscall.Kill(-shell, syscall.SIGSTOP)
		r.drag(size[0], size[1], 1, 0)
		r.h.Frame()
		if !r.v.sz.awaiting {
			t.Error("the View does not wait for the shell")
		}
		fmt.Printf("stop me, shell %d\n", shell)
		r.frames(200 * time.Millisecond)
		r.settle()
	}
	if got := r.text(); got != want {
		t.Errorf("after the pauses: %s", firstDiff(got, want))
	}
}
