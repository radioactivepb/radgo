package power

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// release returns although the screen saver service has stopped answering.
func TestReleaseStuckService(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	srv, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	stuck := make(chan struct{})
	defer srv.Close()
	defer close(stuck)
	const name, path = "org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver"
	srv.Export(path, name, &dbus.Interface{Methods: map[string]dbus.Method{
		"Inhibit":   {In: "ss", Out: "u", Call: func(*dbus.Message, []any) ([]any, error) { return []any{uint32(1)}, nil }},
		"UnInhibit": {In: "u", Call: func(*dbus.Message, []any) ([]any, error) { <-stuck; return nil, nil }},
	}})
	if _, err := srv.RequestName(context.Background(), name, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	release, err := Inhibit(context.Background(), InhibitIdle, "test")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { release(); close(done) }()
	select {
	case <-done:
	case <-time.After(testutil.Scale(10 * time.Second)):
		t.Fatal("release hangs")
	}
}
