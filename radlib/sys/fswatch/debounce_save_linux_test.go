package fswatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRelist: after lost events the names of a watched directory are
// read again, so that a rename over a file made meanwhile is known to
// replace it.
func TestRelist(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	w := newW(t, &Options{Debounce: time.Millisecond})
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	in, ok := w.be.(*inotify)
	if !ok {
		t.Skip("no inotify")
	}
	in.mu.Lock()
	wd := in.path[dir]
	delete(in.names[wd], "f")
	in.mu.Unlock()
	in.relist()
	in.mu.Lock()
	defer in.mu.Unlock()
	if _, ok := in.names[wd]["f"]; !ok {
		t.Errorf("names %v, want f", in.names[wd])
	}
}
