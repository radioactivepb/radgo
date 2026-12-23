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

func TestE2EDarwinSystem(t *testing.T) {
	if os.Getenv("RADLIB_SERVICE_E2E") != "1" {
		t.Skip("set RADLIB_SERVICE_E2E=1 to run against launchd (with sudo)")
	}
	if os.Geteuid() != 0 {
		t.Skip("System scope needs root (run with sudo)")
	}
	ctx := context.Background()
	dir := "/Library/Application Support/radgo-service-e2e"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "e2e")
	if err := os.WriteFile(prog, b, 0o755); err != nil {
		t.Fatal(err)
	}
	const name = "org.radgo.e2e"
	logPath := "/Library/Logs/" + name + ".log"
	t.Cleanup(func() { os.Remove(logPath) })
	c := Config{Name: name, Exec: []string{prog, "-test.run=^$"}, Env: []string{"SERVICE_TEST_CHILD=service"}, Scope: System, Reload: true}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Uninstall(ctx, System, name) })
	if fi, err := os.Stat(filepath.Join(daemonDir, name+".plist")); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("daemon plist: %v %v", fi.Mode(), err)
	}
	if err := Start(ctx, System, name); err != nil {
		t.Fatal(err)
	}
	info := waitState(t, System, name, Running)
	if info.PID == 0 || !info.AutoStart {
		t.Errorf("Query = %+v", info)
	}
	found := false
	for i := 0; i < 100 && !found; i++ {
		b, _ := os.ReadFile(logPath)
		found = strings.Contains(string(b), "e2e started")
		if !found {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !found {
		t.Error("log file has no start line")
	}
	checkReload(t, System, name, "log file", func() string {
		b, _ := os.ReadFile(logPath)
		return string(b)
	})
	if err := Stop(ctx, System, name); err != nil {
		t.Fatal(err)
	}
	waitState(t, System, name, Stopped)
	if err := Reload(ctx, System, name); !errors.Is(err, ErrNotRunning) {
		t.Errorf("Reload when stopped = %v, want ErrNotRunning", err)
	}
	if err := Uninstall(ctx, System, name); err != nil {
		t.Fatal(err)
	}
	waitState(t, System, name, NotInstalled)
	if err := Uninstall(ctx, System, name); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("second Uninstall = %v", err)
	}
}

func TestDarwinForeignPlist(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if os.Geteuid() == 0 {
		t.Skip("User scope is refused as root")
	}
	dir := filepath.Join(home, "Library", "LaunchAgents")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "org.example.App.plist"), []byte("<?xml?><plist></plist>"), 0o644)
	err := Install(context.Background(), Config{Name: "org.example.App", Exec: []string{"/usr/bin/true"}})
	if !errors.Is(err, ErrExists) {
		t.Fatalf("Install over an autostart plist = %v", err)
	}
	if err := Install(context.Background(), Config{Name: "org.example.App.agent", Exec: []string{"/usr/bin/true"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "org.example.App.agent.plist"))
	if !hasPlistMarker(b) {
		t.Error("written plist has no marker")
	}
	if err := Reload(context.Background(), User, "org.example.App.agent"); !errors.Is(err, ErrNoReload) {
		t.Errorf("Reload without Config.Reload = %v, want ErrNoReload", err)
	}
	if err := Reload(context.Background(), User, "org.example.None"); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("Reload of no service = %v, want ErrNotInstalled", err)
	}
}
