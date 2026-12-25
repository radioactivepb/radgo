//go:build linux || darwin

package proc

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

// A child that has ended and is not collected yet has ended.
func TestProcWaitExitUncollected(t *testing.T) {
	c := exec.Command("sleep", "30")
	if err := c.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() {
		c.Process.Kill()
		c.Wait()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := WaitExit(ctx, c.Process.Pid); err != nil {
		t.Errorf("WaitExit: %v", err)
	}
	if err := EndTree(ctx, c.Process.Pid, 0); err != nil {
		t.Errorf("EndTree: %v", err)
	}
}
