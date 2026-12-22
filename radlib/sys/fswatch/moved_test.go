package fswatch

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestGoneButMoved: a directory renamed between the rescan of its parent
// and its own is not reported removed. The parent's next rescan reports
// the rename. One that was deleted is reported by its own rescan.
func TestGoneButMoved(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	if err := os.MkdirAll(filepath.Join(a, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := newW(t, &Options{PollInterval: time.Hour})
	if err := w.AddRecursive(root); err != nil {
		t.Fatal(err)
	}
	s := w.be.(*poller).scanner
	moved := true
	s.moved = func(string) bool { return moved }
	s.left = func(dirs []string) {
		for _, d := range dirs {
			s.dropTree(d)
		}
	}
	s.rescan(root) // sees a, then a is renamed
	mustRename(t, a, b)
	for _, d := range []string{a, filepath.Join(a, "x")} {
		if evs := s.rescan(d); len(evs) != 0 {
			t.Errorf("rescan of the renamed %s reported %v", d, evs)
		}
	}
	s.rescan(root)
	var renamed bool
	for _, ev := range drain(t, w, 50*time.Millisecond) {
		if ev.Op.Has(Remove) {
			t.Errorf("a rename reported as removal: %v", ev)
		}
		renamed = renamed || (ev.Name == b && ev.From == a)
	}
	if !renamed {
		t.Error("the rename was not reported")
	}
	if got, want := s.paths(), []string{root, b, filepath.Join(b, "x")}; !slices.Equal(got, want) {
		t.Errorf("roots %v, want %v", got, want)
	}

	moved = false
	if err := os.RemoveAll(b); err != nil {
		t.Fatal(err)
	}
	if evs := s.rescan(b); len(evs) != 1 || evs[0].Name != b || evs[0].Op != Remove {
		t.Errorf("rescan of the deleted %s reported %v, want one Remove", b, evs)
	}
}

// TestGoneMovedUnlisted: a watched directory that its parent's listing
// never held is reported removed when it moves away: no rescan of the
// parent would report it.
func TestGoneMovedUnlisted(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	if err := os.Mkdir(a, 0o755); err != nil {
		t.Fatal(err)
	}
	w := newW(t, &Options{PollInterval: time.Hour})
	if err := w.AddRecursive(root); err != nil {
		t.Fatal(err)
	}
	s := w.be.(*poller).scanner
	s.moved = func(string) bool { return true }
	s.mu.Lock()
	delete(s.roots[root].snap, "a")
	s.mu.Unlock()
	mustRename(t, a, filepath.Join(root, "b"))
	if evs := s.rescan(a); len(evs) != 1 || evs[0].Name != a || evs[0].Op != Remove {
		t.Errorf("rescan reported %v, want one Remove of %s", evs, a)
	}
	if got := s.paths(); slices.Contains(got, a) {
		t.Errorf("%s is still watched: %v", a, got)
	}
}
