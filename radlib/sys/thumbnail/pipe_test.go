//go:build linux || darwin

package thumbnail

import (
	"context"
	"errors"
	"image/color"
	"os"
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

// A named pipe where the cache's thumbnail or failure record should be is
// no thumbnail; it is not opened.
func TestThumbnailPipeInCache(t *testing.T) {
	c := thumbCache(t, "app")
	p := thumbWrite(t, t.TempDir(), "cat.png", thumbImage(20, 10, color.White))
	src, err := SourceFor(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []string{c.Path(src.URI, Normal), c.failPath(src.URI)} {
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(at, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := c.Find(src, Normal); !errors.Is(err, ErrNotFound) {
			t.Errorf("Find: %v", err)
		}
		if c.Failed(src) {
			t.Error("Failed")
		}
		// Only the save fails: a pipe is not replaced.
		if img, err := c.Thumbnail(context.Background(), p, Normal); img == nil {
			t.Errorf("Thumbnail: %v", err)
		}
	}()
	select {
	case <-done:
	case <-time.After(testutil.Scale(10 * time.Second)):
		t.Fatal("the cache waits for a writer")
	}
}
