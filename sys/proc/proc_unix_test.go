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

// A member whose parent has exited is no longer a descendant of the
// head, but Stop still finds it by its process group.
func TestProcGroupStopOrphan(t *testing.T) {
	procSkipUnsupported(t)
	g, kids := procStartGroup(t, "orphan:ignoreterm")
	if len(kids) != 1 {
		t.Fatalf("helper PIDs = %v", kids)
	}
	defer func() {
		if procAlive(kids[0]) {
			syscall.Kill(kids[0], syscall.SIGKILL)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := g.Wait(ctx); err != nil {
		t.Fatalf("head: %v", err)
	}
	p, err := Find(kids[0])
	if err != nil {
		t.Fatal(err)
	}
	if p.PPID == g.PID() || p.PGID != g.PID() {
		t.Fatalf("orphan PPID %d PGID %d; want reparented, in group %d", p.PPID, p.PGID, g.PID())
	}
	if err := g.Stop(ctx, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if procAlive(kids[0]) {
		t.Errorf("orphan %d still running", kids[0])
	}
}
