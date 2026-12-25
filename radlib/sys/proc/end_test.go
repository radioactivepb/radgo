//go:build linux || darwin || windows

package proc

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"testing"
	"time"
)

// procStartOne starts a helper that is not in a Group and returns it as
// Find sees it, with the PIDs it printed. Its exit is collected on the
// returned channel; cleanup kills it.
func procStartOne(t *testing.T, mode string) (Process, []int, <-chan struct{}) {
	t.Helper()
	c := procHelperCmd(mode)
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	kids := procReadPIDs(t, out)
	exited := make(chan struct{})
	go func() {
		c.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		c.Process.Kill()
		<-exited
		for _, k := range kids {
			if p, err := os.FindProcess(k); err == nil && procAlive(k) {
				p.Kill()
			}
		}
	})
	p, err := Find(c.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	return p, kids, exited
}

func procContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestProcAncestorsLive(t *testing.T) {
	p, kids, _ := procStartOne(t, "tree:1:sleep")
	list, err := List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	a := Ancestors(list, kids[0])
	if len(a) < 2 || a[0].PID != p.PID || a[1].PID != os.Getpid() {
		t.Errorf("Ancestors(%d) = %+v, want %d then %d first", kids[0], a, p.PID, os.Getpid())
	}
}

func TestProcEnd(t *testing.T) {
	for _, c := range []struct {
		name, mode string
		grace      time.Duration
	}{
		{"force", "sleep", 0},
		{"graceful", "sleep", 10 * time.Second},
		{"after grace", "ignoreterm", 200 * time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Console helpers only end when forced on Windows.
			if runtime.GOOS == "windows" && c.name == "graceful" {
				c.grace = 200 * time.Millisecond
			}
			p, _, exited := procStartOne(t, c.mode)
			start := time.Now()
			if err := End(procContext(t), p, c.grace); err != nil {
				t.Fatal(err)
			}
			d := time.Since(start)
			if procAlive(p.PID) {
				t.Error("still running")
			}
			if c.name == "graceful" && d > 5*time.Second {
				t.Errorf("took %v; SIGTERM should end the helper at once", d)
			}
			if c.name == "after grace" && d < c.grace {
				t.Errorf("took %v, less than the grace period", d)
			}
			<-exited
			// Once it is gone, ending it again is no error.
			if err := End(procContext(t), p, time.Minute); err != nil {
				t.Errorf("End of an ended process = %v", err)
			}
		})
	}
}

func TestProcEndLeavesChildren(t *testing.T) {
	p, kids, _ := procStartOne(t, "tree:1:sleep")
	if err := End(procContext(t), p, 0); err != nil {
		t.Fatal(err)
	}
	if !procAlive(kids[0]) {
		t.Errorf("End ended the child %d too", kids[0])
	}
}

// A PID that now belongs to a process with another start time is left
// alone, and so is a Process without a start time.
func TestProcEndAnotherStart(t *testing.T) {
	p, _, _ := procStartOne(t, "sleep")
	old := p
	old.Start = p.Start.Add(-time.Second)
	if err := End(procContext(t), old, 0); err != nil {
		t.Errorf("End with an old start time = %v", err)
	}
	unknown := p
	unknown.Start = time.Time{}
	if err := End(procContext(t), unknown, 0); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("End without a start time = %v, want fs.ErrInvalid", err)
	}
	if err := End(procContext(t), Process{}, 0); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("End of the zero Process = %v, want fs.ErrInvalid", err)
	}
	time.Sleep(100 * time.Millisecond)
	if !procAlive(p.PID) {
		t.Fatal("the process was ended")
	}
}

// A child that has ended but was not waited for counts as gone.
func TestProcEndUncollected(t *testing.T) {
	c := procHelperCmd("sleep")
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		c.Process.Kill()
		c.Wait()
	}()
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	p, err := Find(c.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := End(procContext(t), p, 0); err != nil {
		t.Fatal(err)
	}
	if err := End(procContext(t), p, time.Minute); err != nil {
		t.Errorf("End of a zombie = %v", err)
	}
}

func TestProcEndContext(t *testing.T) {
	p, _, _ := procStartOne(t, "ignoreterm")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := End(ctx, p, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("End with a canceled context = %v", err)
	}
	if !procAlive(p.PID) {
		t.Fatal("signalled although the context had ended")
	}
	if runtime.GOOS == "windows" {
		return // the helper has no window to close
	}
	ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := End(ctx, p, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("End = %v, want DeadlineExceeded", err)
	}
	if !procAlive(p.PID) {
		t.Error("forced before the grace period was over")
	}
}

// A refusal to signal is reported only if the process stays: Windows
// refuses to terminate a process that is just exiting.
func TestProcEndRefused(t *testing.T) {
	p, _, _ := procStartOne(t, "sleep")
	ctx := procContext(t)
	denied := func(Process, bool) error { return fs.ErrPermission }
	for _, grace := range []time.Duration{0, 50 * time.Millisecond} {
		if err := endOne(ctx, p, grace, denied, 100*time.Millisecond); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("a process that stays: %v, want fs.ErrPermission", err)
		}
	}
	exiting := func(p Process, force bool) error {
		go func() {
			time.Sleep(100 * time.Millisecond)
			if q, err := os.FindProcess(p.PID); err == nil {
				q.Kill()
			}
		}()
		return fs.ErrPermission
	}
	if err := endOne(ctx, p, 0, exiting, 10*time.Second); err != nil {
		t.Errorf("a process that was exiting: %v", err)
	}
}
