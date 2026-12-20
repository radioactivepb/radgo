//go:build unix

package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// A FIFO, or a symlink to an endless device, put where the staged file
// was is refused at once: Apply must not wait on it or read it forever.
func TestApplyRefusesSpecialFiles(t *testing.T) {
	v1, v2 := binaries()
	for _, change := range []string{"fifo", "zero"} {
		t.Run(change, func(t *testing.T) {
			f := setup(t, v1)
			f.srv.put("/rel/full", v2)
			f.publish(t, &Manifest{Version: "1.1.0", Assets: []Asset{{OS: "linux", URL: "full", Size: int64(len(v2)), SHA256: sum(v2)}}})
			r, err := f.u.Check(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Download(context.Background(), nil); err != nil {
				t.Fatal(err)
			}
			staged := r.Staged()
			os.Remove(staged)
			switch change {
			case "fifo":
				if err := syscall.Mkfifo(staged, 0o600); err != nil {
					t.Skip("mkfifo:", err)
				}
			case "zero":
				if _, err := os.Stat("/dev/zero"); err != nil {
					t.Skip("no /dev/zero")
				}
				if err := os.Symlink("/dev/zero", staged); err != nil {
					t.Skip("symlink:", err)
				}
			}
			done := make(chan error, 1)
			go func() { done <- r.Apply() }()
			select {
			case err := <-done:
				if !errors.Is(err, ErrChecksum) {
					t.Fatalf("Apply = %v, want ErrChecksum", err)
				}
			case <-time.After(testutil.Scale(5 * time.Second)):
				// Unblock a FIFO open so the goroutine can finish.
				if w, err := os.OpenFile(staged, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					w.Close()
				}
				t.Fatal("Apply did not return")
			}
			if ents, _ := os.ReadDir(filepath.Dir(f.target)); len(ents) != 1 {
				t.Fatalf("leftover files: %v", ents)
			}
		})
	}
}
