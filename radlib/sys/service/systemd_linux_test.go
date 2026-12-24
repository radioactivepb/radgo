package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// fakeSystemd serves the part of org.freedesktop.systemd1 the package
// uses, on a private bus.
type fakeSystemd struct {
	c *dbus.Client

	mu      sync.Mutex
	calls   []string
	units   map[string]*fakeUnit
	badUnit string // a unit systemd refuses to load: StopUnit fails
	nextJob int
	deny    bool   // answer every Manager call with AccessDenied
	fail    string // job result for StartUnit and ReloadUnit, "" means "done"
	version string
	queries int // LoadUnit calls until then runs
	then    func()
}

type fakeUnit struct {
	active  string
	sub     string
	file    string // UnitFileState
	pid     uint32
	code    int32
	status  int32
	present bool
	frag    string // FragmentPath
	vendor  string // a unit file elsewhere, as in /usr/lib/systemd
}

func startFakeSystemd(t *testing.T, env string) *fakeSystemd {
	t.Helper()
	testutil.StartBus(t, env)
	var c *dbus.Client
	var err error
	if env == testutil.SystemBusEnv {
		c, err = dbus.SystemClient()
	} else {
		c, err = dbus.SessionClient()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	f := &fakeSystemd{c: c, units: map[string]*fakeUnit{}, version: "255.4-1ubuntu8.18"}
	m := func(in, out string, fn func(args []any) ([]any, error)) dbus.Method {
		return dbus.Method{In: in, Out: out, Call: func(_ *dbus.Message, args []any) ([]any, error) {
			f.mu.Lock()
			deny := f.deny
			f.mu.Unlock()
			if deny {
				return nil, &dbus.CallError{Name: "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired", Message: "Interactive authentication required."}
			}
			return fn(args)
		}}
	}
	job := func(name, unit string, apply func(u *fakeUnit)) ([]any, error) {
		f.mu.Lock()
		f.calls = append(f.calls, name+" "+unit)
		u := f.unit(unit)
		f.nextJob++
		path := "/org/freedesktop/systemd1/job/" + strconv.Itoa(f.nextJob)
		result := "done"
		if (name == "StartUnit" || name == "ReloadUnit") && f.fail != "" {
			result = f.fail
		} else {
			apply(u)
		}
		id := uint32(f.nextJob)
		f.mu.Unlock()
		go c.Emit(sdPath, sdManager, "JobRemoved", "uoss", id, path, unit, result)
		return []any{path}, nil
	}
	f.c.Export(sdPath, sdManager, &dbus.Interface{Props: map[string]dbus.Prop{
		"Version": {Sig: "s", Get: func() any {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.version
		}},
	}, Methods: map[string]dbus.Method{
		"Subscribe":       m("", "", func([]any) ([]any, error) { return nil, nil }),
		"Reload":          m("", "", func([]any) ([]any, error) { f.log("Reload"); return nil, nil }),
		"ResetFailedUnit": m("s", "", func(a []any) ([]any, error) { f.log("ResetFailedUnit " + a[0].(string)); return nil, nil }),
		"EnableUnitFiles": m("asbb", "ba(sss)", func(a []any) ([]any, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			for _, u := range a[0].([]string) {
				f.calls = append(f.calls, "Enable "+u)
				f.unit(u).file = "enabled"
			}
			return []any{true, []any{}}, nil
		}),
		"DisableUnitFiles": m("asb", "a(sss)", func(a []any) ([]any, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			for _, u := range a[0].([]string) {
				f.calls = append(f.calls, "Disable "+u)
				f.unit(u).file = "disabled"
			}
			return []any{[]any{}}, nil
		}),
		"StartUnit": m("ss", "o", func(a []any) ([]any, error) {
			return job("StartUnit", a[0].(string), func(u *fakeUnit) { u.active, u.pid = "active", 4242 })
		}),
		"ReloadUnit": m("ss", "o", func(a []any) ([]any, error) {
			return job("ReloadUnit", a[0].(string), func(*fakeUnit) {})
		}),
		"RestartUnit": m("ss", "o", func(a []any) ([]any, error) {
			return job("RestartUnit", a[0].(string), func(u *fakeUnit) { u.active = "active" })
		}),
		"StopUnit": m("ss", "o", func(a []any) ([]any, error) {
			f.mu.Lock()
			bad := a[0] == f.badUnit
			f.mu.Unlock()
			if bad {
				return nil, &dbus.CallError{Name: "org.freedesktop.systemd1.NoSuchUnit", Message: "Unit not loaded."}
			}
			return job("StopUnit", a[0].(string), func(u *fakeUnit) { u.active, u.pid, u.code, u.status = "inactive", 0, 1, 0 })
		}),
		"LoadUnit": m("s", "o", func(a []any) ([]any, error) {
			name := a[0].(string)
			p := "/org/freedesktop/systemd1/unit/" + strings.NewReplacer(".", "_2e", "-", "_2d").Replace(name)
			f.mu.Lock()
			if f.queries--; f.queries == 0 {
				f.then()
			}
			f.unit(name)
			f.mu.Unlock()
			prop := func(sig string, get func(u *fakeUnit) any) dbus.Prop {
				return dbus.Prop{Sig: sig, Get: func() any {
					f.mu.Lock()
					defer f.mu.Unlock()
					return get(f.unit(name))
				}}
			}
			f.c.Export(p, sdUnit, &dbus.Interface{Props: map[string]dbus.Prop{
				"LoadState": prop("s", func(u *fakeUnit) any {
					if u.present {
						return "loaded"
					}
					return "not-found"
				}),
				"CanReload": prop("b", func(u *fakeUnit) any {
					b, _ := os.ReadFile(u.frag)
					return strings.Contains(string(b), "\nExecReload=") || strings.Contains(string(b), "\nType=notify-reload\n")
				}),
				"PartOf": prop("as", func(u *fakeUnit) any {
					b, _ := os.ReadFile(u.frag)
					if _, v, ok := strings.Cut(string(b), "\nPartOf="); ok {
						v, _, _ = strings.Cut(v, "\n")
						return []string{v}
					}
					return []string{}
				}),
				"ActiveState":   prop("s", func(u *fakeUnit) any { return u.active }),
				"SubState":      prop("s", func(u *fakeUnit) any { return u.sub }),
				"FragmentPath":  prop("s", func(u *fakeUnit) any { return u.frag }),
				"UnitFileState": prop("s", func(u *fakeUnit) any { return u.file }),
			}})
			f.c.Export(p, sdService, &dbus.Interface{Props: map[string]dbus.Prop{
				"Type": prop("s", func(u *fakeUnit) any {
					b, _ := os.ReadFile(u.frag)
					_, v, _ := strings.Cut(string(b), "\nType=")
					v, _, _ = strings.Cut(v, "\n")
					return v
				}),
				"MainPID":        prop("u", func(u *fakeUnit) any { return u.pid }),
				"ExecMainCode":   prop("i", func(u *fakeUnit) any { return u.code }),
				"ExecMainStatus": prop("i", func(u *fakeUnit) any { return u.status }),
			}})
			return []any{p}, nil
		}),
	}})
	if _, err := c.RequestName(context.Background(), sdName, 0); err != nil {
		t.Fatal(err)
	}
	return f
}

// unit returns the unit's state; a unit is present when its file exists
// in one of the test unit folders. f.mu must be held.
func (f *fakeSystemd) unit(name string) *fakeUnit {
	u := f.units[name]
	if u == nil {
		u = &fakeUnit{active: "inactive", file: "disabled"}
		f.units[name] = u
	}
	d, _ := userUnitDirEnv()
	u.present, u.frag = false, u.vendor
	for _, p := range []string{filepath.Join(systemUnitDir, name), filepath.Join(d, name)} {
		if _, err := os.Stat(p); err == nil {
			u.present, u.frag = true, p
		}
	}
	if u.vendor != "" {
		u.present = true
	}
	return u
}

// onQuery runs fn, with f.mu held, at the nth query of a unit from now.
func (f *fakeSystemd) onQuery(n int, fn func()) {
	f.mu.Lock()
	f.queries, f.then = n, fn
	f.mu.Unlock()
}

func (f *fakeSystemd) log(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeSystemd) takeCalls() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := strings.Join(f.calls, ", ")
	f.calls = nil
	return s
}

// systemdTest points the package at temporary unit folders and a fake
// manager.
func systemdTest(t *testing.T, env string) *fakeSystemd {
	t.Helper()
	old, oldFlatpak := [2]string{systemdRunDir, systemUnitDir}, inFlatpak
	t.Cleanup(func() {
		systemdRunDir, systemUnitDir, inFlatpak = old[0], old[1], oldFlatpak
		allowRootUserScope = false
	})
	allowRootUserScope = true
	oldChown := chownSystem
	t.Cleanup(func() { chownSystem = oldChown })
	if os.Geteuid() != 0 {
		chownSystem = func(*os.File) error { return nil } // a user cannot give files to root
	}
	systemdRunDir = t.TempDir()
	systemUnitDir = t.TempDir()
	inFlatpak = func() bool { return false }
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SNAP", "")
	return startFakeSystemd(t, env)
}

func TestSystemdUserLifecycle(t *testing.T) {
	f := systemdTest(t, testutil.SessionBusEnv)
	ctx := context.Background()
	const name = "org.radgo.test"
	if info, err := Query(ctx, User, name); err != nil || info.State != NotInstalled {
		t.Fatalf("Query before Install = %+v, %v", info, err)
	}
	if err := Start(ctx, User, name); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Start before Install = %v", err)
	}
	if err := Uninstall(ctx, User, name); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Uninstall before Install = %v", err)
	}
	f.takeCalls()
	c := Config{Name: name, Exec: []string{"/usr/bin/true"}, Args: []string{"run"}, Notify: true}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got := f.takeCalls(); got != "Reload, Enable "+name+".service" {
		t.Errorf("Install calls: %s", got)
	}
	dir, _ := userUnitDirEnv()
	b, err := os.ReadFile(filepath.Join(dir, name+".service"))
	if err != nil || !hasUnitMarker(b) || !strings.Contains(string(b), "Type=notify\n") {
		t.Fatalf("unit file: %v\n%s", err, b)
	}
	if err := Start(ctx, User, name); err != nil {
		t.Fatal(err)
	}
	info, err := Query(ctx, User, name)
	if err != nil || info != (Info{State: Running, PID: 4242, AutoStart: true}) {
		t.Fatalf("Query after Start = %+v, %v", info, err)
	}
	if err := Stop(ctx, User, name); err != nil {
		t.Fatal(err)
	}
	info, _ = Query(ctx, User, name)
	if info != (Info{State: Stopped, AutoStart: true, ExitKnown: true}) {
		t.Fatalf("Query after Stop = %+v", info)
	}
	f.takeCalls()
	// Installing again as manual start disables the unit.
	c.Start = StartManual
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got := f.takeCalls(); got != "Reload, Disable "+name+".service" {
		t.Errorf("reinstall calls: %s", got)
	}
	if err := Uninstall(ctx, User, name); err != nil {
		t.Fatal(err)
	}
	if got := f.takeCalls(); !strings.HasPrefix(got, "StopUnit "+name+".service, Disable "+name+".service, Reload") {
		t.Errorf("Uninstall calls: %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, name+".service")); !os.IsNotExist(err) {
		t.Errorf("unit file left: %v", err)
	}
}

func TestSystemdReload(t *testing.T) {
	f := systemdTest(t, testutil.SessionBusEnv)
	ctx := context.Background()
	const name = "org.radgo.test"
	want := func(what string, want error) {
		t.Helper()
		if err := Reload(ctx, User, name); !errors.Is(err, want) {
			t.Errorf("%s: Reload = %v, want %v", what, err, want)
		}
	}
	setState := func(s string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.unit(name + ".service").active = s
	}
	want("not installed", ErrNotInstalled)
	c := Config{Name: name, Exec: []string{"/usr/bin/true"}, Notify: true, Reload: true}
	for _, tt := range []struct{ version, line string }{
		{"252.17-1~deb12u1", "Type=notify\n"},
		{"252.17-1~deb12u1", "ExecReload=/bin/sh -c"},
		{"255.4-1ubuntu8.18", "Type=notify-reload\n"},
	} {
		f.mu.Lock()
		f.version = tt.version
		f.mu.Unlock()
		if err := Install(ctx, c); err != nil {
			t.Fatal(err)
		}
		dir, _ := userUnitDirEnv()
		b, err := os.ReadFile(filepath.Join(dir, name+".service"))
		if err != nil || !strings.Contains(string(b), tt.line) {
			t.Errorf("systemd %s: %v, no %q in\n%s", tt.version, err, tt.line, b)
		}
	}
	want("stopped", ErrNotRunning)
	setState("deactivating")
	want("stopping", ErrNotRunning)
	f.mu.Lock()
	f.unit(name + ".service").sub = "auto-restart"
	f.mu.Unlock()
	setState("activating")
	want("between restarts", ErrNotRunning)
	f.takeCalls()
	// A service that is starting may have read its settings already:
	// Reload waits until it runs.
	f.mu.Lock()
	f.unit(name + ".service").sub = "start"
	f.mu.Unlock()
	short, cancel := context.WithCancel(ctx)
	cancel()
	if err := Reload(short, User, name); !errors.Is(err, context.Canceled) {
		t.Errorf("starting: Reload with a cancelled ctx = %v", err)
	}
	f.onQuery(3, func() { f.unit(name + ".service").active = "active" })
	want("starting", nil)
	if got := f.takeCalls(); got != "ReloadUnit "+name+".service" {
		t.Errorf("starting: Reload calls: %s", got)
	}
	for _, s := range []string{"active", "reloading"} {
		setState(s)
		want(s, nil)
	}
	if got := f.takeCalls(); got != "ReloadUnit "+name+".service, ReloadUnit "+name+".service" {
		t.Errorf("Reload calls: %s", got)
	}
	f.mu.Lock()
	f.fail = "failed"
	f.mu.Unlock()
	if err := Reload(ctx, User, name); err == nil || !strings.Contains(err.Error(), "job failed") {
		t.Errorf("Reload = %v, want the job result", err)
	}
	c.Notify = false
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	setState("activating")
	want("starting without Notify", ErrNotRunning)
	setState("active")
	c.Reload = false
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	f.takeCalls()
	want("without Config.Reload", ErrNoReload)
	if got := f.takeCalls(); got != "" {
		t.Errorf("Reload without Config.Reload calls: %s", got)
	}
}

// A unit file from an earlier release that systemd refuses to load can
// still be uninstalled; the same answer for a unit that runs is an error.
func TestSystemdUninstallRefusedUnit(t *testing.T) {
	f := systemdTest(t, testutil.SessionBusEnv)
	ctx := context.Background()
	if err := Install(ctx, Config{Name: "x", Exec: []string{"/usr/bin/true"}}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.badUnit = "x.service"
	f.unit("x.service").active = "active"
	f.mu.Unlock()
	if err := Uninstall(ctx, User, "x"); err == nil {
		t.Error("Uninstall of a running unit that cannot be stopped succeeded")
	}
	f.mu.Lock()
	f.unit("x.service").active = "inactive"
	f.mu.Unlock()
	if err := Uninstall(ctx, User, "x"); err != nil {
		t.Errorf("Uninstall of a refused unit: %v", err)
	}
	dir, _ := userUnitDirEnv()
	if _, err := os.Stat(filepath.Join(dir, "x.service")); !os.IsNotExist(err) {
		t.Errorf("unit file left: %v", err)
	}
}

func TestSystemdStartFails(t *testing.T) {
	f := systemdTest(t, testutil.SessionBusEnv)
	ctx := context.Background()
	if err := Install(ctx, Config{Name: "x", Exec: []string{"/usr/bin/true"}}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.fail = "failed"
	f.mu.Unlock()
	if err := Start(ctx, User, "x"); err == nil || !strings.Contains(err.Error(), "job failed") {
		t.Fatalf("Start = %v, want the job result", err)
	}
}

func TestSystemdSocket(t *testing.T) {
	f := systemdTest(t, testutil.SessionBusEnv)
	ctx := context.Background()
	c := Config{Name: "sock", Exec: []string{"/usr/bin/true"}, Start: StartManual,
		Listen: []Listen{{Network: "tcp", Address: "127.0.0.1:47811"}}}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got := f.takeCalls(); got != "Reload, Disable sock.service, Enable sock.socket, RestartUnit sock.socket" {
		t.Errorf("Install calls: %s", got)
	}
	dir, _ := userUnitDirEnv()
	if b, err := os.ReadFile(filepath.Join(dir, "sock.socket")); err != nil || !strings.Contains(string(b), "ListenStream=127.0.0.1:47811\n") {
		t.Fatalf("socket unit: %v\n%s", err, b)
	}
	// Installing without Listen removes the socket unit.
	c.Listen = nil
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sock.socket")); !os.IsNotExist(err) {
		t.Errorf("socket unit left: %v", err)
	}
	if got := f.takeCalls(); got != "Reload, StopUnit sock.socket, Disable sock.socket, Reload, Disable sock.service" {
		t.Errorf("reinstall calls: %s", got)
	}
	c.Listen = []Listen{{Network: "unix", Address: "/run/user/1/sock"}}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := Start(ctx, User, "sock"); err != nil {
		t.Fatal(err)
	}
	f.takeCalls()
	// With the service running, systemd refuses socket jobs: none is
	// sent.
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got := f.takeCalls(); strings.Contains(got, "Unit sock.socket") {
		t.Errorf("reinstall while running: %s", got)
	}
	// Stopped, with the socket listening: restarted, as daemon-reload
	// closes a socket whose address changed.
	if err := Stop(ctx, User, "sock"); err != nil {
		t.Fatal(err)
	}
	// The socket stops first, so no connection starts the service again.
	if got := f.takeCalls(); got != "StopUnit sock.socket, StopUnit sock.service" {
		t.Errorf("Stop calls: %s", got)
	}
	// The test manager has no Requires: bring the socket back by hand.
	f.mu.Lock()
	f.unit("sock.socket").active = "active"
	f.mu.Unlock()
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got := f.takeCalls(); !strings.HasSuffix(got, "RestartUnit sock.socket") {
		t.Errorf("reinstall with the socket up: %s", got)
	}
	if err := Start(ctx, User, "sock"); err != nil {
		t.Fatal(err)
	}
	if got := f.takeCalls(); got != "StartUnit sock.service" {
		t.Errorf("Start with the socket up: %s", got)
	}
	// Only an address changed while the service runs ties the socket to
	// the service, until an Install with the service stopped.
	partOf := func(what string, want bool) {
		t.Helper()
		if err := Install(ctx, c); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "sock.socket"))
		if got := strings.Contains(string(b), "\nPartOf=sock.service\n"); err != nil || got != want {
			t.Errorf("%s: PartOf %v, want %v (%v)", what, got, want, err)
		}
	}
	partOf("unchanged", false)
	c.Description = "new"
	partOf("other text changed", false)
	c.Listen[0].Address = "/run/user/1/sock2"
	partOf("address changed", true)
	partOf("installed again before a restart", true)
	// The program ends by itself: Start opens the socket again, which may
	// be left listening on nothing.
	f.mu.Lock()
	f.unit("sock.service").active = "inactive"
	f.mu.Unlock()
	f.takeCalls()
	if err := Start(ctx, User, "sock"); err != nil {
		t.Fatal(err)
	}
	if got := f.takeCalls(); got != "RestartUnit sock.socket, StartUnit sock.service" {
		t.Errorf("Start after a changed address: %s", got)
	}
	f.mu.Lock()
	f.unit("sock.service").active = "inactive"
	f.mu.Unlock()
	partOf("stopped", false)
	f.takeCalls()
	if err := Uninstall(ctx, User, "sock"); err != nil {
		t.Fatal(err)
	}
	if got := f.takeCalls(); !strings.HasPrefix(got, "StopUnit sock.socket, StopUnit sock.service, Disable sock.socket, Disable sock.service, Reload") {
		t.Errorf("Uninstall calls: %s", got)
	}
}

func TestSystemdForeignUnit(t *testing.T) {
	f := systemdTest(t, testutil.SessionBusEnv)
	ctx := context.Background()
	dir, _ := userUnitDirEnv()
	os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, "mine.service")
	os.WriteFile(p, []byte("[Service]\nExecStart=/bin/true\n"), 0o644)
	if err := Install(ctx, Config{Name: "mine", Exec: []string{"/usr/bin/true"}}); !errors.Is(err, ErrExists) {
		t.Fatalf("Install over a foreign unit = %v", err)
	}
	if err := Uninstall(ctx, User, "mine"); !errors.Is(err, ErrExists) {
		t.Fatalf("Uninstall of a foreign unit = %v", err)
	}
	// A masked unit (a link to /dev/null) is foreign too.
	os.Symlink("/dev/null", filepath.Join(dir, "masked.service"))
	if err := Install(ctx, Config{Name: "masked", Exec: []string{"/usr/bin/true"}}); !errors.Is(err, ErrExists) {
		t.Fatalf("Install over a masked unit = %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "[Service]\nExecStart=/bin/true\n" {
		t.Error("foreign unit changed")
	}
	// A link to a file with the marker is not ours either.
	own := filepath.Join(t.TempDir(), "linked.service")
	os.WriteFile(own, []byte(unitMarker+"\n"), 0o644)
	os.Symlink(own, filepath.Join(dir, "linked.service"))
	if err := Install(ctx, Config{Name: "linked", Exec: []string{"/usr/bin/true"}}); !errors.Is(err, ErrExists) {
		t.Fatalf("Install over a linked unit = %v", err)
	}
	// A vendor unit of the same name would be shadowed.
	vendor := filepath.Join(t.TempDir(), "vendor.service")
	os.WriteFile(vendor, []byte("[Service]\n"), 0o644)
	f.mu.Lock()
	f.unit("vendor.service").vendor = vendor
	f.mu.Unlock()
	if err := Install(ctx, Config{Name: "vendor", Exec: []string{"/usr/bin/true"}}); !errors.Is(err, ErrExists) {
		t.Fatalf("Install over a vendor unit = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "vendor.service")); err == nil {
		t.Error("unit written over a vendor unit")
	}
	if err := Uninstall(ctx, User, "vendor"); !errors.Is(err, ErrExists) {
		t.Fatalf("Uninstall of a vendor unit = %v", err)
	}
	if err := Uninstall(ctx, User, "nothing"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Uninstall of no unit = %v", err)
	}
	// A unit still loaded from our own path after its file went (an
	// earlier Uninstall whose reload failed): reloaded, never stopped,
	// since nothing proves it ours.
	f.mu.Lock()
	f.unit("gone.service").vendor = filepath.Join(dir, "gone.service")
	f.mu.Unlock()
	f.takeCalls()
	if err := Uninstall(ctx, User, "gone"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Uninstall of a leftover unit = %v", err)
	}
	if got := f.takeCalls(); got != "Reload" {
		t.Errorf("leftover Uninstall calls: %s", got)
	}
}

func TestSystemdSystemScope(t *testing.T) {
	f := systemdTest(t, testutil.SystemBusEnv)
	ctx := context.Background()
	tmp := t.TempDir()
	os.Chmod(tmp, 0o777) // writable by all, whoever runs the test
	exe := filepath.Join(tmp, "prog")
	os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755)
	c := Config{Name: "sys", Scope: System, Exec: []string{exe}, Account: "nobody"}
	if err := Install(ctx, c); !errors.Is(err, ErrUnsafeExec) {
		t.Fatalf("Install of a program in a temp folder = %v, want ErrUnsafeExec", err)
	}
	c.AllowWritableExec = true
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(systemUnitDir, "sys.service")
	b, _ := os.ReadFile(unit)
	if !strings.Contains(string(b), "User=nobody\n") || !strings.Contains(string(b), "WantedBy=multi-user.target\n") {
		t.Errorf("system unit:\n%s", b)
	}
	// A reinstall resets a unit file that others could change.
	os.Chmod(unit, 0o666)
	if os.Geteuid() == 0 {
		os.Chown(unit, 1000, 1000)
	}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(unit); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("unit mode after reinstall: %v %v", fi.Mode(), err)
	} else if st := fi.Sys().(*syscall.Stat_t); os.Geteuid() == 0 && st.Uid != 0 {
		t.Errorf("unit owner after reinstall: %d", st.Uid)
	}
	if ents, _ := os.ReadDir(systemUnitDir); len(ents) != 1 {
		t.Errorf("unit folder holds %d entries, want only sys.service", len(ents))
	}
	f.mu.Lock()
	f.deny = true
	f.mu.Unlock()
	for name, err := range map[string]error{
		"Start":     Start(ctx, System, "sys"),
		"Stop":      Stop(ctx, System, "sys"),
		"Uninstall": Uninstall(ctx, System, "sys"),
		"Install":   Install(ctx, c),
	} {
		if !errors.Is(err, ErrNeedsElevation) || !errors.Is(err, os.ErrPermission) {
			t.Errorf("%s when denied = %v, want ErrNeedsElevation", name, err)
		}
	}
}

func TestSystemdUnsupported(t *testing.T) {
	systemdTest(t, testutil.SessionBusEnv)
	ctx := context.Background()
	systemdRunDir = filepath.Join(t.TempDir(), "none")
	if err := Install(ctx, Config{Name: "x", Exec: []string{"/usr/bin/true"}}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Install without systemd = %v", err)
	}
	systemdRunDir = t.TempDir()
	t.Setenv("SNAP", "/snap/x/1") // inherited from a Snap terminal
	if err := supported(); err != nil {
		t.Errorf("another program's $SNAP: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SNAP", filepath.Dir(exe))
	if _, err := Query(ctx, User, "x"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Query in a Snap = %v", err)
	}
	t.Setenv("SNAP", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("XDG_RUNTIME_DIR", "")
	if _, err := Query(ctx, User, "x"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Query with no session bus = %v", err)
	}
	// A runtime folder with no bus socket in it: no user manager.
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if _, err := Query(ctx, User, "x"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Query with no bus socket = %v", err)
	}
	// A cancelled ctx is reported as such, not as a missing systemd.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "bus"))
	if _, err := Query(cctx, User, "x"); errors.Is(err, ErrUnsupported) || !errors.Is(err, context.Canceled) {
		t.Errorf("Query with a cancelled ctx = %v", err)
	}
}

func TestSystemdRootUserScope(t *testing.T) {
	systemdTest(t, testutil.SessionBusEnv)
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	allowRootUserScope = false
	if err := Install(context.Background(), Config{Name: "x", Exec: []string{"/usr/bin/true"}}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("User Install as root = %v, want ErrUnsupported", err)
	}
}

func TestInfoFrom(t *testing.T) {
	in := infoFrom(map[string]any{"ActiveState": "failed", "UnitFileState": "enabled-runtime"},
		map[string]any{"MainPID": uint32(9), "ExecMainCode": int32(1), "ExecMainStatus": int32(3)})
	if in != (Info{State: Failed, AutoStart: true, ExitCode: 3, ExitKnown: true}) {
		t.Errorf("infoFrom = %+v", in)
	}
	in = infoFrom(map[string]any{"ActiveState": "activating"}, map[string]any{"MainPID": uint32(9), "ExecMainCode": int32(2)})
	if in != (Info{State: Starting, PID: 9}) {
		t.Errorf("infoFrom = %+v", in)
	}
}

func TestInDir(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, dir string
		want      bool
	}{
		{filepath.Join(link, "a.service"), link, true},
		{filepath.Join(real, "a.service"), link, true},
		{filepath.Join(real, "b.service"), link, false},
		{"/usr/lib/systemd/system/a.service", link, false},
	} {
		if got := inDir(c.path, c.dir, "a.service"); got != c.want {
			t.Errorf("inDir(%s, %s) = %v", c.path, c.dir, got)
		}
	}
}

func TestSystemdUninstallLeftovers(t *testing.T) {
	f := systemdTest(t, testutil.SessionBusEnv)
	ctx := context.Background()
	dir, _ := userUnitDirEnv()
	// Our socket without its service file: the socket is removed, and the
	// service, which nothing proves ours, is left alone.
	c := Config{Name: "half", Exec: []string{"/usr/bin/true"}, Listen: []Listen{{Network: "tcp", Address: "127.0.0.1:47812"}}}
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "half.service"))
	f.takeCalls()
	if err := Uninstall(ctx, User, "half"); err != nil {
		t.Fatalf("Uninstall with only the socket = %v", err)
	}
	if got := f.takeCalls(); got != "StopUnit half.socket, Disable half.socket, Disable half.service, Reload, ResetFailedUnit half.socket" {
		t.Errorf("socket-only Uninstall calls: %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "half.socket")); !os.IsNotExist(err) {
		t.Errorf("socket unit left: %v", err)
	}
	// A vendor service of that name keeps its enable links.
	if err := Install(ctx, c); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "half.service"))
	vendor := filepath.Join(t.TempDir(), "half.service")
	os.WriteFile(vendor, []byte("[Service]\n"), 0o644)
	f.mu.Lock()
	f.unit("half.service").vendor = vendor
	f.mu.Unlock()
	f.takeCalls()
	if err := Uninstall(ctx, User, "half"); err != nil {
		t.Fatalf("Uninstall with only the socket, vendor service = %v", err)
	}
	if got := f.takeCalls(); strings.Contains(got, "Disable half.service") {
		t.Errorf("vendor service disabled: %s", got)
	}
	f.mu.Lock()
	f.unit("half.service").vendor = ""
	f.mu.Unlock()
	// A socket that listens without its file: reported, not stopped.
	f.mu.Lock()
	f.unit("half.service").active = "inactive"
	f.unit("lone.socket").active = "active"
	f.mu.Unlock()
	f.takeCalls()
	if err := Uninstall(ctx, User, "lone"); !errors.Is(err, ErrExists) {
		t.Fatalf("Uninstall with a listening orphan socket = %v", err)
	}
	if got := f.takeCalls(); strings.Contains(got, "StopUnit") {
		t.Errorf("orphan socket stopped: %s", got)
	}
	// A unit that runs without any file: not ours to stop, but Stop can.
	f.mu.Lock()
	f.unit("orphan.service").active = "active"
	f.mu.Unlock()
	if err := Uninstall(ctx, User, "orphan"); !errors.Is(err, ErrExists) {
		t.Fatalf("Uninstall of a running orphan = %v", err)
	}
	if got := f.takeCalls(); strings.Contains(got, "StopUnit") {
		t.Errorf("orphan Uninstall stopped it: %s", got)
	}
	if err := Stop(ctx, User, "orphan"); err != nil {
		t.Fatalf("Stop of a running orphan = %v", err)
	}
	if err := Uninstall(ctx, User, "orphan"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Uninstall of a stopped orphan = %v", err)
	}
	if err := Stop(ctx, User, "orphan"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Stop of a stopped orphan = %v", err)
	}
}
