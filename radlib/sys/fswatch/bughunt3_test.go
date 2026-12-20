//go:build linux

package fswatch

import (
	"os"
	"path/filepath"
	"testing"
)

// untilSentinel collects event names outside sentinel's folder until one
// for sentinel arrives. All
// events come from one inotify queue in order, so an event for a write made
// before the sentinel's arrives before it, if it arrives at all.
func untilSentinel(t *testing.T, w *Watcher, sentinel string) map[string]bool {
	t.Helper()
	seen := map[string]bool{}
	for {
		select {
		case ev := <-w.Events:
			if ev.Name == sentinel {
				return seen
			}
			if filepath.Dir(ev.Name) != filepath.Dir(sentinel) {
				seen[ev.Name] = true
			}
		case err := <-w.Errors:
			t.Fatal(err)
		}
	}
}

// Two paths to one watched inode (here a symlink) share inotify's single
// watch descriptor: both report events, and removing one keeps the other
// working (#239).
func TestSameInodeTwoPaths(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "d")
	other := filepath.Join(root, "other")
	for _, d := range []string{dir, other} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	w, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for _, p := range []string{dir, link, other} {
		if err := w.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p string) {
		t.Helper()
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write(filepath.Join(dir, "a"))
	write(filepath.Join(other, "s1"))
	seen := untilSentinel(t, w, filepath.Join(other, "s1"))
	for _, p := range []string{filepath.Join(dir, "a"), filepath.Join(link, "a")} {
		if !seen[p] {
			t.Errorf("no event for %s with both paths added; got %v", p, seen)
		}
	}

	if err := w.Remove(link); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dir, "b"))
	write(filepath.Join(other, "s2"))
	seen = untilSentinel(t, w, filepath.Join(other, "s2"))
	if !seen[filepath.Join(dir, "b")] {
		t.Errorf("%s no longer reports after Remove(%s); got %v", dir, link, seen)
	}
	if seen[filepath.Join(link, "b")] {
		t.Errorf("removed path %s still reports", link)
	}

	if err := w.Remove(dir); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dir, "c"))
	write(filepath.Join(other, "s3"))
	if seen = untilSentinel(t, w, filepath.Join(other, "s3")); len(seen) != 0 {
		t.Errorf("events after both paths were removed: %v", seen)
	}
}
