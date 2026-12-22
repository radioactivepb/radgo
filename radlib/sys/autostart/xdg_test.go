//go:build unix && !darwin

package autostart

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Links under the names a temporary file could be guessed to have are not
// written through, and nothing temporary is left.
func TestIgnoresPlantedLinks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CONFIG_DIRS", filepath.Join(home, "etc"))
	victim := filepath.Join(home, "letter.txt")
	sys := filepath.Join(home, "etc/autostart/org.example.App.desktop")
	path := filepath.Join(home, ".config/autostart/org.example.App.desktop")
	for _, p := range []string{path, sys} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{victim, sys} {
		if err := os.WriteFile(p, []byte("dear"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(victim, path+".tmp"); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		if b, _ := os.ReadFile(victim); string(b) != "dear" {
			t.Errorf("a planted link was written through: %q", b)
		}
		if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
			t.Errorf("%s: %v %v", path, fi, err)
		}
		if ents, _ := os.ReadDir(filepath.Dir(path)); len(ents) != 2 {
			t.Errorf("%v in the folder, want the entry and the planted link", ents)
		}
	}
	ctx := context.Background()
	if err := Enable(ctx, App{ID: "org.example.App", Exec: []string{"/opt/ex"}}); err != nil {
		t.Fatal(err)
	}
	check()
	// Disable hides the system's entry with a file of the user's.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, path); err != nil {
		t.Fatal(err)
	}
	if err := Disable(ctx, "org.example.App"); err != nil {
		t.Fatal(err)
	}
	check()
}

// A $SNAP inherited from a Snap terminal does not send Enable to the
// portal (the tests have no session bus, so that would fail).
func TestInheritedSnap(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("SNAP", "/snap/term/3")
	if err := Enable(context.Background(), App{ID: "org.example.App", Exec: []string{"/opt/ex"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "autostart/org.example.App.desktop")); err != nil {
		t.Error(err)
	}
}
