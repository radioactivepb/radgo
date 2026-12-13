//go:build unix

package fileop

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Probe 3, second half: a cross-device Move refuses a tree holding a
// named pipe instead of deleting it with the source.
func TestCrossDeviceMoveRefusesSpecialFiles(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/tree/f"), "f")
	if err := syscall.Mkfifo(filepath.Join(d, "src/tree/pipe"), 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	crossDeviceRename(t)
	err := Move(bg, []string{filepath.Join(d, "src/tree")}, filepath.Join(d, "dst"), nil)
	if !errors.Is(err, ErrNotMovable) {
		t.Fatalf("err=%v", err)
	}
	if !exists(filepath.Join(d, "src/tree/pipe")) || exists(filepath.Join(d, "dst/tree")) {
		t.Fatal("source touched or partial copy left")
	}
	// A plain Copy still skips it.
	if err := Copy(bg, []string{filepath.Join(d, "src/tree")}, filepath.Join(d, "dst"), nil); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(d, "dst/tree/pipe")) || read(t, filepath.Join(d, "dst/tree/f")) != "f" {
		t.Fatal("copy of special file wrong")
	}
}
