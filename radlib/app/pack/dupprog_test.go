package pack

import (
	"os"
	"path/filepath"
	"testing"
)

// Two further programs of the same file name cannot both ship: one would
// silently replace the other.
func TestProgramsSameName(t *testing.T) {
	dir := t.TempDir()
	put := func(p string) string {
		p = filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(p), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	app := &App{
		ID: "org.example.Notes", Name: "Notes", Executable: put("notes"),
		Programs: []string{put("a/tool"), put("b/Tool")},
	}
	if _, err := app.AppDir(dir, ""); err == nil {
		t.Error("AppDir took two programs named tool")
	}
	if _, err := app.Bundle(dir); err == nil {
		t.Error("Bundle took two programs named tool")
	}
}
