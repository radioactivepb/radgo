package service

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// e2eLinux skips unless RADLIB_SERVICE_E2E=1 and systemd runs.
func e2eLinux(t *testing.T) {
	if os.Getenv("RADLIB_SERVICE_E2E") != "1" {
		t.Skip("set RADLIB_SERVICE_E2E=1 to run against the real service manager")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		t.Skip("systemd is not running")
	}
}

// installProgram copies the test binary to a root-owned folder.
func installProgram(t *testing.T) string {
	t.Helper()
	dir := "/usr/local/libexec/radgo-service-e2e"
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
	p := filepath.Join(dir, "e2e")
	if err := os.WriteFile(p, b, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func journal(unit string) func() string {
	return func() string {
		out, _ := exec.Command("journalctl", "-u", unit, "-o", "cat", "--no-pager", "-n", "20").Output()
		return string(out)
	}
}

// checkUnitReload checks how systemd reloads a unit installed with
// Config.Reload; typ is its Type before systemd 253.
func checkUnitReload(t *testing.T, name, typ string) {
	t.Helper()
	out, err := exec.Command("systemctl", "show", "-p", "Type,CanReload", name).Output()
	if err != nil {
		t.Fatal(err)
	}
	if typ == "notify" {
		ver, err := exec.Command("systemctl", "--version").Output()
		if err != nil {
			t.Fatal(err)
		}
		if f := strings.Fields(string(ver)); len(f) > 1 && systemdVersion(f[1]) >= notifyReloadVersion {
			typ = "notify-reload"
		}
	}
	if s := string(out); !strings.Contains(s, "Type="+typ+"\n") || !strings.Contains(s, "CanReload=yes\n") {
		t.Errorf("unit has %q, want Type=%s and CanReload=yes", s, typ)
	}
}

func TestE2ELinuxSystem(t *testing.T) {
	e2eLinux(t)
	if os.Getuid() != 0 {
		t.Skip("System scope needs root (run with sudo)")
	}
	ctx := context.Background()
	prog := installProgram(t)
	const name = "org.radgo.e2e"
	c := Config{Name: name, Description: "radgo sys/service end-to-end test", Exec: []string{prog, "-test.run=^$"},
		Env: []string{"SERVICE_TEST_CHILD=service"}, Scope: System, Notify: true, Reload: true}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Uninstall(ctx, System, name) })
	unit := filepath.Join("/etc/systemd/system", name+".service")
	// Warnings about other units in the image are not ours: fail on the
	// exit status or on a line that names this unit.
	if out, err := exec.Command("systemd-analyze", "verify", "--man=no", unit).CombinedOutput(); err != nil || strings.Contains(string(out), name) {
		t.Errorf("systemd-analyze verify: %v\n%s", err, out)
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
		out, _ := exec.Command("journalctl", "-u", name, "-o", "json", "--no-pager", "-n", "20").Output()
		found = strings.Contains(string(out), `"TICK":"1"`) && strings.Contains(string(out), `"SYSLOG_IDENTIFIER":"org.radgo.e2e"`)
		if !found {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !found {
		t.Error("journal has no entry with TICK=1")
	}
	checkUnitReload(t, name, "notify")
	checkReload(t, System, name, "journal", journal(name))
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
	if _, err := os.Stat(unit); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("unit file left: %v", err)
	}
}

func TestE2ELinuxSocket(t *testing.T) {
	e2eLinux(t)
	if os.Getuid() != 0 {
		t.Skip("System scope needs root (run with sudo)")
	}
	ctx := context.Background()
	prog := installProgram(t)
	const name = "org.radgo.e2e-sock"
	c := Config{Name: name, Exec: []string{prog, "-test.run=^$"}, Env: []string{"SERVICE_TEST_CHILD=service"},
		Scope: System, Start: StartManual, Reload: true, Listen: []Listen{{Network: "tcp", Address: "127.0.0.1:47812"}}}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Uninstall(ctx, System, name) })
	waitState(t, System, name, Stopped)
	conn, err := net.DialTimeout("tcp", "127.0.0.1:47812", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	conn.Close()
	if line != "hello from e2e\n" {
		t.Fatalf("socket answered %q, %v", line, err)
	}
	// The answer shows that Run has set up its signal handler, which a
	// Type=exec service does not tell systemd.
	checkUnitReload(t, name, "exec")
	checkReload(t, System, name, "journal", journal(name))
	if err := Uninstall(ctx, System, name); err != nil {
		t.Fatal(err)
	}
}

func TestE2ELinuxUser(t *testing.T) {
	e2eLinux(t)
	ctx := context.Background()
	if _, err := Query(ctx, User, "org.radgo.e2e-user"); errors.Is(err, ErrUnsupported) {
		t.Skip("no user service manager here:", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const name = "org.radgo.e2e-user"
	c := Config{Name: name, Exec: []string{self, "-test.run=^$"}, Env: []string{"SERVICE_TEST_CHILD=service"}, Notify: true, Start: StartManual}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Uninstall(ctx, User, name) })
	if err := Start(ctx, User, name); err != nil {
		t.Fatal(err)
	}
	waitState(t, User, name, Running)
	if err := Reload(ctx, User, name); !errors.Is(err, ErrNoReload) {
		t.Errorf("Reload without Config.Reload = %v, want ErrNoReload", err)
	}
	if err := Uninstall(ctx, User, name); err != nil {
		t.Fatal(err)
	}
	waitState(t, User, name, NotInstalled)
}
