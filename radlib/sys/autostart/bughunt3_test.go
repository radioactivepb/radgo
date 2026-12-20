//go:build unix

package autostart

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// An App.ID that would name a file outside the autostart folder is
// rejected by Enable, Disable and Enabled, which touch nothing (#241).
func TestIDTraversal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CONFIG_DIRS", filepath.Join(home, "etc"))
	victim := filepath.Join(home, "victim.desktop")
	if err := os.WriteFile(victim, []byte("[Desktop Entry]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, id := range []string{"", ".", "..", "../../escaped", "../victim", "a/b", `a\b`, "a\x00b", "a\nb"} {
		if err := Enable(ctx, App{ID: id, Exec: []string{"/bin/true"}}); err == nil {
			t.Errorf("Enable(%q) accepted", id)
		}
		if err := Disable(ctx, id); err == nil {
			t.Errorf("Disable(%q) accepted", id)
		}
		if _, err := Enabled(id); err == nil {
			t.Errorf("Enabled(%q) accepted", id)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "escaped.desktop")); err == nil {
		t.Error("Enable wrote outside the autostart folder")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("Disable removed a file outside the autostart folder: %v", err)
	}
}
