//go:build linux || darwin

package thumbnail

import (
	"context"
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Opening a named pipe waits for a writer, which ctx cannot end.
func TestThumbnailPipe(t *testing.T) {
	c := thumbCache(t, "app")
	p := filepath.Join(t.TempDir(), "cat.png")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := c.Thumbnail(context.Background(), p, Normal); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrFailed) {
			t.Errorf("got %v, want ErrFailed", err)
		}
	case <-time.After(testutil.Scale(10 * time.Second)):
		t.Fatal("Thumbnail waits for a writer")
	}
	if src, err := SourceFor(p); err != nil || c.Failed(src) {
		t.Errorf("a failure was recorded (%v)", err)
	}
}
