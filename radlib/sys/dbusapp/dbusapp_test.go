package dbusapp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const testID = "org.radlib.Test-App"

// call is what one of the program's functions was called with.
type call struct {
	what   string
	uris   []string
	params []any
	p      Platform
}

func record(o Options) (*Options, chan call) {
	ch := make(chan call, 16)
	o.OnActivate = func(p Platform) { ch <- call{what: "activate", p: p} }
	o.OnOpen = func(uris []string, p Platform) { ch <- call{what: "open", uris: uris, p: p} }
	o.OnAction = func(name string, params []any, p Platform) {
		ch <- call{what: "action " + name, params: params, p: p}
	}
	return &o, ch
}

func next(t *testing.T, ch chan call) call {
	t.Helper()
	select {
	case c := <-ch:
		return c
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("the program was not called")
		return call{}
	}
}

func client(t *testing.T) *dbus.Client {
	t.Helper()
	c, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func serve(t *testing.T, o *Options) *App {
	t.Helper()
	a, err := Serve(context.Background(), testID, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

func TestCalls(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	o, ch := record(Options{})
	serve(t, o)
	bus := client(t)
	send := func(member, sig string, args ...any) error {
		_, err := bus.Call(context.Background(), testID, "/org/radlib/Test_App", Interface, member, sig, args...)
		return err
	}
	both := map[string]any{"activation-token": "wayland-1", "desktop-startup-id": "x11-1", "other": uint32(7)}
	for _, c := range []struct {
		member, sig string
		args        []any
		want        call
	}{
		{"Activate", "a{sv}", []any{both}, call{what: "activate", p: Platform{"wayland-1", both}}},
		{"Activate", "a{sv}", []any{map[string]any{"desktop-startup-id": "x11-1"}},
			call{what: "activate", p: Platform{"x11-1", map[string]any{"desktop-startup-id": "x11-1"}}}},
		{"Activate", "a{sv}", []any{map[string]any{"activation-token": uint32(3)}},
			call{what: "activate", p: Platform{"", map[string]any{"activation-token": uint32(3)}}}},
		{"Activate", "a{sv}", []any{map[string]any{"desktop-startup-id": []byte("kde-1")}}, // as KDE sends it
			call{what: "activate", p: Platform{"kde-1", map[string]any{"desktop-startup-id": []byte("kde-1")}}}},
		{"Open", "asa{sv}", []any{[]string{"file:///a%20b", "https://example.org/"}, both},
			call{what: "open", uris: []string{"file:///a%20b", "https://example.org/"}, p: Platform{"wayland-1", both}}},
		{"ActivateAction", "sava{sv}", []any{"new-window", []any{}, both},
			call{what: "action new-window", params: []any{}, p: Platform{"wayland-1", both}}},
		{"ActivateAction", "sava{sv}", []any{"reply", []any{"text"}, map[string]any{}},
			call{what: "action reply", params: []any{"text"}, p: Platform{"", map[string]any{}}}},
	} {
		if err := send(c.member, c.sig, c.args...); err != nil {
			t.Errorf("%s: %v", c.member, err)
			continue
		}
		if got := next(t, ch); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\ngot  %#v\nwant %#v", c.member, got, c.want)
		}
	}
	for _, c := range []struct {
		member, sig string
		args        []any
	}{
		{"Open", "asa{sv}", []any{[]string{}, both}},
		{"Activate", "", nil},
		{"Open", "s", []any{"file:///a"}},
	} {
		var ce *dbus.CallError
		if err := send(c.member, c.sig, c.args...); !errors.As(err, &ce) || ce.Name != dbus.ErrNameInvalidArgs {
			t.Errorf("%s(%q): %v, want InvalidArgs", c.member, c.sig, err)
		}
	}
	if len(ch) != 0 {
		t.Errorf("a wrong call reached the program: %+v", <-ch)
	}
}

func TestNotSupported(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	serve(t, nil)
	bus := client(t)
	none := map[string]any{}
	for member, args := range map[string][]any{
		"Activate":       {"a{sv}", none},
		"Open":           {"asa{sv}", []string{"file:///a"}, none},
		"ActivateAction": {"sava{sv}", "x", []any{}, none},
	} {
		_, err := bus.Call(context.Background(), testID, ObjectPath(testID), Interface, member, args[0].(string), args[1:]...)
		var ce *dbus.CallError
		if !errors.As(err, &ce) || ce.Name != "org.freedesktop.DBus.Error.NotSupported" {
			t.Errorf("%s: %v, want NotSupported", member, err)
		}
	}
}

func TestNameAndClose(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	ctx := context.Background()
	bus := client(t)
	owned := func(want bool) {
		t.Helper()
		if got, err := bus.NameHasOwner(ctx, testID); err != nil || got != want {
			t.Errorf("name owned: %v, %v, want %v", got, err, want)
		}
	}
	a := serve(t, nil)
	if _, err := Serve(ctx, testID, nil); !errors.Is(err, ErrNameTaken) {
		t.Errorf("second program: %v, want ErrNameTaken", err)
	}
	if err := a.Close(); err != nil {
		t.Error(err)
	}
	a.Close()
	owned(false)

	// On the program's own connection, which stays open.
	own := client(t)
	a = serve(t, &Options{Bus: own})
	owned(true)
	if err := a.Close(); err != nil {
		t.Error(err)
	}
	owned(false)

	// A name that the program had before stays its own.
	if _, err := own.RequestName(ctx, testID, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	a = serve(t, &Options{Bus: own})
	if err := a.Close(); err != nil {
		t.Error(err)
	}
	owned(true)
	_, err := bus.Call(ctx, testID, ObjectPath(testID), Interface, "Activate", "a{sv}", map[string]any{})
	if err == nil {
		t.Error("Activate is still served after Close")
	}
}

// A call may close the program, as a quit action does.
func TestCloseFromAction(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	for _, own := range []bool{false, true} {
		var o Options
		if own {
			o.Bus = client(t)
		}
		apps, closed := make(chan *App, 1), make(chan error, 1)
		o.OnAction = func(string, []any, Platform) { closed <- (<-apps).Close() }
		apps <- serve(t, &o)
		client(t).CallNoReply(testID, ObjectPath(testID), Interface, "ActivateAction", "sava{sv}", "quit", []any{}, map[string]any{})
		select {
		case err := <-closed:
			if err != nil {
				t.Errorf("own bus %v: %v", own, err)
			}
		case <-time.After(testutil.Scale(5 * time.Second)):
			t.Fatalf("own bus %v: Close hangs", own)
		}
	}
}

func TestErrors(t *testing.T) {
	for _, id := range []string{"", "viewer", "org..viewer", ".org.viewer", "org.viewer.", "org.3d", "org.a b", "org.ä", "org/a.b", "a." + strings.Repeat("b", 254)} {
		if _, err := Serve(context.Background(), id, nil); !errors.Is(err, ErrInvalidID) {
			t.Errorf("%q: %v, want ErrInvalidID", id, err)
		}
	}
	if _, err := Serve(context.Background(), testID, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("without a bus: %v, want ErrUnavailable", err)
	}
}

// gapplication is what GLib's own launcher sends.
func TestGApplication(t *testing.T) {
	tool, err := exec.LookPath("gapplication")
	if err != nil {
		t.Skip("gapplication is not installed")
	}
	testutil.StartBus(t, testutil.SessionBusEnv)
	o, ch := record(Options{})
	serve(t, o)
	file := filepath.Join(t.TempDir(), "a b.txt")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"launch", testID}, "activate"},
		{[]string{"launch", testID, file}, "open"},
		{[]string{"action", testID, "new-window"}, "action new-window"},
		{[]string{"action", testID, "say", "'hello'"}, "action say"},
	} {
		cmd := exec.Command(tool, c.args...)
		cmd.Env = append(os.Environ(), "XDG_ACTIVATION_TOKEN=token-1", "DESKTOP_STARTUP_ID=token-1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("gapplication %q: %v\n%s", c.args, err, out)
			continue
		}
		got := next(t, ch)
		t.Logf("%q: %+v", c.args, got)
		if got.what != c.want {
			t.Errorf("gapplication %q: %+v, want %s", c.args, got, c.want)
		}
		switch c.want {
		case "open":
			if len(got.uris) != 1 || !strings.HasPrefix(got.uris[0], "file:///") || !strings.HasSuffix(got.uris[0], "/a%20b.txt") {
				t.Errorf("opened %q", got.uris)
			}
		case "action say":
			if !reflect.DeepEqual(got.params, []any{"hello"}) {
				t.Errorf("parameters %#v", got.params)
			}
		}
	}
}
