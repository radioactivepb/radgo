package service

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestInheritedSocketsByHand(t *testing.T) {
	// The variable without launchd behind it: no sockets, and whatever
	// launchd says about this process, no crash and no variable left.
	t.Setenv(launchdSocketsEnv, "org.radgo.none")
	socks, err := inheritSockets()
	if len(socks) != 0 {
		t.Errorf("got %d sockets, %v", len(socks), err)
	}
	t.Log("launch_activate_socket:", err)
	if _, ok := os.LookupEnv(launchdSocketsEnv); ok {
		t.Error("variable not removed")
	}
}

func TestBundledOutsideABundle(t *testing.T) {
	ctx := context.Background()
	for _, scope := range []Scope{User, System} {
		err := RegisterBundled(ctx, scope, "org.radgo.none")
		if errors.Is(err, ErrUnsupported) {
			t.Skip(err)
		}
		if !errors.Is(err, ErrNotInstalled) {
			t.Errorf("Register %v = %v, want ErrNotInstalled", scope, err)
		}
		st, err := QueryBundled(ctx, scope, "org.radgo.none")
		if err != nil || (st != BundleNotFound && st != BundleNotRegistered) {
			t.Errorf("Query %v = %v, %v", scope, st, err)
		}
		err = UnregisterBundled(ctx, scope, "org.radgo.none")
		t.Log("Unregister:", err)
		if err == nil {
			t.Errorf("Unregister %v of nothing succeeded", scope)
		}
	}
}

// TestE2EDarwinSockets has launchd open a TCP and then also a Unix socket
// for the service: an agent, or a daemon when run as root.
func TestE2EDarwinSockets(t *testing.T) {
	if os.Getenv("RADLIB_SERVICE_E2E") != "1" {
		t.Skip("set RADLIB_SERVICE_E2E=1 to run against launchd")
	}
	ctx := context.Background()
	prog, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const name = "org.radgo.e2e-sockets"
	scope := User
	if os.Geteuid() == 0 {
		scope = System
		dir := "/Library/Application Support/radgo-service-e2e-sockets"
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		b, err := os.ReadFile(prog)
		if err != nil {
			t.Fatal(err)
		}
		prog = filepath.Join(dir, "e2e")
		if err := os.WriteFile(prog, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A port that was free a moment ago.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := "127.0.0.1:" + strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	sock := "/tmp/radgo-e2e-sockets.sock"
	t.Cleanup(func() { os.Remove(sock) }) // launchd leaves the file
	c := Config{Name: name, Exec: []string{prog, "-test.run=^$"}, Env: []string{"SERVICE_TEST_CHILD=service"},
		Scope: scope, Start: StartManual, Listen: []Listen{{Network: "tcp", Address: addr}}}
	t.Cleanup(func() { Uninstall(ctx, scope, name) })
	install := func() {
		t.Helper()
		if err := Install(ctx, c); err != nil {
			t.Fatal(err)
		}
		if info, err := Query(ctx, scope, name); err != nil || info.State != Stopped {
			t.Errorf("after Install: %+v, %v", info, err)
		}
	}
	dial := func(network, address string) {
		conn, err := net.DialTimeout(network, address, 5*time.Second)
		if err != nil {
			t.Errorf("dial %s: %v", address, err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(10 * time.Second))
		b, err := io.ReadAll(conn)
		if string(b) != "hello from e2e\n" {
			t.Errorf("%s answered %q, %v", address, b, err)
		}
	}
	// TCP only: Install opens the socket, and a connection starts the
	// service.
	install()
	dial("tcp", addr)
	waitState(t, scope, name, Running)
	if err := Stop(ctx, scope, name); err != nil {
		t.Fatal(err)
	}
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		conn.Close()
		t.Error("the socket still listens after Stop")
	}
	// With a Unix socket launchd starts the job as soon as it loads it,
	// so Install leaves that to Start.
	c.Listen = append(c.Listen, Listen{Name: "ctl", Network: "unix", Address: sock})
	install()
	for range 2 { // the second time the path is left from the first
		if err := Start(ctx, scope, name); err != nil {
			t.Fatal(err)
		}
		dial("tcp", addr)
		dial("unix", sock)
		if err := Stop(ctx, scope, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := Uninstall(ctx, scope, name); err != nil {
		t.Fatal(err)
	}
}
