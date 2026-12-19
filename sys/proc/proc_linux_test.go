package proc

import (
	"bytes"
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
	procNeedSteerAndSubreaper(t)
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

// procNeedSteerAndSubreaper skips the test unless it may steer PIDs
// through ns_last_pid (probed by writing back its current value, so PID
// allocation is not disturbed) and can make itself a child subreaper,
// which it undoes when the test ends.
func procNeedSteerAndSubreaper(t *testing.T) {
	t.Helper()
	const nsLastPID = "/proc/sys/kernel/ns_last_pid"
	cur, err := os.ReadFile(nsLastPID)
	if err == nil {
		err = os.WriteFile(nsLastPID, bytes.TrimSpace(cur), 0)
	}
	if err != nil {
		t.Skip("cannot steer PIDs:", err)
	}
	const prSetChildSubreaper = 36
	if _, _, e := syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0); e != 0 {
		t.Skip("cannot become a child subreaper:", e)
	}
	t.Cleanup(func() { syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 0, 0) })
}

// procReapAdopted waits (up to 5 s) until no child of this process
// matched by match is left, killing live ones and reaping zombies. Use
// it only for processes reparented here (subreaper), never for an
// exec.Cmd's own child.
func procReapAdopted(match func(Process) bool) {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		l, _ := List(context.Background())
		left := 0
		for _, p := range l {
			if p.PPID != os.Getpid() || !match(p) {
				continue
			}
			left++
			if !p.Zombie {
				syscall.Kill(p.PID, syscall.SIGKILL)
				continue
			}
			var ws syscall.WaitStatus
			syscall.Wait4(p.PID, &ws, syscall.WNOHANG, nil)
		}
		if left == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestProcGroupStopPipeHeldPIDReuse: the head exits leaving a process in
// another session that holds its stdout pipe (a bytes.Buffer), so
// cmd.Wait reaps the head but Done stays open until that pipe closes.
// Meanwhile the head's PID, and so its group ID, is taken by an
// unrelated group. Stop before Done must not signal that group through
// the group ID, and Stop after Wait must not take the unrelated member
// for one of the group's (#548). Needs root and a subreaper; skips
// otherwise.
func TestProcGroupStopPipeHeldPIDReuse(t *testing.T) {
	for _, early := range []bool{true, false} {
		name := "StopAfterWait"
		if early {
			name = "StopBeforeDone"
		}
		t.Run(name, func(t *testing.T) { procGroupStopPipeHeld(t, early) })
	}
}

func procGroupStopPipeHeld(t *testing.T, early bool) {
	procNeedSteerAndSubreaper(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.Command("sh", "-c", "setsid sleep 3 &")
	var out bytes.Buffer
	cmd.Stdout = &out
	g, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	head := g.PID()
	defer procReapAdopted(func(p Process) bool { return p.Name == "sleep" })
	// Wait until the head has been reaped while Done is still open.
	for {
		if _, err := Find(head); err != nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("the head was not reaped")
		}
		time.Sleep(10 * time.Millisecond)
	}
	other := procStealPID(t, head, "sleep 60 & exec sleep 60", func(c *exec.Cmd) {
		procKillGroup(c.Process.Pid, false)
		c.Wait()
	})
	defer func() { procKillGroup(head, false); other.Wait() }()
	time.Sleep(200 * time.Millisecond)
	var member int
	l, _ := List(ctx)
	for _, p := range l {
		if p.PGID == head && p.PID != head && !p.Zombie {
			member = p.PID
		}
	}
	if member == 0 {
		t.Fatal("the unrelated group has no member")
	}
	if early {
		select {
		case <-g.Done():
			t.Skip("Done closed before the PID was taken")
		default:
		}
		if err := g.Stop(ctx, 0); err != nil {
			t.Errorf("Stop = %v", err)
		}
	} else if err := g.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if err := g.Stop(ctx, 0); err != nil {
		t.Errorf("Stop = %v", err)
	}
	if err := g.Kill(); err != nil {
		t.Errorf("Kill = %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if !procAlive(head) || !procAlive(member) {
		t.Fatalf("Group.Stop killed the unrelated group %d (leader alive %v, member %d alive %v)",
			head, procAlive(head), member, procAlive(member))
	}
}
