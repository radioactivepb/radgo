package proc

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// TestProcKillFallback ends a tree with kill(2), as on kernels before
// pidfd_open (Linux 5.3).
func TestProcKillFallback(t *testing.T) {
	noPidfd.Lock()
	old := noPidfd.set
	noPidfd.set = true
	noPidfd.Unlock()
	defer func() {
		noPidfd.Lock()
		noPidfd.set = old
		noPidfd.Unlock()
	}()
	g, kids := procStartGroup(t, "tree:2:ignoreterm")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := EndTree(ctx, g.PID(), 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, k := range kids {
		if procAlive(k) {
			t.Errorf("child %d still running", k)
		}
	}
}

func TestProcClockTicks(t *testing.T) {
	if hz := clockTicks(); hz == 0 || hz > 10000 {
		t.Errorf("clockTicks = %d", hz)
	}
	if bootTime().IsZero() || time.Since(bootTime()) < 0 {
		t.Errorf("bootTime = %v", bootTime())
	}
}

// TestProcGroupStopAfterPIDReuse: once a finished group's head PID has
// been reused by the leader of an unrelated process group, Group.Stop
// must not signal that group (#548). It steers PID allocation through
// ns_last_pid, so it needs root (it skips otherwise).
func TestProcGroupStopAfterPIDReuse(t *testing.T) {
	g, err := Start(exec.Command("true"))
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := g.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	head := g.PID()
	time.Sleep(100 * time.Millisecond) // a later clock tick: start times differ
	var other *exec.Cmd
	for try := 0; try < 200 && other == nil; try++ {
		if err := os.WriteFile("/proc/sys/kernel/ns_last_pid", []byte(strconv.Itoa(head-1)), 0); err != nil {
			t.Skip("cannot steer PIDs:", err)
		}
		c := exec.Command("sh", "-c", "sleep 60 & wait")
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if c.Process.Pid == head {
			other = c
			break
		}
		c.Process.Kill()
		c.Wait()
	}
	if other == nil {
		t.Skip("could not get the head's PID again")
	}
	defer func() { other.Process.Kill(); other.Wait() }()
	time.Sleep(200 * time.Millisecond)
	kids := func() (n int) {
		l, _ := List(ctx)
		for _, p := range l {
			if p.PPID == head && !p.Zombie {
				n++
			}
		}
		return n
	}
	if n := kids(); n != 1 {
		t.Fatalf("helper has %d children", n)
	}
	if err := g.Stop(ctx, 0); err != nil {
		t.Errorf("Stop = %v", err)
	}
	if err := g.Kill(); err != nil {
		t.Errorf("Kill = %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if kids() != 1 {
		t.Fatalf("Group.Stop of a finished group killed a process of the unrelated group %d", head)
	}
}
