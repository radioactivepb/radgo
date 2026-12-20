package service

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// e2eService is the service body the end-to-end tests install: it logs a
// line with a tick attribute and answers on any socket it inherits.
func e2eService() int {
	err := Run(func(ctx context.Context, n *Notifier) error {
		log := slog.New(NewLogHandler("org.radgo.e2e", nil))
		log.Info("e2e started", "tick", 1, "managed", n.Managed())
		socks, err := InheritedSockets()
		if err != nil {
			return err
		}
		for _, s := range socks {
			l, err := s.Listener()
			if err != nil {
				return err
			}
			go func() {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					io.WriteString(c, "hello from e2e\n")
					c.Close()
				}
			}()
		}
		<-ctx.Done()
		log.Info("e2e stopping")
		return nil
	}, nil)
	if err != nil {
		return 1
	}
	return 0
}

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

func waitState(t *testing.T, scope Scope, name string, want State) Info {
	t.Helper()
	var info Info
	var err error
	for i := 0; i < 100; i++ {
		info, err = Query(context.Background(), scope, name)
		if err == nil && info.State == want {
			return info
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("Query = %+v, %v; want %v", info, err, want)
	return info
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
		Env: []string{"SERVICE_TEST_CHILD=service"}, Scope: System, Notify: true}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Uninstall(ctx, System, name) })
	unit := filepath.Join("/etc/systemd/system", name+".service")
	if out, err := exec.Command("systemd-analyze", "verify", "--man=no", unit).CombinedOutput(); err != nil || len(strings.TrimSpace(string(out))) > 0 {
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
	if err := Stop(ctx, System, name); err != nil {
		t.Fatal(err)
	}
	waitState(t, System, name, Stopped)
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
		Scope: System, Start: StartManual, Listen: []Listen{{Network: "tcp", Address: "127.0.0.1:47812"}}}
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
	waitState(t, System, name, Running)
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
	if err := Uninstall(ctx, User, name); err != nil {
		t.Fatal(err)
	}
	waitState(t, User, name, NotInstalled)
}
