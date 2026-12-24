package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestE2EWindowsTask drives a logon task for the current user. It needs
// no administrator rights, and an interactive session to start the task.
func TestE2EWindowsTask(t *testing.T) {
	if os.Getenv("RADLIB_SERVICE_E2E") != "1" {
		t.Skip("set RADLIB_SERVICE_E2E=1 to run against the Task Scheduler")
	}
	ctx := context.Background()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const name = "org.radgo.e2e-task"
	log := filepath.Join(t.TempDir(), "task log.txt")
	read := func() string {
		b, _ := os.ReadFile(log)
		return string(b)
	}
	c := Config{Name: name, Description: "radgo test & task", Exec: []string{self}, Args: []string{"e2e-task", log}, Reload: true}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Uninstall(ctx, User, name) })
	info, err := Query(ctx, User, name)
	if err != nil || info.State != Stopped || !info.AutoStart || info.ExitKnown {
		t.Fatalf("Query after Install = %+v, %v", info, err)
	}
	if err := Reload(ctx, User, name); !errors.Is(err, ErrNotRunning) {
		t.Errorf("Reload when stopped = %v, want ErrNotRunning", err)
	}
	if err := Start(ctx, User, name); err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		if strings.Contains(read(), "e2e started") {
			break
		}
		if i == 100 {
			in, err := Query(ctx, User, name)
			if in.State == Stopped && !in.ExitKnown {
				t.Skip("the task did not start: no interactive session")
			}
			t.Fatalf("not started: %+v, %v", in, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	waitState(t, User, name, Running)
	if err := Reload(ctx, User, name); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	waitLog(t, "log", "e2e reloaded", read)
	start := time.Now()
	if err := Stop(ctx, User, name); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("Stop took %v: the stop event did not reach the program", d)
	}
	if got := read(); !strings.Contains(got, "e2e stopping") {
		t.Errorf("no graceful stop:\n%s", got)
	}
	info = waitState(t, User, name, Stopped)
	if !info.ExitKnown || info.ExitCode != 0 {
		t.Errorf("after Stop: %+v", info)
	}
	// A reinstall with other arguments while the program runs: Reload
	// and Stop still ask the one that runs.
	if err := Start(ctx, User, name); err != nil {
		t.Fatal(err)
	}
	stops := strings.Count(read(), "e2e stopping")
	for i := 0; strings.Count(read(), "e2e started") < 2; i++ {
		if i == 100 {
			t.Fatalf("not started again:\n%s", read())
		}
		time.Sleep(100 * time.Millisecond)
	}
	changed := c
	changed.Args = []string{"e2e-task", log + ".2"}
	if err := Install(ctx, changed); err != nil {
		t.Fatalf("Install over a running task: %v", err)
	}
	reloads := strings.Count(read(), "e2e reloaded")
	if err := Reload(ctx, User, name); err != nil {
		t.Errorf("Reload after a reinstall: %v", err)
	}
	for i := 0; strings.Count(read(), "e2e reloaded") == reloads; i++ {
		if i == 100 {
			t.Errorf("after a reinstall, no reload:\n%s", read())
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := Stop(ctx, User, name); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(read(), "e2e stopping"); got != stops+1 {
		t.Errorf("after a reinstall, no graceful stop:\n%s", read())
	}
	c.Start = StartManual
	if err := Install(ctx, c); err != nil {
		t.Fatalf("Install again: %v", err)
	}
	if info, err = Query(ctx, User, name); err != nil || info.AutoStart {
		t.Errorf("StartManual: %+v, %v", info, err)
	}
	if err := Uninstall(ctx, User, name); err != nil {
		t.Fatal(err)
	}
	waitState(t, User, name, NotInstalled)
	if err := Uninstall(ctx, User, name); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("second Uninstall = %v", err)
	}
}
