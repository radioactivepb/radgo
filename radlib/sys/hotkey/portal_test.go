//go:build unix && !darwin

package hotkey

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// startBus runs a private session bus for the test, one that starts no
// services (#187), and points DBUS_SESSION_BUS_ADDRESS at it.
func startBus(t *testing.T) {
	t.Helper()
	testutil.StartBus(t, testutil.SessionBusEnv)
}

const (
	pName = "org.freedesktop.portal.Desktop"
	pPath = "/org/freedesktop/portal/desktop"
	gsIf  = "org.freedesktop.portal.GlobalShortcuts"
)

// fakeGS is a GlobalShortcuts portal.
type fakeGS struct {
	bus     *dbus.Client
	mu      sync.Mutex // session and bound are set on the bus goroutine
	session string
	closed  chan string
	bound   []any
	parent  any
}

func (f *fakeGS) getParent() any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.parent
}

func (f *fakeGS) getSession() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.session
}

func (f *fakeGS) getBound() []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bound
}

func requestPath(sender, token string) string {
	return pPath + "/request/" + strings.ReplaceAll(strings.TrimPrefix(sender, ":"), ".", "_") + "/" + token
}

func newFakeGS(t *testing.T) *fakeGS {
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	f := &fakeGS{bus: bus, closed: make(chan string, 1)}
	respond := func(req string, results map[string]any) {
		go func() {
			time.Sleep(10 * time.Millisecond)
			bus.Emit(req, "org.freedesktop.portal.Request", "Response", "ua{sv}", uint32(0), results)
		}()
	}
	bus.Export(pPath, gsIf, &dbus.Interface{
		Props: map[string]dbus.Prop{"version": {Sig: "u", Get: func() any { return uint32(2) }}},
		Methods: map[string]dbus.Method{
			"CreateSession": {In: "a{sv}", Out: "o", Call: func(m *dbus.Message, a []any) ([]any, error) {
				o := a[0].(map[string]any)
				req := requestPath(m.Sender, o["handle_token"].(string))
				session := pPath + "/session/x/" + o["session_handle_token"].(string)
				f.mu.Lock()
				f.session = session
				f.mu.Unlock()
				bus.Export(session, "org.freedesktop.portal.Session", &dbus.Interface{Methods: map[string]dbus.Method{
					"Close": {Call: func(*dbus.Message, []any) ([]any, error) { f.closed <- session; return nil, nil }},
				}})
				respond(req, map[string]any{"session_handle": f.session})
				return []any{req}, nil
			}},
			"BindShortcuts": {In: "oa(sa{sv})sa{sv}", Out: "o", Call: func(m *dbus.Message, a []any) ([]any, error) {
				bound := a[1].([]any)
				f.mu.Lock()
				f.bound, f.parent = bound, a[2]
				f.mu.Unlock()
				req := requestPath(m.Sender, a[3].(map[string]any)["handle_token"].(string))
				var out []any
				for _, s := range bound {
					s := s.([]any)
					o := s[1].(map[string]any)
					out = append(out, []any{s[0], map[string]any{"description": o["description"], "trigger_description": "Ctrl+Alt+T"}})
				}
				respond(req, map[string]any{"shortcuts": dbus.Variant{Sig: "a(sa{sv})", Value: out}})
				return []any{req}, nil
			}},
		},
	})
	bus.RequestName(context.Background(), pName, dbus.NameFlagDoNotQueue)
	return f
}

func TestPortal(t *testing.T) {
	startBus(t)
	f := newFakeGS(t)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	m, err := Register(ctx, &Options{AppID: "org.example.Test", Parent: "x11:2a"},
		Hotkey{ID: "talk", Description: "Push to talk", Keys: "Ctrl+Alt+T"},
		Hotkey{ID: "show", Description: "Show"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.getBound()) != 2 {
		t.Fatalf("bound %v", f.getBound())
	}
	if f.getParent() != "x11:2a" {
		t.Errorf("parent %q", f.getParent())
	}
	o := f.getBound()[0].([]any)[1].(map[string]any)
	if o["preferred_trigger"] != "CTRL+ALT+t" || o["description"] != "Push to talk" {
		t.Errorf("shortcut %v", o)
	}
	if _, ok := f.getBound()[1].([]any)[1].(map[string]any)["preferred_trigger"]; ok {
		t.Error("trigger without keys")
	}
	if b := m.Bindings(); len(b) != 2 || b[0].ID != "talk" || b[0].Keys != "Ctrl+Alt+T" {
		t.Errorf("bindings %v", b)
	}
	f.bus.Emit(pPath, gsIf, "Activated", "osta{sv}", "/other/session", "talk", uint64(1), map[string]any{})
	f.bus.Emit(pPath, gsIf, "Activated", "osta{sv}", f.getSession(), "talk", uint64(1000), map[string]any{"activation_token": "tk"})
	f.bus.Emit(pPath, gsIf, "Deactivated", "osta{sv}", f.getSession(), "talk", uint64(1500), map[string]any{})
	for i, want := range []Event{{ID: "talk", Pressed: true, ActivationToken: "tk"}, {ID: "talk"}} {
		select {
		case ev := <-m.Events():
			if ev.ID != want.ID || ev.Pressed != want.Pressed || ev.ActivationToken != want.ActivationToken {
				t.Errorf("event %d: %+v", i, ev)
			}
		case <-time.After(testutil.Scale(5 * time.Second)):
			t.Fatal("no event")
		}
	}
	m.Close()
	select {
	case s := <-f.closed:
		if s != f.getSession() {
			t.Error(s)
		}
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("session not closed")
	}
	if _, ok := <-m.Events(); ok {
		t.Error("events open after Close")
	}
}

// TestPortalNilOptions: nil Options binds, with no parent window.
func TestPortalNilOptions(t *testing.T) {
	startBus(t)
	f := newFakeGS(t)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	m, err := Register(ctx, nil, Hotkey{ID: "talk", Keys: "Ctrl+Alt+T"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if f.getParent() != "" || len(m.Bindings()) != 1 {
		t.Errorf("parent %q, bindings %v", f.getParent(), m.Bindings())
	}
}

func TestNoPortal(t *testing.T) {
	startBus(t)
	if _, err := Register(context.Background(), nil, Hotkey{ID: "x", Keys: "Ctrl+X"}); err != ErrUnavailable {
		t.Errorf("got %v", err)
	}
}

// A context that has ended is reported as such, not as a desktop without
// global shortcuts.
func TestRegisterCancelled(t *testing.T) {
	startBus(t)
	newFakeGS(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Register(ctx, Options{}, Hotkey{ID: "x", Keys: "Ctrl+Alt+T"}); !errors.Is(err, context.Canceled) {
		t.Errorf("Register on an ended context: %v", err)
	}
}
