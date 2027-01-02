//go:build linux || darwin

package main

import (
	"os/exec"
	"slices"
	"testing"
	"time"
)

func TestHelpers(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	if got := helpers(); !slices.Contains(got, cmd.Process.Pid) {
		t.Errorf("%v lacks the child %d", got, cmd.Process.Pid)
	}
	// Linux counts a new process's memory in batches, so that at first it can
	// read as 0.
	m := memory(cmd.Process.Pid)
	for end := time.Now().Add(10 * time.Second); m == "?" && time.Now().Before(end); m = memory(cmd.Process.Pid) {
		time.Sleep(10 * time.Millisecond)
	}
	if m == "?" {
		t.Error("the child's memory is unknown")
	}
}
