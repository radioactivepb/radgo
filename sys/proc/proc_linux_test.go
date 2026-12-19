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

// procStealPID starts sh -c script as a new process group leader with
// the PID pid, steering PID allocation through ns_last_pid. It skips the
// test when it cannot (no root, or another process keeps taking the
// PID). reap ends and waits for what a failed try left behind.
func procStealPID(t *testing.T, pid int, script string, reap func(c *exec.Cmd)) *exec.Cmd {
	t.Helper()
	for try := 0; try < 200; try++ {
		if err := os.WriteFile("/proc/sys/kernel/ns_last_pid", []byte(strconv.Itoa(pid-1)), 0); err != nil {
			t.Skip("cannot steer PIDs:", err)
		}
		c := exec.Command("sh", "-c", script)
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if c.Process.Pid == pid {
			return c
		}
		reap(c)
	}
	t.Skip("could not get the PID again")
	return nil
}

// procKillGroup kills process group pgid. With wait it also reaps the
// group's processes that were reparented to this process (a subreaper).
func procKillGroup(pgid int, wait bool) {
	syscall.Kill(-pgid, syscall.SIGKILL)
	if !wait {
		return
	}
	l, _ := List(context.Background())
	for _, p := range l {
		if p.PGID == pgid && p.PPID == os.Getpid() {
			var ws syscall.WaitStatus
			syscall.Wait4(p.PID, &ws, 0, nil)
		}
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
	other := procStealPID(t, head, "sleep 60 & exec sleep 60", func(c *exec.Cmd) {
		procKillGroup(c.Process.Pid, false)
		c.Wait()
	})
	defer func() { procKillGroup(head, false); other.Wait() }()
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
	if !procAlive(head) || kids() != 1 {
		t.Fatalf("Group.Stop of a finished group killed a process of the unrelated group %d", head)
	}
}

// TestProcGroupStopAfterLeaderPIDReuse: the head exits leaving a member
// in its group; the member exits later, and the group ID is reused by an
// unrelated group whose leader has exited too, leaving its own member.
// No process then holds the head's PID, but the unrelated member has
// the group ID: Stop and Kill must leave it alone (#548). The test makes
// itself a child subreaper so the orphans are reparented to it (and
// reaped) rather than to a container init that may not reap them, and
// steers PIDs through ns_last_pid; it skips when it cannot do either.
func TestProcGroupStopAfterLeaderPIDReuse(t *testing.T) {
	if err := os.WriteFile("/proc/sys/kernel/ns_last_pid", []byte("1"), 0); err != nil {
		t.Skip("cannot steer PIDs:", err)
	}
	const prSetChildSubreaper = 36
	if _, _, e := syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0); e != 0 {
		t.Skip("cannot become a child subreaper:", e)
	}
	defer syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 0, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	g, err := Start(exec.Command("sh", "-c", "sleep 0.5 &"))
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if err := g.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	head := g.PID()
	// The head's member, reparented to this process: wait for it to end.
	l, err := List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var member int
	for _, p := range l {
		if p.PGID == head && p.PPID == os.Getpid() {
			member = p.PID
		}
	}
	if member == 0 {
		t.Fatal("the head left no member")
	}
	var ws syscall.WaitStatus
	if _, err := syscall.Wait4(member, &ws, 0, nil); err != nil {
		t.Fatal(err)
	}

	other := procStealPID(t, head, "sleep 60 &", func(c *exec.Cmd) {
		c.Wait() // the leader exits by itself
		procKillGroup(c.Process.Pid, true)
	})
	other.Wait() // the leader exits; its member stays in group head
	defer procKillGroup(head, true)
	l, err = List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stray := 0
	for _, p := range l {
		if p.PGID == head && !p.Zombie {
			stray = p.PID
		}
	}
	if stray == 0 || procAlive(head) {
		t.Fatalf("unrelated group %d: member %d, leader alive %v", head, stray, procAlive(head))
	}
	if err := g.Stop(ctx, 0); err != nil {
		t.Errorf("Stop = %v", err)
	}
	if err := g.Kill(); err != nil {
		t.Errorf("Kill = %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if !procAlive(stray) {
		t.Fatalf("Group.Stop of a finished group killed %d of the unrelated group %d", stray, head)
	}
}
