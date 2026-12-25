//go:build linux || darwin

package icontheme

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A named pipe where a theme or settings file should be does not hang the
// lookup, which holds the Theme's lock.
func TestIconthemeNamedPipes(t *testing.T) {
	root := t.TempDir()
	iconthemeFiles(t, root, map[string]string{
		"hicolor/index.theme":      iconthemeHicolor,
		"hicolor/48x48/apps/x.png": "",
		"pipes/placeholder":        "",
		"gtk-4.0/placeholder":      "",
	})
	for _, p := range []string{"pipes/index.theme", "gtk-4.0/settings.ini", "hicolor/48x48/apps/fifo.png"} {
		if err := syscall.Mkfifo(filepath.Join(root, filepath.FromSlash(p)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	within := func(what string, f func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); f() }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatalf("%s waits for a writer", what)
		}
	}
	within("index.theme", func() {
		th := &Theme{Name: "pipes", Path: []string{root}}
		if _, err := th.Find("x", 48, 1); err != nil {
			t.Error(err)
		}
	})
	within("settings.ini", func() {
		if got := userTheme(nil, []string{root}, ""); got != "hicolor" {
			t.Error(got)
		}
	})
	within("an icon", func() {
		th := &Theme{Path: []string{root}}
		if _, _, err := th.Load("fifo", 48, 1); !errors.Is(err, ErrNotFound) {
			t.Error(err)
		}
	})
}
