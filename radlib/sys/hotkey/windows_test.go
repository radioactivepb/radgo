//go:build windows

package hotkey

import (
	"context"
	"errors"
	"testing"
)

// An unusual combination nobody holds.
const testKeys = "Ctrl+Alt+Shift+F23"

func registerOrSkip(t *testing.T, keys ...Hotkey) *Manager {
	t.Helper()
	m, err := Register(context.Background(), Options{AppID: "org.radon.radlib.hotkeytest"}, keys...)
	if errors.Is(err, ErrUnavailable) {
		t.Skip("no hotkeys in this session:", err)
	}
	if err != nil && !errors.Is(err, ErrInUse) {
		// A session without an interactive desktop (some CI runners)
		// refuses RegisterHotKey; the smoke list covers real machines.
		t.Skip("RegisterHotKey refused in this session:", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestWindowsRegister(t *testing.T) {
	m := registerOrSkip(t, Hotkey{ID: "test", Keys: testKeys})
	b := m.Bindings()
	if len(b) != 1 || b[0].ID != "test" || b[0].Keys != "Ctrl+Alt+Shift+F23" {
		t.Errorf("Bindings = %+v", b)
	}
	if m.HandleEvent(0) {
		t.Error("HandleEvent took an event")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := <-m.Events(); ok {
		t.Error("Events not closed")
	}
	m.Close()
	// Released: the same keys can be registered again.
	m2 := registerOrSkip(t, Hotkey{ID: "again", Keys: testKeys})
	m2.Close()
}

// TestWindowsInUse: a second Manager asking for the same keys gets
// ErrInUse, and its other keys are released again (all or none).
func TestWindowsInUse(t *testing.T) {
	m := registerOrSkip(t, Hotkey{ID: "a", Keys: testKeys})
	defer m.Close()
	_, err := Register(context.Background(), Options{},
		Hotkey{ID: "b", Keys: "Ctrl+Alt+Shift+F22"},
		Hotkey{ID: "a", Keys: testKeys})
	if !errors.Is(err, ErrInUse) {
		t.Fatalf("second Register: %v, want ErrInUse", err)
	}
	m3 := registerOrSkip(t, Hotkey{ID: "b", Keys: "Ctrl+Alt+Shift+F22"})
	m3.Close()
}

func TestWindowsBadKeys(t *testing.T) {
	if _, err := Register(context.Background(), Options{}, Hotkey{ID: "x", Keys: "Ctrl+Nope"}); !errors.Is(err, ErrBadKeys) {
		t.Errorf("Register(Ctrl+Nope) = %v, want ErrBadKeys", err)
	}
}
