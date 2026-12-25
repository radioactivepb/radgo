//go:build unix && !darwin

package appctl_test

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/appctl"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// fakeKWin is org.kde.KWin's script loader on a private bus. A script it
// starts "raises" windows: windows of them, or none when silent.
type fakeKWin struct {
	bus     *dbus.Client
	windows int
	silent  bool // the script never runs

	mu      sync.Mutex
	scripts map[string]string // plugin name to file
	loaded  []string          // every file that was loaded
	text    string            // the last script
}

func startKWin(t *testing.T, windows int, silent bool) *fakeKWin {
	t.Helper()
	testutil.StartBus(t, testutil.SessionBusEnv)
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	k := &fakeKWin{bus: bus, windows: windows, silent: silent, scripts: map[string]string{}}
	bus.Export("/Scripting", "org.kde.kwin.Scripting", &dbus.Interface{Methods: map[string]dbus.Method{
		"loadScript": {In: "ss", Out: "i", Call: func(_ *dbus.Message, args []any) ([]any, error) {
			k.mu.Lock()
			defer k.mu.Unlock()
			k.scripts[args[1].(string)] = args[0].(string)
			k.loaded = append(k.loaded, args[0].(string))
			return []any{int32(1)}, nil
		}},
		"unloadScript": {In: "s", Out: "b", Call: func(_ *dbus.Message, args []any) ([]any, error) {
			k.mu.Lock()
			defer k.mu.Unlock()
			_, ok := k.scripts[args[0].(string)]
			delete(k.scripts, args[0].(string))
			return []any{ok}, nil
		}},
		"start": {Call: func(*dbus.Message, []any) ([]any, error) {
			k.start(t)
			return nil, nil
		}},
	}})
	if _, err := bus.RequestName(context.Background(), "org.kde.KWin", 0); err != nil {
		t.Fatal(err)
	}
	return k
}

var (
	scriptService = regexp.MustCompile(`const service = "([^"]+)";`)
	scriptToken   = regexp.MustCompile(`const token = "([^"]+)";`)
)

func (k *fakeKWin) start(t *testing.T) {
	k.mu.Lock()
	var files []string
	for _, f := range k.scripts {
		files = append(files, f)
	}
	k.mu.Unlock()
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Error(err)
			continue
		}
		k.mu.Lock()
		k.text = string(b)
		k.mu.Unlock()
		if k.silent {
			continue
		}
		service, token := scriptService.FindSubmatch(b), scriptToken.FindSubmatch(b)
		if service == nil || token == nil {
			t.Errorf("script without a way back:\n%s", b)
			continue
		}
		call := func(member, token string) {
			if _, err := k.bus.Call(context.Background(), string(service[1]), "/org/radgo/appctl",
				"org.radgo.Appctl", member, "s", token); err != nil {
				t.Errorf("%s: %v", member, err)
			}
		}
		call("Raised", "someone else's")
		for range k.windows {
			call("Raised", string(token[1]))
		}
		call("Ran", string(token[1]))
	}
}

// clean reports scripts left loaded and script files left behind.
func (k *fakeKWin) clean(t *testing.T) {
	t.Helper()
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.scripts) != 0 {
		t.Errorf("scripts left loaded: %v", k.scripts)
	}
	for _, f := range k.loaded {
		if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("script file left: %s (%v)", f, err)
		}
	}
}

func TestBringToFrontKWin(t *testing.T) {
	k := startKWin(t, 2, false)
	for range 2 { // every call has a script of its own
		start := time.Now()
		if err := appctl.BringToFront(context.Background(), of(t, os.Getpid())); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d < 1500*time.Millisecond {
			t.Errorf("did not wait for late windows: %v", d)
		}
	}
	k.clean(t)
	if len(k.loaded) != 2 || k.loaded[0] == k.loaded[1] {
		t.Errorf("loaded %v", k.loaded)
	}
	for _, want := range []string{"const pid = " + strconv.Itoa(os.Getpid()) + ";", "windowList", "clientList", "normalWindow"} {
		if !strings.Contains(k.text, want) {
			t.Errorf("script lacks %q", want)
		}
	}
}

func TestBringToFrontErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		windows int
		silent  bool
		want    string
	}{
		"no window":      {0, false, appctl.ErrNoApp.Error()},
		"script not run": {1, true, "did not run"},
	} {
		t.Run(name, func(t *testing.T) {
			k := startKWin(t, tc.windows, tc.silent)
			err := appctl.BringToFront(context.Background(), of(t, os.Getpid()))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Error(err)
			}
			if (tc.windows == 0) != errors.Is(err, appctl.ErrNoApp) && !tc.silent {
				t.Errorf("not ErrNoApp: %v", err)
			}
			k.clean(t)
		})
	}
}

func TestBringToFrontCancel(t *testing.T) {
	for _, windows := range []int{0, 1} {
		k := startKWin(t, windows, false)
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(200*time.Millisecond, cancel)
		start := time.Now()
		err := appctl.BringToFront(ctx, of(t, os.Getpid()))
		if d := time.Since(start); d > time.Second {
			t.Errorf("cancel took %v", d)
		}
		// A window that was raised counts; with none the call was cut off.
		if windows > 0 && err != nil || windows == 0 && !errors.Is(err, context.Canceled) {
			t.Errorf("%d windows: %v", windows, err)
		}
		k.clean(t)
		if len(k.loaded) == 0 {
			t.Error("nothing was loaded")
		}
	}
}

func TestBringToFrontNoKWin(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	if err := appctl.BringToFront(context.Background(), of(t, os.Getpid())); !errors.Is(err, errors.ErrUnsupported) {
		t.Error(err)
	}
}

func TestBringToFrontNoBus(t *testing.T) {
	testutil.IsolateSession(t)
	if err := appctl.BringToFront(context.Background(), of(t, os.Getpid())); !errors.Is(err, errors.ErrUnsupported) {
		t.Error(err)
	}
}

func TestAskQuitUnsupported(t *testing.T) {
	if err := appctl.AskQuit(context.Background(), of(t, os.Getpid())); !errors.Is(err, errors.ErrUnsupported) {
		t.Error(err)
	}
}

// TestLiveKWin raises the windows of the process named by APPCTL_PID on the
// running desktop. It takes the focus.
func TestLiveKWin(t *testing.T) {
	pid, err := strconv.Atoi(liveEnv["APPCTL_PID"])
	if err != nil {
		t.Skip("set APPCTL_PID to raise a window")
	}
	for k, v := range liveEnv {
		t.Setenv(k, v)
	}
	if err := appctl.BringToFront(context.Background(), of(t, pid)); err != nil {
		t.Fatal(err)
	}
}

// liveEnv keeps what IsolatedMain takes away from the other tests.
var liveEnv = func() map[string]string {
	m := map[string]string{}
	for _, k := range []string{"APPCTL_PID", "DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR"} {
		if v := os.Getenv(k); v != "" {
			m[k] = v
		}
	}
	return m
}()
