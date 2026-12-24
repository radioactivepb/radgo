package filesync

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// lstatIn tells the same as os.Root.Lstat, and does not read the file: it
// gets along with a program that shares the file with nobody.
func TestLstatIn(t *testing.T) {
	dir := tempDir(t)
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("four"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readonly"), nil, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	names := []string{"f", "F", "d", "readonly", "none", "aux", "f:stream"}
	if err := os.Symlink(filepath.Join(dir, "f"), filepath.Join(dir, "link")); err == nil {
		names = append(names, "link")
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, name := range names {
		want, werr := r.Lstat(name)
		got, err := lstatIn(r, name)
		if (err == nil) != (werr == nil) || err != nil && err.Error() != werr.Error() {
			t.Errorf("%s: %v, want %v", name, err, werr)
			continue
		}
		if err != nil {
			continue
		}
		if got.Name() != want.Name() || got.Size() != want.Size() || got.Mode() != want.Mode() || !got.ModTime().Equal(want.ModTime()) || !os.SameFile(got, want) {
			t.Errorf("%s: %v, want %v", name, fs.FormatFileInfo(got), fs.FormatFileInfo(want))
		}
	}

	h := hold(t, filepath.Join(dir, "f"))
	defer syscall.CloseHandle(h)
	if _, err := r.Lstat("f"); err == nil {
		t.Log("os.Root.Lstat does not read any more either")
	}
	if fi, err := lstatIn(r, "f"); err != nil || fi.Size() != 4 {
		t.Errorf("a held file: %v, %v", fi, err)
	}
}
