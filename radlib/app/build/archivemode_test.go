package build

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestArchiveModes writes archives from files whose disk modes are what
// Windows reports (no executable bit anywhere, #185): the binary and
// scripts must still be 0755 in the archive and the rest 0644.
func TestArchiveModes(t *testing.T) {
	dir := t.TempDir()
	mk := func(name, body string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		os.Chmod(p, mode)
		return p
	}
	files := []string{
		mk("hello", "\x7fELF binary", 0o666),
		mk("install.sh", "#!/bin/sh\necho hi\n", 0o666),
		mk("README", "read me\n", 0o600),
		mk("tool", "binary", 0o700), // executable on disk
	}
	want := map[string]os.FileMode{"hello": 0o755, "install.sh": 0o755, "README": 0o644, "tool": 0o755}
	content := map[string]string{"hello": "\x7fELF binary", "install.sh": "#!/bin/sh\necho hi\n", "README": "read me\n", "tool": "binary"}
	// "tool" is an extra file, not the program, so only its disk mode
	// makes it executable. Windows cannot store that mode (os.Chmod keeps
	// only the read-only bit), so there it is an ordinary file: 0644.
	// The program and the script are 0755 everywhere.
	if fi, err := os.Stat(files[3]); err != nil {
		t.Fatal(err)
	} else if fi.Mode().Perm()&0o111 == 0 {
		want["tool"] = 0o644
	}
	mtime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	tgz := filepath.Join(dir, "out", "a.tar.gz")
	if err := writeArchive(tgz, "a", flatFiles(files), 1, mtime); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(tgz)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	n := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		n++
		base := filepath.Base(h.Name)
		if got := os.FileMode(h.Mode); got != want[base] {
			t.Errorf("tar %s: mode %v, want %v", h.Name, got, want[base])
		}
		if b, _ := io.ReadAll(tr); string(b) != content[base] {
			t.Errorf("tar %s: content %q", h.Name, b)
		}
	}
	if n != len(want) {
		t.Errorf("tar has %d entries", n)
	}

	zp := filepath.Join(dir, "out", "a.zip")
	if err := writeArchive(zp, "a", flatFiles(files), 1, mtime); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(zp)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, zf := range zr.File {
		base := filepath.Base(zf.Name)
		if got := zf.Mode(); got != want[base] {
			t.Errorf("zip %s: mode %v, want %v", zf.Name, got, want[base])
		}
		rc, _ := zf.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		if string(b) != content[base] {
			t.Errorf("zip %s: content %q", zf.Name, b)
		}
	}
}
