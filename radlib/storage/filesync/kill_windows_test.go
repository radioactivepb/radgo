package filesync

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// renameFolder renames a folder as a user does. It does not replace a file:
// os.Rename would, which destroys a version that the model then misses.
func renameFolder(from, to string) error {
	f, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := syscall.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return syscall.MoveFile(f, t)
}

// TestKillModelRenameFolder checks the model's own rename (issue 615).
func TestKillModelRenameFolder(t *testing.T) {
	dir := t.TempDir()
	folder, file := filepath.Join(dir, "e"), filepath.Join(dir, "A")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := renameFolder(folder, file); err == nil {
		t.Fatal("a folder was renamed onto a file")
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "kept" {
		t.Fatalf("the file: %q %v", b, err)
	}
}
