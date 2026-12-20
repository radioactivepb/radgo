//go:build linux

package trash

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestRenameNoReplace(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	os.WriteFile(src, []byte("src"), 0o644)
	os.WriteFile(dst, []byte("dst"), 0o644)
	ok, err := renameNoReplace(src, dst)
	if !ok {
		t.Skip("renameat2 RENAME_NOREPLACE not offered here")
	}
	if !errors.Is(err, syscall.EEXIST) {
		t.Fatalf("onto a file: %v, want EEXIST", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "dst" {
		t.Errorf("dst replaced: %q", b)
	}
	// A link in the way is kept too (os.Rename would replace it).
	link := filepath.Join(dir, "link")
	os.Symlink("nowhere", link)
	if err := rename(src, link); !errors.Is(err, syscall.EEXIST) {
		t.Errorf("onto a link: %v, want EEXIST", err)
	}
	if err := rename(src, filepath.Join(dir, "new")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "new")); string(b) != "src" {
		t.Errorf("renamed file %q", b)
	}
}

// TestToTrashTakenName checks that a files/ entry that appears without
// a .trashinfo is kept and the item gets the next name. The entry is put
// there before the call, which Move's Lstat sees; RENAME_NOREPLACE covers
// the same case when it appears between that Lstat and the rename.
func TestToTrashTakenName(t *testing.T) {
	work, homeTrash := env(t)
	os.MkdirAll(filepath.Join(homeTrash, "files"), 0o700)
	os.WriteFile(filepath.Join(homeTrash, "files", "x"), []byte("other"), 0o600)
	os.WriteFile(filepath.Join(work, "x"), []byte("mine"), 0o644)
	if err := Move(context.Background(), filepath.Join(work, "x")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(homeTrash, "files", "x")); string(b) != "other" {
		t.Errorf("existing entry replaced: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(homeTrash, "files", "x.2")); string(b) != "mine" {
		t.Errorf("item not at x.2: %q", b)
	}
}

// TestToTrashRace puts a file at the chosen files/ name between Move's
// check and its rename, as a program that does not reserve a .trashinfo
// first could. It must be kept, and the item go to the next name.
func TestToTrashRace(t *testing.T) {
	if ok, _ := renameNoReplace("/nonexistent-a", "/nonexistent-b"); !ok {
		t.Skip("renameat2 RENAME_NOREPLACE not offered here")
	}
	work, homeTrash := env(t)
	os.WriteFile(filepath.Join(work, "x"), []byte("mine"), 0o644)
	raced := false
	testHookBeforeRename = func(dst string) {
		if !raced {
			raced = true
			os.WriteFile(dst, []byte("other"), 0o600)
		}
	}
	defer func() { testHookBeforeRename = nil }()
	if err := Move(context.Background(), filepath.Join(work, "x")); err != nil {
		t.Fatal(err)
	}
	files := filepath.Join(homeTrash, "files")
	if b, _ := os.ReadFile(filepath.Join(files, "x")); string(b) != "other" {
		t.Errorf("racing file replaced: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(files, "x.2")); string(b) != "mine" {
		t.Errorf("item not at x.2: %q", b)
	}
	if _, err := os.Lstat(filepath.Join(homeTrash, "info", "x.trashinfo")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("x.trashinfo left behind: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(homeTrash, "info", "x.2.trashinfo")); err != nil {
		t.Error(err)
	}
}
