package httpcache

import (
	"git.radon.win/radon/radgo/internal/filecache"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// windowsRename acts as os.Rename does on Windows when the target is open:
// it refuses to replace an existing file. During a revalidation the target
// is always open (the body from Get), so this is what DiskStore meets there.
func windowsRename(t *testing.T) {
	old := filecache.Rename
	filecache.Rename = func(from, to string) error {
		if _, err := os.Lstat(to); err == nil {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: syscall.EACCES}
		}
		return os.Rename(from, to)
	}
	t.Cleanup(func() { filecache.Rename = old })
}

// TestDiskStoreRenameCannotReplace runs TestDiskStore as on Windows, where it
// failed with "persisted entry" (#185): the 304's UpdateMeta could not
// replace the entry, so the new store found it stale.
func TestDiskStoreRenameCannotReplace(t *testing.T) {
	windowsRename(t)
	TestDiskStore(t)
}

// TestDiskStoreUpdateWhileOpen replaces an entry while a body from Get is
// still open, and checks that no temporary file is left behind.
func TestDiskStoreUpdateWhileOpen(t *testing.T) {
	windowsRename(t)
	dir := t.TempDir()
	s := &DiskStore{Dir: dir}
	m := &Meta{URL: "k", Status: 200, Header: http.Header{"Etag": {`"1"`}}, BodySize: 4}
	if err := s.Put("k", m, []byte("body")); err != nil {
		t.Fatal(err)
	}
	_, body, err := s.Get("k")
	if err != nil {
		t.Fatal(err)
	}
	m2 := *m
	m2.Header = http.Header{"Etag": {`"2"`}}
	if err := s.UpdateMeta("k", &m2); err != nil {
		t.Fatalf("UpdateMeta with a body open: %v", err)
	}
	b, _ := io.ReadAll(body)
	body.Close()
	if string(b) != "body" {
		t.Fatalf("open body read %q", b)
	}
	got, body, err := s.Get("k")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(body)
	body.Close()
	if got.Header.Get("Etag") != `"2"` || string(b) != "body" {
		t.Fatalf("after UpdateMeta: etag %q body %q", got.Header.Get("Etag"), b)
	}
	if err := s.Put("k", m, []byte("next")); err != nil {
		t.Fatalf("Put over an existing entry: %v", err)
	}
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), ".tmp-") {
			t.Errorf("left behind: %s", p)
		}
		return nil
	})
}
