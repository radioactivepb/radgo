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

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

func TestIsolateSession(t *testing.T) {
	t.Setenv("DISPLAY", ":0")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("DBUS_STARTER_ADDRESS", "unix:path=/run/user/1000/bus")
	t.Setenv(testutil.SessionBusEnv, "unix:path=/run/user/1000/bus")
	t.Setenv(testutil.SystemBusEnv, "unix:path=/run/dbus/system_bus_socket")
	rt := testutil.IsolateSession(t)
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET", "DBUS_STARTER_ADDRESS", "DBUS_STARTER_BUS_TYPE"} {
		if v, ok := os.LookupEnv(k); ok {
			t.Errorf("%s=%q still set", k, v)
		}
	}
	if got := os.Getenv("XDG_RUNTIME_DIR"); got != rt {
		t.Errorf("XDG_RUNTIME_DIR = %q, want %q", got, rt)
	}
	// Windows has no Unix permission bits: Stat reports 0777 for a
	// directory, and the directory is private through the per-user temp
	// folder's ACL instead, so only check the mode elsewhere.
	if st, err := os.Stat(rt); err != nil || !st.IsDir() ||
		(runtime.GOOS != "windows" && st.Mode().Perm() != 0o700) {
		t.Errorf("runtime dir: %v %v", st, err)
	}
	for _, k := range []string{testutil.SessionBusEnv, testutil.SystemBusEnv} {
		// The path is escaped as D-Bus addresses are: on Windows the
		// drive colon becomes %3a ("C%3a\\Users\\...").
		v := os.Getenv(k)
		p, ok := strings.CutPrefix(v, "unix:path=")
		if ok {
			p, err := url.PathUnescape(p)
			ok = err == nil && strings.HasPrefix(p, rt)
		}
		if !ok {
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

// probeService installs a D-Bus service file for org.radlib.Probe where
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
	err := os.WriteFile(filepath.Join(svc, "org.radlib.Probe.service"),
		[]byte("[D-BUS Service]\nName=org.radlib.Probe\nExec="+script+"\n"), 0o644)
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
	_, err = bus.Call(context.Background(), "org.radlib.Probe", "/", "org.radlib.Probe", "Ping", "")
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

// TestMakeRemovable checks that a tree with read-only and unreadable
// directories, and a symlink out of the tree, is removed by TempDir's
// cleanup without touching the symlink's target.
func TestMakeRemovable(t *testing.T) {
	outside := t.TempDir()
	os.Chmod(outside, 0o555)
	t.Cleanup(func() { os.Chmod(outside, 0o755) })
	var dir string
	t.Run("tree", func(t *testing.T) {
		dir = filepath.Join(t.TempDir(), "x")
		testutil.MakeRemovable(t, dir)
		os.MkdirAll(filepath.Join(dir, "a/b/c"), 0o755)
		os.WriteFile(filepath.Join(dir, "a/b/c/f"), []byte("x"), 0o444)
		os.Symlink(outside, filepath.Join(dir, "a/out"))
		os.Chmod(filepath.Join(dir, "a/b/c"), 0o555)
		os.Chmod(filepath.Join(dir, "a/b"), 0o000)
		os.Chmod(filepath.Join(dir, "a"), 0o500)
		os.Chmod(dir, 0o555)
	})
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("tree left behind: %v", err)
	}
	if st, err := os.Stat(outside); err != nil || st.Mode().Perm() != 0o555 {
		t.Errorf("symlink target changed: %v %v", st, err)
	}
}

// TestDesktopTestsIsolated is the guard for #187. Every package whose
// tests reach sys/dbus (directly or through sys/portal and the like)
// must run them under testutil.IsolatedMain, and no test outside this
// package may run dbus-daemon itself: the stock session configuration
// starts the user's real desktop services. The package graph is read
// from the import lines of every file, whatever its build tags.
func TestDesktopTestsIsolated(t *testing.T) {
	root := moduleRoot(t)
	const mod = "git.radon.win/radon/radgo/radlib/"
	type pkg struct {
		imports  []string // module packages, as directories relative to root
		tImports []string // the same, imported by the tests
		tests    bool
		testMain string // the call in TestMain, if any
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
		mode := parser.ImportsOnly
		if isTest {
			mode = 0
			pk.tests = true
		}
		f, err := parser.ParseFile(fset, p, nil, mode)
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
		}
		if !isTest {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if n.Name.Name == "TestMain" && n.Recv == nil && n.Body != nil {
					for _, s := range n.Body.List {
						if es, ok := s.(*ast.ExprStmt); ok {
							if call, ok := es.X.(*ast.CallExpr); ok {
								if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
									pk.testMain = sel.Sel.Name
								}
							}
						}
					}
				}
			case *ast.BasicLit:
				if rel != "internal/testutil" && n.Kind == token.STRING && strings.Contains(n.Value, "dbus-daemon") {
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
	const target = "sys/dbus"
	memo := map[string]bool{}
	var reaches func(string, []string) bool
	reaches = func(dir string, stack []string) bool {
		if dir == target {
			return true
		}
		if v, ok := memo[dir]; ok {
			return v
		}
		if slices.Contains(stack, dir) {
			return false
		}
		memo[dir] = false
		pk := pkgs[dir]
		if pk == nil {
			return false
		}
		for _, im := range pk.imports {
			if reaches(im, append(stack, dir)) {
				memo[dir] = true
				return true
			}
		}
		return false
	}
	if pkgs[target] == nil {
		t.Fatalf("no %s under %s", target, root)
	}
	n := 0
	for dir, pk := range pkgs {
		if !pk.tests || dir == "internal/testutil" {
			continue
		}
		// A test binary holds the package, its tests and their imports;
		// the imports of those imports' own tests are not in it.
		if !slices.ContainsFunc(append([]string{dir}, pk.tImports...), func(d string) bool { return reaches(d, nil) }) {
			continue
		}
		n++
		if pk.testMain != "IsolatedMain" {
			t.Errorf("%s: its tests can reach the desktop session (it imports %s) but TestMain does not call testutil.IsolatedMain", dir, target)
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
		// package's own subtree, radlib/.
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, "radlib")
		}
		up := filepath.Dir(dir)
		if up == dir {
			t.Skip("no go.mod above the test")
		}
		dir = up
	}
}
