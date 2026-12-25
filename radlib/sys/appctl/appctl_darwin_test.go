package appctl_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/appctl"
	"git.radon.win/radon/radgo/radlib/sys/proc"
)

// A command-line program is not an application.
func TestNoApplication(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	for _, f := range []func(context.Context, proc.Process) error{appctl.AskQuit, appctl.BringToFront} {
		if err := f(context.Background(), of(t, cmd.Process.Pid)); !errors.Is(err, appctl.ErrNoApp) {
			t.Error(err)
		}
	}
}

// TestLiveApp acts on the application named by APPCTL_PID: APPCTL_DO is
// "front" or "quit".
func TestLiveApp(t *testing.T) {
	pid, err := strconv.Atoi(os.Getenv("APPCTL_PID"))
	if err != nil {
		t.Skip("set APPCTL_PID and APPCTL_DO")
	}
	f := appctl.BringToFront
	if os.Getenv("APPCTL_DO") == "quit" {
		f = appctl.AskQuit
	}
	if err := f(context.Background(), of(t, pid)); err != nil {
		t.Fatal(err)
	}
}
