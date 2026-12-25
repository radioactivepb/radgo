package pack

import (
	"os"
	"path/filepath"
	"testing"
)

// Flatpak does not delete an app folder it did not write (#477).
func TestFlatpakKeepsOwnAppFolder(t *testing.T) {
	// "[1]": the folder's name is not a pattern.
	dir := filepath.Join(t.TempDir(), "project [1]")
	exe := filepath.Join(dir, "notes")
	src := filepath.Join(dir, "app", "main.go")
	for _, f := range []string{exe, src} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{ID: "org.example.Notes", Name: "Notes", Executable: exe}
	if _, err := a.Flatpak(dir, nil); err == nil {
		t.Error("no error")
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatal(err)
	}
	// A folder it wrote is replaced.
	out := filepath.Join(dir, "packaging")
	for range 2 {
		if _, err := a.Flatpak(out, nil); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(out)
	if err != nil || len(entries) != 2 {
		t.Errorf("left in Dir: %v, %v", entries, err)
	}
}
