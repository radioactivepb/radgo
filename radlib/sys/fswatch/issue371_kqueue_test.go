//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package fswatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// SYS-1 (NOT RUN: no BSD or macOS machine in the review box; written from
// the trace in the report). After a file in a watched directory is replaced
// by rename (how editors save), the kqueue backend keeps the descriptor of
// the old, deleted inode under the path (kqueue_bsd.go:65-67) and closes the
// one it had on the temporary name, which is the new inode (:147-150). A
// later write in place to the file then raises no kevent, so no event.
func TestIssue371KqueueWriteAfterAtomicReplace(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(f, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	w, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	drain := func() {
		for {
			select {
			case <-w.Events:
			case <-time.After(400 * time.Millisecond):
				return
			}
		}
	}
	// Atomic save: write a temporary file, rename it over the original.
	tmp := filepath.Join(dir, ".notes.txt.tmp")
	if err := os.WriteFile(tmp, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // let the watcher see the temporary file
	if err := os.Rename(tmp, f); err != nil {
		t.Fatal(err)
	}
	drain()
	// Now append in place, as a logger or `echo >> notes.txt` does.
	h, err := os.OpenFile(f, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	h.WriteString("more")
	h.Close()
	select {
	case ev := <-w.Events:
		t.Logf("got %v", ev)
	case <-time.After(2 * time.Second):
		t.Fatal("no event for a write to the file after it was replaced by rename")
	}
}
