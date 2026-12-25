//go:build linux || darwin

package proc

import (
	"context"
	"syscall"
	"testing"
	"time"
)

func TestStartDetachedSession(t *testing.T) {
	c := procHelperCmd("sleep")
	given := &syscall.SysProcAttr{Setpgid: true}
	c.SysProcAttr = given
	kill(t, c)
	if err := StartDetached(context.Background(), c, &DetachOptions{Wait: 200 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	pid := c.Process.Pid
	p, err := Find(pid)
	if err != nil || p.PGID != pid {
		t.Errorf("process group %d of %d, want its own: %v", p.PGID, pid, err)
	}
	if sid, _, errno := syscall.Syscall(syscall.SYS_GETSID, uintptr(pid), 0, 0); errno != 0 || int(sid) != pid {
		t.Errorf("session %d of %d, want its own: %v", sid, pid, errno)
	}
	if given.Setsid || !given.Setpgid {
		t.Error("the caller's SysProcAttr was changed")
	}
}
