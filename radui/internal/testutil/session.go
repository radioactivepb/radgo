// Package testutil keeps radui's tests away from the user's desktop
// session. It is radlib-go's internal/testutil session helpers (radlib
// #187), which radui cannot import, ported for radui #102. Tests only:
// nothing outside _test.go files and test helper packages may import it.
package testutil

// Desktop session isolation (radlib #187, radui #102).
//
// A test must never reach the user's desktop session: the session or
// system D-Bus, the XDG desktop portals, the notification server, the
// keyring, global shortcuts or the display. Two ways reached it before:
//
//   - The test inherited DBUS_SESSION_BUS_ADDRESS (or found
//     $XDG_RUNTIME_DIR/bus, which sys/dbus falls back to) and talked to
//     the real bus.
//   - The test ran a private `dbus-daemon --session`. The stock session
//     configuration lists the installed services (/usr/share/dbus-1/
//     services), so a call to a name nobody owned started the real
//     xdg-desktop-portal, its KDE or GNOME backend, the document portal
//     or a notification daemon on the private bus. They inherited the
//     user's WAYLAND_DISPLAY and DISPLAY and acted on the real desktop
//     (a global shortcut was registered in KDE), and the document portal
//     mounted its FUSE filesystem in the test's XDG_RUNTIME_DIR.
//
// IsolateSession closes the first way and StartBus the second: its bus
// has no service directories, so nothing is ever activated. Packages
// whose tests use D-Bus also call IsolatedMain from TestMain, so a test
// that forgets the helpers still cannot reach the session; a test in
// this package checks that they do.

import (
	"bufio"
	"bytes"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// Environment variables that name a bus. IsolateSession points both at
// a socket that does not exist; StartBus points one at a private bus.
const (
	SessionBusEnv = "DBUS_SESSION_BUS_ADDRESS"
	SystemBusEnv  = "DBUS_SYSTEM_BUS_ADDRESS"
)

// sessionUnset lists the variables that lead to the desktop by other
// means: D-Bus activation's own variables, the display servers, and
// (radui) the accessibility bus and the IBus daemon's address.
var sessionUnset = []string{
	"DBUS_STARTER_ADDRESS",
	"DBUS_STARTER_BUS_TYPE",
	"DISPLAY",
	"WAYLAND_DISPLAY",
	"WAYLAND_SOCKET",
	"AT_SPI_BUS_ADDRESS",
	"IBUS_ADDRESS",
	"IBUS_ADDRESS_FILE",
}

// E2EEnv opts in to the end-to-end tests, which open windows on the
// display server that DISPLAY or WAYLAND_DISPLAY names (a headless
// compositor or Xvfb, see the README). While it is set the isolation
// keeps the display variables; everything else is still cut off.
const E2EEnv = "RADUI_E2E"

// displayVars are the variables E2EEnv keeps.
var displayVars = map[string]bool{"DISPLAY": true, "WAYLAND_DISPLAY": true, "WAYLAND_SOCKET": true}

// ownBuses holds the addresses of the buses StartBus is running, so that
// IsolateSession leaves a test's own bus in place when it is called
// again (by a second StartBus, or in a subtest).
var ownBuses sync.Map // address -> struct{}

// IsolateSession cuts tb off from the desktop session for the rest of
// the test: XDG_RUNTIME_DIR becomes a new private directory,
// XDG_CONFIG_HOME a directory in it that does not exist,
// DBUS_SESSION_BUS_ADDRESS and DBUS_SYSTEM_BUS_ADDRESS name a socket in
// it that does not exist (unless they already name a bus StartBus
// started), and DISPLAY, WAYLAND_DISPLAY, WAYLAND_SOCKET, the D-Bus
// starter variables, AT_SPI_BUS_ADDRESS, IBUS_ADDRESS and
// IBUS_ADDRESS_FILE are unset (the display variables stay when E2EEnv
// is set, a relative WAYLAND_DISPLAY made absolute in the old runtime
// directory). It uses tb.Setenv, so the test must not
// be parallel. It returns the runtime directory.
func IsolateSession(tb testing.TB) string {
	tb.Helper()
	dir := shortTempDir(tb, "radui-rt")
	for k, v := range isolatedEnv(dir) {
		if v == "" {
			unsetenv(tb, k)
			continue
		}
		if (k == SessionBusEnv || k == SystemBusEnv) && isOwnBus(os.Getenv(k)) {
			continue
		}
		tb.Setenv(k, v)
	}
	return dir
}

// isolatedEnv is the environment IsolateSession and IsolatedMain set, an
// empty value meaning unset.
func isolatedEnv(dir string) map[string]string {
	none := "unix:path=" + escapeAddr(filepath.Join(dir, "no-bus"))
	env := map[string]string{
		"XDG_RUNTIME_DIR": dir,
		SessionBusEnv:     none,
		SystemBusEnv:      none,
		// An empty configuration directory: IBus clients find the
		// running daemon through an address file under it
		// (ibus/bus/<machine-id>-<host>-<display>).
		"XDG_CONFIG_HOME": filepath.Join(dir, "config"),
		// Data folders too, so no test (a DocumentController adding to
		// the recent-files list, say) writes the user's own files, as
		// radlib sys/recent's tests do.
		"XDG_DATA_HOME": filepath.Join(dir, "data"),
		"APPDATA":       filepath.Join(dir, "data"),
		"LOCALAPPDATA":  filepath.Join(dir, "data"),
	}
	for _, k := range sessionUnset {
		if os.Getenv(E2EEnv) != "" && displayVars[k] {
			continue
		}
		env[k] = ""
	}
	// A relative WAYLAND_DISPLAY names a socket in the runtime directory
	// this replaces: keep pointing at the compositor the person started
	// (#288). A Wayland socket is a Unix path, so path, not filepath:
	// filepath would use backslashes on Windows (#323).
	if wd, rt := os.Getenv("WAYLAND_DISPLAY"), os.Getenv("XDG_RUNTIME_DIR"); os.Getenv(E2EEnv) != "" && wd != "" && !path.IsAbs(wd) && rt != "" {
		env["WAYLAND_DISPLAY"] = path.Join(rt, wd)
	}
	return env
}

func isOwnBus(addr string) bool {
	_, ok := ownBuses.Load(addr)
	return ok
}

// unsetenv unsets k for the rest of the test and restores it after.
func unsetenv(tb testing.TB, k string) {
	tb.Setenv(k, "") // records the old value, and fails a parallel test
	os.Unsetenv(k)
}

// shortTempDir makes a private directory that is removed when the test
// ends. Unlike tb.TempDir its path is short (a unix socket path has room
// for about 100 bytes) and has no '=' from subtest names.
func shortTempDir(tb testing.TB, prefix string) string {
	tb.Helper()
	dir, err := os.MkdirTemp("", prefix)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// StartBus isolates the session (IsolateSession), starts a private
// dbus-daemon owned by the test and points the variable env
// (SessionBusEnv or SystemBusEnv) at it. It skips the test if
// dbus-daemon is not installed. The bus activates no services, so a call
// to a name that nobody owns fails at once with ServiceUnknown, as on a
// desktop without that service; the daemon is stopped when the test
// ends. StartBus returns the path of the bus's socket; its address is
// "unix:path=" and that path, escaped.
//
// It replaces `dbus-daemon --session`, which starts the user's real
// desktop services (see the package comment on session isolation).
func StartBus(tb testing.TB, env string) string {
	tb.Helper()
	sock, _ := StartStoppableBus(tb, env)
	return sock
}

// StartStoppableBus is StartBus that also returns stop, which kills the
// daemon at once, as a crash of the bus would, and waits for it to be
// gone. Only the first call does anything.
func StartStoppableBus(tb testing.TB, env string) (sock string, stop func()) {
	tb.Helper()
	if env != SessionBusEnv && env != SystemBusEnv {
		tb.Fatalf("StartBus: %q names no bus", env)
	}
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil || runtime.GOOS == "windows" {
		tb.Skip("no dbus-daemon")
	}
	rt := IsolateSession(tb)
	dir := shortTempDir(tb, "radui-bus")
	sock = filepath.Join(dir, "bus")
	addr := "unix:path=" + escapeAddr(sock)
	conf := filepath.Join(dir, "bus.conf")
	if err := os.WriteFile(conf, []byte(busConfig(addr)), 0o600); err != nil {
		tb.Fatal(err)
	}
	// The daemon prints its address on the pipe once it listens, so no
	// polling and no time bound: if it dies the pipe closes.
	r, w, err := os.Pipe()
	if err != nil {
		tb.Fatal(err)
	}
	defer r.Close()
	var stderr bytes.Buffer
	cmd := exec.Command(daemon, "--config-file="+conf, "--nofork", "--print-address=3")
	cmd.ExtraFiles = []*os.File{w}
	cmd.Stderr = &stderr
	// Nothing from the user's environment: the daemon starts no
	// services, but if one were started it would find no session.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "XDG_RUNTIME_DIR=" + rt}
	cmd.Dir = dir
	dieWithParent(cmd)
	err = cmd.Start()
	w.Close()
	if err != nil {
		tb.Fatal(err)
	}
	stop = sync.OnceFunc(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	tb.Cleanup(func() {
		stop()
		ownBuses.Delete(addr)
	})
	if _, err := bufio.NewReader(r).ReadString('\n'); err != nil {
		stop()
		tb.Fatalf("dbus-daemon didn't come up: %v %s", err, stderr.String())
	}
	ownBuses.Store(addr, struct{}{})
	tb.Setenv(env, addr)
	return sock, stop
}

// busConfig is a bus that listens on addr and lets every connection own
// any name and talk to any other. Unlike the stock session.conf it names
// no service directories (<standard_session_servicedirs/>, <servicedir>),
// so the bus never starts a service.
func busConfig(addr string) string {
	return `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>` + addr + `</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`
}

// escapeAddr escapes a value for a D-Bus address. The result has only
// the "optionally escaped" bytes and %xx, so it is also safe in XML.
func escapeAddr(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9',
			c == '-', c == '_', c == '/', c == '.', c == '\\', c == '*':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02x", c)
		}
	}
	return b.String()
}

// IsolatedMain runs the tests of a package that uses D-Bus, portals or
// other desktop services with the session cut off for the whole test
// binary, as IsolateSession does for one test, and exits. Use it as
//
//	func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
//
// It also pins the locale to en_US (localeEnv), so tests that check
// built-in text, dates or numbers do not depend on the developer's.
//
// Tests that need a bus still start their own with StartBus. A live test
// against a real service takes its address from its own variable (for
// example KEYRING_TEST_BUS), which IsolatedMain leaves alone.
func IsolatedMain(m *testing.M) { os.Exit(IsolatedRun(m)) }

// IsolatedRun is IsolatedMain for a TestMain that must do more than
// run the tests, such as keeping the main thread for AppKit on macOS:
// it isolates the session, runs m and returns its exit code. Call it
// where TestMain would call m.Run.
func IsolatedRun(m *testing.M) int {
	dir, err := os.MkdirTemp("", "radui-rt")
	if err != nil {
		fmt.Fprintln(os.Stderr, "testutil:", err)
		return 1
	}
	env := isolatedEnv(dir)
	maps.Copy(env, localeEnv)
	for k, v := range env {
		if v == "" {
			os.Unsetenv(k)
		} else {
			os.Setenv(k, v)
		}
	}
	code := m.Run()
	// Under -v, say that the tests returned and how the teardown went:
	// go test prints no exit status when the binary wrote output, so a
	// binary that dies after its last test shows only FAIL (#324). These
	// lines tell a death inside m.Run (neither printed) from one in the
	// teardown or at exit.
	err = os.RemoveAll(dir)
	if testing.Verbose() {
		fmt.Fprintf(os.Stderr, "testutil: m.Run returned %d\n", code)
		if err != nil {
			fmt.Fprintln(os.Stderr, "testutil: removing the runtime directory:", err)
		}
		fmt.Fprintf(os.Stderr, "testutil: exiting with %d\n", code)
	}
	return code
}

// localeEnv is the fixed locale IsolatedMain sets, an empty value
// meaning unset. A Root shows its built-in text, dates and numbers in
// the environment's locale (#268), and the tests expect English (en_US)
// whatever the developer's own locale is. A test that needs another
// sets the variables itself (t.Setenv) or calls Root.SetLocale.
// IsolateSession leaves the locale alone, so such a test may call it
// after setting them.
var localeEnv = map[string]string{
	"LANG":        "en_US.UTF-8",
	"LANGUAGE":    "",
	"LC_ALL":      "",
	"LC_MESSAGES": "",
	"LC_TIME":     "",
	"LC_NUMERIC":  "",
	"LC_MONETARY": "",
	"LC_COLLATE":  "",
	"LC_CTYPE":    "",
}
