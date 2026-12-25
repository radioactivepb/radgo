//go:build linux || darwin

package regfile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A named pipe is refused by the first look, and by the second when it
// takes the file's place in between.
func TestOpenPipe(t *testing.T) {
	dir := t.TempDir()
	p, link := filepath.Join(dir, "pipe"), filepath.Join(dir, "link")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	for name, open := range map[string]func(string) (*os.File, error){"Open": Open, "open": open} {
		for _, path := range []string{p, link} {
			done := make(chan error, 1)
			go func() { _, err := open(path); done <- err }()
			select {
			case err := <-done:
				if !errors.Is(err, ErrNotRegular) {
					t.Errorf("%s(%s): %v, want ErrNotRegular", name, filepath.Base(path), err)
				}
			case <-time.After(20 * time.Second):
				t.Fatalf("%s(%s) waits for a writer", name, filepath.Base(path))
			}
		}
	}
}
