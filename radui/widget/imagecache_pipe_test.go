//go:build linux || darwin

package widget

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Opening a named pipe waits for a writer and would hold one of the
// cache's few loading slots for good.
func TestImageCachePipe(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cat.png")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewImageCache(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := c.Load(ctx, p, 0, 0); err == nil || ctx.Err() != nil {
		t.Fatalf("Load: %v, want an error at once", err)
	}
	if n := maxImageLoads() - c.queue.free; n != 0 {
		t.Errorf("%d loading slots still taken", n)
	}
}
