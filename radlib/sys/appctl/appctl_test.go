package appctl_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/appctl"
	"git.radon.win/radon/radgo/radlib/sys/proc"
)

// of is the process pid as proc.Find sees it now.
func of(t *testing.T, pid int) proc.Process {
	t.Helper()
	p, err := proc.Find(pid)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var calls = map[string]func(context.Context, proc.Process) error{
	"AskQuit": appctl.AskQuit, "BringToFront": appctl.BringToFront,
}

func TestGoneProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	gone := of(t, cmd.Process.Pid)
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	// Another process under this one's PID: the start times differ.
	other := of(t, os.Getpid())
	other.Start = other.Start.Add(-time.Hour)
	for _, p := range []proc.Process{gone, other, {PID: -1}, {}} {
		for name, f := range calls {
			if err := f(context.Background(), p); !errors.Is(err, proc.ErrNotFound) {
				t.Errorf("%s(%d): %v", name, p.PID, err)
			}
		}
	}
	for name, f := range calls {
		if err := f(context.Background(), proc.Process{PID: os.Getpid()}); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("%s of a process with no start time: %v", name, err)
		}
	}
}

func TestEndedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, f := range calls {
		if err := f(ctx, of(t, os.Getpid())); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}
}
