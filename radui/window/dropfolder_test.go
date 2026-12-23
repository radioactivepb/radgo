package window

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDropFolder(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir()) // TMPDIR for Unix, TMP for Windows
	t.Setenv("TMP", os.Getenv("TMPDIR"))
	var d dropFolder
	d.remove() // nothing made yet
	a, err := d.next()
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.next()
	if err != nil || a == b || filepath.Dir(a) != d.root || filepath.Dir(b) != d.root {
		t.Fatalf("folders %q and %q in %q: %v", a, b, d.root, err)
	}
	if err := os.WriteFile(filepath.Join(a, "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	root := d.root
	d.remove()
	if _, err := os.Stat(root); !os.IsNotExist(err) || d.root != "" {
		t.Errorf("left %q: %v", root, err)
	}
}
