package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The export touches no file but the one it was asked to write: not one
// that has the name of a temporary file, nor one that such a name links to.
func TestAppExportPDFKeepsOthers(t *testing.T) {
	a, _ := newTestApp(t, map[string]string{"Trip.md": "# Trip\n"})
	dir := t.TempDir()
	out, part, other := filepath.Join(dir, "Trip.pdf"), filepath.Join(dir, "Trip.pdf.part"), filepath.Join(dir, "other")
	check := func(what string) {
		t.Helper()
		if err := a.exportPDF(out); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(part); err != nil || string(b) != "keep" {
			t.Errorf("%s: %s is %d bytes, %v; want it kept", what, filepath.Base(part), len(b), err)
		}
		if b, err := os.ReadFile(out); err != nil || len(b) < 5 || string(b[:5]) != "%PDF-" {
			t.Errorf("%s: no PDF written (%d bytes, %v)", what, len(b), err)
		}
	}
	if err := os.WriteFile(part, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("a file")
	os.Remove(part)
	os.Remove(out)
	if err := os.WriteFile(other, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, part); err != nil {
		t.Skip(err)
	}
	check("a link")
	os.Remove(out)
	if err := os.Symlink(other, out); err != nil {
		t.Fatal(err)
	}
	check("a link at the target")
	if ents, _ := os.ReadDir(dir); len(ents) != 3 {
		t.Errorf("a temporary file is left: %v", ents)
	}
	if b, _ := os.ReadFile(other); string(b) != "keep" {
		t.Errorf("the file that the links lead to was written")
	}
}
