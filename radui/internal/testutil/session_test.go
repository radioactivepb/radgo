package testutil_test

import (
	"bufio"
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// busInDir reports whether the D-Bus address addr is a unix socket in
// dir. The path is escaped as D-Bus addresses are: on Windows the drive
// colon becomes %3a ("C%3a\\Users\\..."), so it is unescaped first.
func busInDir(addr, dir string) bool {
	p, ok := strings.CutPrefix(addr, "unix:path=")
	if !ok {
		return false
	}
	p, err := url.PathUnescape(p)
	return err == nil && strings.HasPrefix(p, dir)
}

func TestIsolateSession(t *testing.T) {
	t.Setenv(testutil.E2EEnv, "")
	t.Setenv("AT_SPI_BUS_ADDRESS", "unix:path=/run/user/1000/at-spi/bus")
	t.Setenv("IBUS_ADDRESS", "unix:path=/home/u/.cache/ibus/dbus-x")
	t.Setenv("IBUS_ADDRESS_FILE", "/home/u/.config/ibus/bus/x")
	t.Setenv("XDG_CONFIG_HOME", "/home/u/.config")
	t.Setenv("XDG_DATA_HOME", "/home/u/.local/share")
	t.Setenv("DISPLAY", ":0")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("DBUS_STARTER_ADDRESS", "unix:path=/run/user/1000/bus")
	t.Setenv(testutil.SessionBusEnv, "unix:path=/run/user/1000/bus")
	t.Setenv(testutil.SystemBusEnv, "unix:path=/run/dbus/system_bus_socket")
	rt := testutil.IsolateSession(t)
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET", "DBUS_STARTER_ADDRESS", "DBUS_STARTER_BUS_TYPE",
		"AT_SPI_BUS_ADDRESS", "IBUS_ADDRESS", "IBUS_ADDRESS_FILE"} {
		if v, ok := os.LookupEnv(k); ok {
			t.Errorf("%s=%q still set", k, v)
		}
	}
	if got := os.Getenv("XDG_RUNTIME_DIR"); got != rt {
		t.Errorf("XDG_RUNTIME_DIR = %q, want %q", got, rt)
	}
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "APPDATA", "LOCALAPPDATA"} {
		if got := os.Getenv(k); !strings.HasPrefix(got, rt) {
			t.Errorf("%s = %q, not in the test's runtime directory", k, got)
		}
	}
	// Windows has no Unix permission bits: Stat reports 0777 for a
	// directory, and the directory is private through the per-user temp
	// folder's ACL instead, so only check the mode elsewhere.
	if st, err := os.Stat(rt); err != nil || !st.IsDir() ||
		(runtime.GOOS != "windows" && st.Mode().Perm() != 0o700) {
		t.Errorf("runtime dir: %v %v", st, err)
	}
	for _, k := range []string{testutil.SessionBusEnv, testutil.SystemBusEnv} {
		if v := os.Getenv(k); !busInDir(v, rt) {
			t.Errorf("%s = %q, not in the test's runtime directory", k, v)
		}
	}
	if c, err := dbus.Dial(); err == nil {
		c.Close()
		t.Error("Dial reached a session bus")
	}
	if c, err := dbus.DialSystem(); err == nil {
		c.Close()
		t.Error("DialSystem reached a system bus")
	}
}

// probeService installs a D-Bus service file for org.radui.Probe where
// a session bus looks for services (XDG_DATA_HOME and XDG_DATA_DIRS) and
// returns the file the service creates when a bus starts it.
func probeService(t *testing.T) string {
	if runtime.GOOS == "windows" {
		t.Skip("no shell")
	}
	data := t.TempDir()
	marker := filepath.Join(data, "activated")
	script := filepath.Join(data, "probe")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n: > '"+marker+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	svc := filepath.Join(data, "dbus-1", "services")
	os.MkdirAll(svc, 0o755)
	err := os.WriteFile(filepath.Join(svc, "org.radui.Probe.service"),
		[]byte("[D-BUS Service]\nName=org.radui.Probe\nExec="+script+"\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_DATA_DIRS", data)
	return marker
}

func callProbe(t *testing.T, addr string) error {
	network, a, err := dbus.ParseAddress(addr)
	if err != nil {
		t.Fatal(err)
	}
	c, err := dbus.DialAddr(network, a)
	if err != nil {
		t.Fatal(err)
	}
	bus := dbus.NewClient(c)
	defer bus.Close()
	_, err = bus.Call(context.Background(), "org.radui.Probe", "/", "org.radui.Probe", "Ping", "")
	return err
}

// StartBus's bus starts no services: a call to an installed service that
// is not running fails with ServiceUnknown and the service never runs.
func TestStartBusActivatesNothing(t *testing.T) {
	marker := probeService(t)
	testutil.StartBus(t, testutil.SessionBusEnv)
	err := callProbe(t, os.Getenv(testutil.SessionBusEnv))
	var ce *dbus.CallError
	if !errors.As(err, &ce) || ce.Name != dbus.ErrNameServiceUnknown {
		t.Errorf("call to an installed service: %v, want ServiceUnknown", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the bus started the service")
	}
}

// The control for TestStartBusActivatesNothing: the stock session
// configuration, which the tests used before #187, does start the probe.
// So the probe would catch a StartBus that activated services.
func TestStockSessionBusActivates(t *testing.T) {
	marker := probeService(t)
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	rt := testutil.IsolateSession(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	sock := filepath.Join(rt, "stock")
	cmd := exec.Command(daemon, "--session", "--nofork", "--address=unix:path="+sock, "--print-address=3")
	cmd.ExtraFiles = []*os.File{w}
	err = cmd.Start()
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	addr, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if err := callProbe(t, strings.TrimSpace(addr)); err == nil {
		t.Error("probe answered")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the stock session bus did not start the probe: %v", err)
	}
}

func TestStartBusBoth(t *testing.T) {
	sess := testutil.StartBus(t, testutil.SessionBusEnv)
	sys := testutil.StartBus(t, testutil.SystemBusEnv)
	if sess == sys {
		t.Fatal("one bus for both")
	}
	// A second IsolateSession, as in a subtest, keeps the test's buses.
	testutil.IsolateSession(t)
	for _, dial := range []func() (*dbus.Conn, error){dbus.Dial, dbus.DialSystem} {
		c, err := dial()
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
	}
}

// radlibDesktop lists the radlib-go packages that reach D-Bus (sys/dbus
// and the packages built on it, as of radlib v1.0.0). A radui package
// that imports one of them, or a radui package that does, can reach the
// desktop session.
var radlibDesktop = []string{
	"sys/dbus", "sys/portal", "sys/notify", "sys/tray", "sys/keyring", "sys/hotkey",
	"sys/netmon", "sys/assoc", "sys/autostart", "sys/idle", "sys/mpris", "sys/power",
}

// TestDesktopTestsIsolated is the guard for #102 (radlib #187). Every
// package whose tests can reach D-Bus (through radlib's sys packages or
// radui's own internal/ibus) must run them under testutil.IsolatedMain
// (or IsolatedRun, in a TestMain that keeps the main thread), in every
// TestMain it has, whatever the file's build tags; and no file outside
// this package may run dbus-daemon itself: the stock session
// configuration starts the user's real desktop services. The package
// graph is read from the import lines of every file, whatever its build
// tags.
func TestDesktopTestsIsolated(t *testing.T) {
	root := moduleRoot(t)
	const mod = "git.radon.win/radon/radgo/radui/"
	const radlib = "git.radon.win/radon/radgo/radlib/"
	type pkg struct {
		imports   []string // module packages, as directories relative to root
		tImports  []string // the same, imported by the tests
		desktop   bool     // imports a radlibDesktop package
		tDesktop  bool     // its tests do
		tests     bool
		testMains []string // per TestMain, the isolating call it makes ("" for none)
	}
	pkgs := map[string]*pkg{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		rel, _ := filepath.Rel(root, filepath.Dir(p))
		rel = filepath.ToSlash(rel)
		pk := pkgs[rel]
		if pk == nil {
			pk = &pkg{}
			pkgs[rel] = pk
		}
		isTest := strings.HasSuffix(name, "_test.go")
		if isTest {
			pk.tests = true
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		for _, im := range f.Imports {
			path, _ := strconv.Unquote(im.Path.Value)
			if dep, ok := strings.CutPrefix(path, mod); ok {
				if isTest {
					pk.tImports = append(pk.tImports, dep)
				} else {
					pk.imports = append(pk.imports, dep)
				}
			}
			if dep, ok := strings.CutPrefix(path, radlib); ok && slices.Contains(radlibDesktop, dep) {
				if isTest {
					pk.tDesktop = true
				} else {
					pk.desktop = true
				}
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if isTest && n.Name.Name == "TestMain" && n.Recv == nil && n.Body != nil {
					call := ""
					ast.Inspect(n.Body, func(n ast.Node) bool {
						if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "IsolatedMain" || sel.Sel.Name == "IsolatedRun") {
							if id, ok := sel.X.(*ast.Ident); ok && id.Name == "testutil" {
								call = sel.Sel.Name
							}
						}
						return true
					})
					pk.testMains = append(pk.testMains, call)
				}
			case *ast.BasicLit:
				if rel != "internal/testutil" && n.Kind == token.STRING && strings.Contains(n.Value, `"dbus-daemon`) {
					t.Errorf("%s: runs dbus-daemon itself; use testutil.StartBus", fset.Position(n.Pos()))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	memo := map[string]bool{}
	var reaches func(string, []string) bool
	reaches = func(dir string, stack []string) bool {
		if v, ok := memo[dir]; ok {
			return v
		}
		if slices.Contains(stack, dir) {
			return false
		}
		pk := pkgs[dir]
		if pk == nil {
			return false
		}
		if pk.desktop {
			memo[dir] = true
			return true
		}
		for _, im := range pk.imports {
			if reaches(im, append(stack, dir)) {
				memo[dir] = true
				return true
			}
		}
		memo[dir] = false
		return false
	}
	n := 0
	for dir, pk := range pkgs {
		if !pk.tests || dir == "internal/testutil" {
			continue
		}
		// A test binary holds the package, its tests and their imports;
		// the imports of those imports' own tests are not in it.
		if !pk.tDesktop && !slices.ContainsFunc(append([]string{dir}, pk.tImports...), func(d string) bool { return reaches(d, nil) }) {
			continue
		}
		n++
		if len(pk.testMains) == 0 {
			t.Errorf("%s: its tests can reach D-Bus but it has no TestMain calling testutil.IsolatedMain", dir)
		}
		for _, c := range pk.testMains {
			if c == "" {
				t.Errorf("%s: its tests can reach D-Bus but a TestMain does not call testutil.IsolatedMain or IsolatedRun", dir)
			}
		}
	}
	for _, must := range []string{"a11y", "window", "internal/ibus", "widget"} {
		if !reaches(must, nil) {
			t.Errorf("%s does not reach D-Bus; is the scan broken?", must)
		}
	}
	if n < 10 {
		t.Errorf("found only %d packages that use D-Bus; is the scan broken?", n)
	}
}

func moduleRoot(t *testing.T) string {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		// One module holds radlib and radui: the scan covers only this
		// package's own subtree, radui/.
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, "radui")
		}
		up := filepath.Dir(dir)
		if up == dir {
			t.Skip("no go.mod above the test")
		}
		dir = up
	}
}

// With the end-to-end tests opted in, the display a person pointed them
// at stays; the buses are still cut off.
func TestIsolateSessionE2EKeepsDisplay(t *testing.T) {
	t.Setenv(testutil.E2EEnv, "1")
	t.Setenv("DISPLAY", ":99")
	t.Setenv("WAYLAND_DISPLAY", "wayland-1")
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	t.Setenv(testutil.SessionBusEnv, "unix:path=/run/user/1000/bus")
	rt := testutil.IsolateSession(t)
	// The runtime directory changes, so a relative socket name becomes
	// the path of the compositor's socket in the old one (#288).
	if os.Getenv("DISPLAY") != ":99" || os.Getenv("WAYLAND_DISPLAY") != "/run/user/1000/wayland-1" {
		t.Errorf("display variables changed: DISPLAY=%q WAYLAND_DISPLAY=%q", os.Getenv("DISPLAY"), os.Getenv("WAYLAND_DISPLAY"))
	}
	if v := os.Getenv(testutil.SessionBusEnv); !busInDir(v, rt) {
		t.Errorf("session bus %q, not in the test's runtime directory", v)
	}
}

// An absolute WAYLAND_DISPLAY is kept as it is.
func TestIsolateSessionE2EAbsoluteWayland(t *testing.T) {
	t.Setenv(testutil.E2EEnv, "1")
	t.Setenv("WAYLAND_DISPLAY", "/tmp/rt/wayland-3")
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	testutil.IsolateSession(t)
	if got := os.Getenv("WAYLAND_DISPLAY"); got != "/tmp/rt/wayland-3" {
		t.Errorf("WAYLAND_DISPLAY = %q", got)
	}
}
