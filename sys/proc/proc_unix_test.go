//go:build !windows

package proc

import (
	"context"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func procSetsid(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func TestProcGroupEscapee(t *testing.T) {
	procSkipUnsupported(t)
	g, kids := procStartGroup(t, "escape:sleep")
	p, err := Find(kids[0])
	if err != nil {
		t.Fatal(err)
	}
	if p.PGID == g.PID() {
		t.Fatalf("escapee still in the group")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := g.Stop(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if procAlive(kids[0]) {
		t.Errorf("escapee %d still running", kids[0])
		syscall.Kill(kids[0], syscall.SIGKILL)
	}
}
