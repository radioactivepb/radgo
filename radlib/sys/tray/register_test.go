//go:build unix && !darwin

package tray

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// A name taken by another program, as by a second Flatpak app with the same
// PID, leaves the connection's own name to register.
func TestRegisterNameTaken(t *testing.T) {
	startBus(t)
	_, reg := startWatcher(t)
	other, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	name := fmt.Sprintf("org.kde.StatusNotifierItem-%d-%d", os.Getpid(), instances.Load()+1)
	if _, err := other.RequestName(context.Background(), name, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	tr, err := New(context.Background(), &Options{ID: "x", Icon: "y"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	if got := recv(t, reg); !strings.HasPrefix(got, ":") {
		t.Errorf("registered %q, want the unique name", got)
	}
}

// A restarted panel that refuses the first registration still gets the item.
func TestRegisterAgainAfterRefusal(t *testing.T) {
	startBus(t)
	first, reg := startWatcher(t)
	tr, err := New(context.Background(), &Options{ID: "x", Icon: "y"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	recv(t, reg)
	first.Close()

	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	var calls atomic.Int32
	again := make(chan string, 4)
	bus.Export(watcherPath, watcherIface, &dbus.Interface{Methods: map[string]dbus.Method{
		"RegisterStatusNotifierItem": {In: "s", Call: func(_ *dbus.Message, a []any) ([]any, error) {
			if calls.Add(1) == 1 {
				return nil, &dbus.CallError{Name: "org.example.NotYet"}
			}
			again <- a[0].(string)
			return nil, nil
		}},
	}})
	if _, err := bus.RequestName(context.Background(), watcherName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	recv(t, again)
}
