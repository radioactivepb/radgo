package appctl_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/appctl"
	"git.radon.win/radon/radgo/radlib/sys/proc"
)

func TestGoneProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int{-1, 0, cmd.Process.Pid} {
		for name, f := range map[string]func(context.Context, int) error{
			"AskQuit": appctl.AskQuit, "BringToFront": appctl.BringToFront,
		} {
			if err := f(context.Background(), pid); !errors.Is(err, proc.ErrNotFound) {
				t.Errorf("%s(%d): %v", name, pid, err)
			}
		}
	}
}

func TestEndedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, f := range []func(context.Context, int) error{appctl.AskQuit, appctl.BringToFront} {
		if err := f(ctx, os.Getpid()); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}
}
