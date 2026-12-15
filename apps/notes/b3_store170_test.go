package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteThroughSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	other := t.TempDir()
	target := filepath.Join(other, "real.md")
	os.WriteFile(target, []byte("old"), 0o644)
	s := &Store{Root: t.TempDir()}
	if err := os.Symlink(target, filepath.Join(s.Root, "link.md")); err != nil {
		t.Skip(err)
	}
	if err := s.Write("link.md", "new"); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(filepath.Join(s.Root, "link.md")); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("link was replaced by a regular file")
	}
	if b, _ := os.ReadFile(target); string(b) != "new" {
		t.Fatalf("target = %q, want new", b)
	}
}
