//go:build unix && !darwin

package assoc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestRegisterIgnoresPlantedLinks is radgo #82: links under the names a
// temporary file could be guessed to have are not written through, and
// nothing temporary is left.
func TestRegisterIgnoresPlantedLinks(t *testing.T) {
	home := sandbox(t)
	app := App{ID: "org.example.App", Name: "Example", Exec: []string{"/opt/example"}}
	victim := filepath.Join(home, "letter.txt")
	if err := os.WriteFile(victim, []byte("dear"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []string{
		filepath.Join(home, ".local/share/applications", app.ID+".desktop"),
		filepath.Join(home, ".local/share/mime/packages", app.ID+".xml"),
		filepath.Join(home, ".config/mimeapps.list"),
	}
	for _, p := range files {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.Symlink(victim, p+".tmp"); err != nil {
			t.Fatal(err)
		}
	}
	if err := RegisterContext(context.Background(), app, types); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "dear" {
		t.Errorf("a planted link was written through: %q", b)
	}
	for _, p := range files {
		if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o600 != 0o600 {
			t.Errorf("%s: %v %v", p, fi, err)
		}
		if left, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".*.tmp-*")); len(left) > 0 {
			t.Errorf("left behind: %v", left)
		}
	}
}
