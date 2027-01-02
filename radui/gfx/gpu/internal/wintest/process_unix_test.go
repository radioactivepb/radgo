//go:build linux || darwin

package main

import (
	"os/exec"
	"slices"
	"testing"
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
	if m := memory(cmd.Process.Pid); m == "?" {
		t.Error("the child's memory is unknown")
	}
}
