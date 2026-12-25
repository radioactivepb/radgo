package shellenv

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// fakeLogind is logind's answer about one user and one session.
type fakeLogind struct {
	noUser     bool
	sessionID  string
	kind       string
	state      string
	runtimeDir string
}

func export(t *testing.T, env, name string, objects map[string]map[string]*dbus.Interface) {
	t.Helper()
	conn, err := dbus.DialContext(context.Background(), "unix", socketOf(t, os.Getenv(env)))
	if err != nil {
		t.Fatal(err)
	}
	bus := dbus.NewClient(conn)
	t.Cleanup(func() { bus.Close() })
	for path, ifaces := range objects {
		for iface, i := range ifaces {
			bus.Export(path, iface, i)
		}
	}
	if _, err := bus.RequestName(context.Background(), name, 0); err != nil {
		t.Fatal(err)
	}
}

func socketOf(t *testing.T, address string) string {
	t.Helper()
	_, addr, err := dbus.ParseAddress(address)
	if err != nil {
		t.Fatal(err)
	}
	return addr
}

func prop(sig string, v any) dbus.Prop {
	return dbus.Prop{Sig: sig, Get: func() any { return v }}
}

func startLogind(t *testing.T, f fakeLogind) {
	t.Helper()
	testutil.StartBus(t, testutil.SystemBusEnv)
	const user, session = "/org/freedesktop/login1/user/u1", "/org/freedesktop/login1/session/c2"
	sessionPath := session
	if f.sessionID == "" {
		sessionPath = "/"
	}
	export(t, testutil.SystemBusEnv, "org.freedesktop.login1", map[string]map[string]*dbus.Interface{
		"/org/freedesktop/login1": {"org.freedesktop.login1.Manager": {Methods: map[string]dbus.Method{
			"GetUser": {In: "u", Out: "o", Call: func(_ *dbus.Message, args []any) ([]any, error) {
				if f.noUser || args[0] != uint32(os.Getuid()) {
					return nil, &dbus.CallError{Name: "org.freedesktop.login1.NoSuchUser", Message: "no"}
				}
				return []any{user}, nil
			}},
		}}},
		user: {"org.freedesktop.login1.User": {Props: map[string]dbus.Prop{
			"Display":     prop("(so)", []any{f.sessionID, sessionPath}),
			"RuntimePath": prop("s", f.runtimeDir),
		}}},
		session: {"org.freedesktop.login1.Session": {Props: map[string]dbus.Prop{
			"Type":  prop("s", f.kind),
			"State": prop("s", f.state),
		}}},
	})
}

func startSystemd(t *testing.T, env []string) {
	t.Helper()
	export(t, testutil.SessionBusEnv, "org.freedesktop.systemd1", map[string]map[string]*dbus.Interface{
		"/org/freedesktop/systemd1": {"org.freedesktop.systemd1.Manager": {Props: map[string]dbus.Prop{
			"Environment": prop("as", env),
		}}},
	})
}

// graphical is an open Wayland session whose runtime folder has no bus.
func graphical(t *testing.T) fakeLogind {
	return fakeLogind{sessionID: "c2", kind: "wayland", state: "active", runtimeDir: t.TempDir()}
}

func TestSessionEnviron(t *testing.T) {
	f := graphical(t)
	startLogind(t, f)
	testutil.StartBus(t, testutil.SessionBusEnv)
	startSystemd(t, []string{
		"HOME=/home/u", "XDG_CURRENT_DESKTOP=KDE", "WAYLAND_DISPLAY=wayland-0", "DISPLAY=:1",
		"XAUTHORITY=/run/user/1/x=y", "SECRET=no", "KDE_SESSION_VERSION=6", "not a pair",
	})
	env, err := SessionEnviron(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// In the order of SessionVariables; the runtime folder and the type come
	// from logind, and the address is that of the bus that answered.
	want := []string{
		"DISPLAY=:1", "WAYLAND_DISPLAY=wayland-0", "XAUTHORITY=/run/user/1/x=y", "XDG_RUNTIME_DIR=" + f.runtimeDir,
		"XDG_SESSION_TYPE=wayland", "XDG_CURRENT_DESKTOP=KDE", "KDE_SESSION_VERSION=6",
		"DBUS_SESSION_BUS_ADDRESS=" + os.Getenv(testutil.SessionBusEnv),
	}
	if !slices.Equal(env, want) {
		t.Errorf("%q\nwant %q", env, want)
	}
}

// The bus in the user's runtime folder is asked before the caller's, which
// may be a private one.
func TestSessionEnvironPrefersTheUsersBus(t *testing.T) {
	f := graphical(t)
	f.kind = "x11"
	startLogind(t, f)
	own := testutil.StartBus(t, testutil.SessionBusEnv)
	startSystemd(t, []string{"DISPLAY=:0", "XDG_SESSION_TYPE=x11", "XDG_RUNTIME_DIR=/from/the/manager"})
	if err := os.Symlink(own, f.runtimeDir+"/bus"); err != nil {
		t.Fatal(err)
	}
	testutil.StartBus(t, testutil.SessionBusEnv) // a private one, with no systemd
	env, err := SessionEnviron(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"DISPLAY=:0", "XDG_RUNTIME_DIR=/from/the/manager", "XDG_SESSION_TYPE=x11",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=" + f.runtimeDir + "/bus",
	}
	if !slices.Equal(env, want) {
		t.Errorf("%q\nwant %q", env, want)
	}
}

// A session is there before its desktop has said where its display is.
func TestSessionEnvironNoDisplayYet(t *testing.T) {
	for name, tc := range map[string]struct {
		kind string
		env  []string
	}{
		"nothing yet":         {"wayland", []string{"HOME=/home/u"}},
		"x11 without DISPLAY": {"x11", []string{"WAYLAND_DISPLAY=wayland-0", "XDG_CURRENT_DESKTOP=KDE"}},
		"an empty display":    {"wayland", []string{"WAYLAND_DISPLAY=", "DISPLAY="}},
	} {
		t.Run(name, func(t *testing.T) {
			f := graphical(t)
			f.kind = tc.kind
			startLogind(t, f)
			testutil.StartBus(t, testutil.SessionBusEnv)
			startSystemd(t, tc.env)
			if env, err := SessionEnviron(context.Background()); !errors.Is(err, ErrNoSession) {
				t.Error(env, err)
			}
		})
	}
}

func TestSessionEnvironNoSession(t *testing.T) {
	for name, change := range map[string]func(*fakeLogind){
		"no user":    func(f *fakeLogind) { f.noUser = true },
		"no display": func(f *fakeLogind) { f.sessionID = "" },
		"closing":    func(f *fakeLogind) { f.state = "closing" },
		"a terminal": func(f *fakeLogind) { f.kind = "tty" },
	} {
		t.Run(name, func(t *testing.T) {
			f := graphical(t)
			change(&f)
			startLogind(t, f)
			testutil.StartBus(t, testutil.SessionBusEnv)
			startSystemd(t, []string{"DISPLAY=:0"})
			if env, err := SessionEnviron(context.Background()); !errors.Is(err, ErrNoSession) {
				t.Error(env, err)
			}
		})
	}
}

func TestSessionEnvironUnsupported(t *testing.T) {
	t.Run("no system bus", func(t *testing.T) {
		testutil.IsolateSession(t)
		if _, err := SessionEnviron(context.Background()); !errors.Is(err, errors.ErrUnsupported) {
			t.Error(err)
		}
	})
	t.Run("no logind", func(t *testing.T) {
		testutil.StartBus(t, testutil.SystemBusEnv)
		if _, err := SessionEnviron(context.Background()); !errors.Is(err, errors.ErrUnsupported) {
			t.Error(err)
		}
	})
	t.Run("no user manager", func(t *testing.T) {
		startLogind(t, graphical(t))
		testutil.StartBus(t, testutil.SessionBusEnv)
		if _, err := SessionEnviron(context.Background()); !errors.Is(err, errors.ErrUnsupported) {
			t.Error(err)
		}
	})
}

func TestSessionEnvironEndedContext(t *testing.T) {
	startLogind(t, graphical(t))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SessionEnviron(ctx); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

// TestLiveSession prints what SessionEnviron finds on this machine; run it
// over ssh with SHELLENV_SESSION=1.
func TestLiveSession(t *testing.T) {
	if os.Getenv("SHELLENV_SESSION") == "" {
		t.Skip("set SHELLENV_SESSION")
	}
	// What TestMain took away, as it was when the tests started.
	for name, value := range startedWith {
		t.Setenv(name, value)
		if value == "" {
			os.Unsetenv(name)
		}
	}
	env, err := SessionEnviron(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Log("uid " + strconv.Itoa(os.Getuid()))
	for _, kv := range env {
		t.Log(kv)
	}
}

var startedWith = map[string]string{
	"DBUS_SESSION_BUS_ADDRESS": os.Getenv("DBUS_SESSION_BUS_ADDRESS"),
	"DBUS_SYSTEM_BUS_ADDRESS":  os.Getenv("DBUS_SYSTEM_BUS_ADDRESS"),
	"XDG_RUNTIME_DIR":          os.Getenv("XDG_RUNTIME_DIR"),
}
