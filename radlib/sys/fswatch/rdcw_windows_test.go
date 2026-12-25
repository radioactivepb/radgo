//go:build windows

package fswatch

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestRDCWIsNative(t *testing.T) {
	w := newW(t, nil)
	if _, ok := w.be.(*rdcw); !ok {
		t.Fatalf("native backend is %T, want *rdcw", w.be)
	}
}

// TestRDCWManyFiles creates more files at once than one 64 KB buffer
// holds: whether or not the buffer overflows, every file is reported.
func TestRDCWManyFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	dir := t.TempDir()
	w := newW(t, nil)
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	const n = 5000
	want := map[string]bool{}
	for i := 0; i < n; i++ {
		p := filepath.Join(dir, fmt.Sprintf("file-with-a-longish-name-%05d.txt", i))
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		want[p] = true
	}
	deadline := time.After(testutil.Scale(30 * time.Second))
	for len(want) > 0 {
		select {
		case ev := <-w.Events:
			if ev.Op.Has(Create) {
				delete(want, ev.Name)
			}
		case err := <-w.Errors:
			t.Fatalf("watcher error: %v", err)
		case <-deadline:
			t.Fatalf("%d of %d files not reported", len(want), n)
		}
	}
}

// TestRDCWParentRename: a recursive root holds one handle, on the root, so
// directories inside it can be renamed (and are reported) but the root's
// own parent cannot (the documented limit).
func TestRDCWParentRename(t *testing.T) {
	top := t.TempDir()
	parent := filepath.Join(top, "p")
	root := filepath.Join(parent, "w")
	if err := os.MkdirAll(filepath.Join(root, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := newW(t, nil)
	if err := w.AddRecursive(root); err != nil {
		t.Fatal(err)
	}
	sub2 := filepath.Join(root, "sub2")
	mustRename(t, filepath.Join(root, "sub"), sub2)
	waitFor(t, w, func(e Event) bool { return e.Name == sub2 && e.Op.Has(Create) && e.IsDir })
	drain(t, w, settle(w))
	if err := os.Rename(filepath.Join(sub2, "deep"), filepath.Join(sub2, "deep2")); err != nil {
		t.Errorf("rename below the root refused: %v", err)
	}
	if err := os.Rename(parent, filepath.Join(top, "p2")); err == nil {
		t.Error("renaming the root's parent succeeded; the package doc says Windows refuses it")
		os.Rename(filepath.Join(top, "p2"), parent)
	}
	drain(t, w, settle(w))
	want := []string{root, sub2, filepath.Join(sub2, "deep2")}
	if got := watchedPaths(t, w); !slices.Equal(got, want) {
		t.Errorf("watched: %v, want %v", got, want)
	}
}

// TestRDCWWriteKeptOpen: a write through a handle that stays open is
// reported, even if the directory listing does not show it yet.
func TestRDCWWriteKeptOpen(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "log")
	if err := os.WriteFile(f, []byte("start\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, f} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			w := newW(t, nil)
			if err := w.Add(path); err != nil {
				t.Fatal(err)
			}
			fh, err := os.OpenFile(f, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer fh.Close()
			if _, err := fh.WriteString("more\n"); err != nil {
				t.Fatal(err)
			}
			fh.Sync()
			waitFor(t, w, func(e Event) bool { return e.Name == f && e.Op.Has(Write) })
		})
	}
}

// TestRDCWDeleteWatchedDir: deleting a directory given to Add, while its
// handle is open, finishes, and the directory is reported removed.
func TestRDCWDeleteWatchedDir(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "d")
	if err := os.MkdirAll(filepath.Join(dir, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o644)
	w := newW(t, nil)
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	waitFor(t, w, func(e Event) bool { return e.Name == dir && e.Op.Has(Remove) })
	drain(t, w, settle(w))
	if got := watchedPaths(t, w); len(got) != 0 {
		t.Errorf("still watched: %v", got)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("directory still there: %v", err)
	}
	// The same path made again can be watched again.
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	g := filepath.Join(dir, "g")
	os.WriteFile(g, nil, 0o644)
	waitFor(t, w, func(e Event) bool { return e.Name == g && e.Op.Has(Create) })
}

// TestRDCWHandles: handles are shared and closed when nothing needs them.
func TestRDCWHandles(t *testing.T) {
	top := t.TempDir()
	os.MkdirAll(filepath.Join(top, "a", "b"), 0o755)
	file := filepath.Join(top, "a", "conf")
	os.WriteFile(file, nil, 0o644)
	w := newW(t, nil)
	b := w.be.(*rdcw)
	open := func() int {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.byDir)
	}
	if err := w.AddRecursive(top); err != nil {
		t.Fatal(err)
	}
	if err := w.Add(file); err != nil {
		t.Fatal(err)
	}
	if n := open(); n != 1 {
		t.Errorf("%d handles for a recursive root and a file below it, want 1", n)
	}
	if err := w.Remove(top); err != nil {
		t.Fatal(err)
	}
	if n := open(); n != 0 {
		t.Errorf("%d handles after Remove, want 0", n)
	}
	if err := w.Add(file); err != nil {
		t.Fatal(err)
	}
	if err := w.Add(filepath.Join(top, "a")); err != nil {
		t.Fatal(err)
	}
	if n := open(); n != 1 {
		t.Errorf("%d handles for a directory and a file in it, want 1", n)
	}
	w.Remove(file)
	if n := open(); n != 1 {
		t.Errorf("%d handles with the directory still watched, want 1", n)
	}
	w.Remove(filepath.Join(top, "a"))
	if n := open(); n != 0 {
		t.Errorf("%d handles with nothing watched, want 0", n)
	}

	// Handles opened before a recursive root above them are taken over
	// by its one handle, so the directories in between can be renamed.
	if err := w.Add(filepath.Join(top, "a", "b")); err != nil {
		t.Fatal(err)
	}
	if err := w.Add(top); err != nil {
		t.Fatal(err)
	}
	if err := w.AddRecursive(top); err != nil {
		t.Fatal(err)
	}
	if n := open(); n != 1 {
		t.Errorf("%d handles after AddRecursive over Add, want 1", n)
	}
	if err := os.Rename(filepath.Join(top, "a"), filepath.Join(top, "a2")); err != nil {
		t.Errorf("rename inside a recursive root: %v", err)
	}
}

// TestRDCWMovedQuietly: a directory renamed inside a recursive root is
// reported as a rename, not as its old name and what was below it
// removed, also when the rename is seen before its notification.
func TestRDCWMovedQuietly(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	if err := os.MkdirAll(filepath.Join(a, "x", "y"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "other")
	os.Mkdir(other, 0o755)
	w := newW(t, nil)
	if err := w.AddRecursive(root); err != nil {
		t.Fatal(err)
	}
	// A write first, then the renames at once: the rescan for the write
	// may see them before their notifications.
	os.WriteFile(filepath.Join(root, "f"), nil, 0o644)
	mustRename(t, a, filepath.Join(root, "b"))
	mustRename(t, filepath.Join(root, "b", "x"), filepath.Join(other, "x"))
	want := []string{root, filepath.Join(root, "b"), other, filepath.Join(other, "x"), filepath.Join(other, "x", "y")}
	// On a busy machine the watcher can be quiet for longer than settle
	// with work left, so wait for what it is to watch in the end.
	var evs []Event
	for deadline := time.Now().Add(10 * time.Second); ; {
		evs = append(evs, drain(t, w, settle(w))...)
		if slices.Equal(watchedPaths(t, w), want) || time.Now().After(deadline) {
			break
		}
	}
	evs = append(evs, drain(t, w, settle(w))...)
	for _, ev := range evs {
		if ev.Op.Has(Remove) && (ev.Name == a || below(ev.Name, a)) {
			t.Errorf("a moved directory reported removed: %v", ev)
		}
	}
	if got := watchedPaths(t, w); !slices.Equal(got, want) {
		t.Errorf("watched:\n got %v\nwant %v", got, want)
	}
}

// TestRDCWFileCase: a file given to Add in another case than on disk is
// still reported, under the name it was given.
func TestRDCWFileCase(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	given := filepath.Join(dir, "Settings.JSON")
	w := newW(t, nil)
	if err := w.Add(given); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"a":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, w, func(e Event) bool { return e.Name == given && e.Op.Has(Write) })
}

// TestRDCWForgetsDeletedDirs: a program that watches ever new folders keeps
// nothing of those that were deleted.
func TestRDCWForgetsDeletedDirs(t *testing.T) {
	top := t.TempDir()
	w := newW(t, nil)
	b := w.be.(*rdcw)
	for i := range 20 {
		d := filepath.Join(top, fmt.Sprint("d", i))
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := w.Add(d); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(d); err != nil {
			t.Fatal(err)
		}
		waitFor(t, w, func(e Event) bool { return e.Name == d && e.Op.Has(Remove) })
	}
	drain(t, w, settle(w))
	b.mu.Lock()
	defer b.mu.Unlock()
	if n := len(b.failed) + len(b.byDir) + len(b.byKey) + len(b.rootOf) + len(b.index) + len(b.polled) + len(b.reopen) + len(b.dirID); n != 0 {
		t.Errorf("%d entries left of deleted folders: failed %v, dirID %v, index %v", n, b.failed, b.dirID, b.index)
	}
}

// TestReadIDGone (#612): a name that is no longer there is told apart from
// one that can be read.
func TestReadIDGone(t *testing.T) {
	dir := t.TempDir()
	if id, gone := readID(dir, nil); gone || !id.valid() {
		t.Errorf("a directory: identity %v, gone %v", id, gone)
	}
	for _, p := range []string{filepath.Join(dir, "none"), filepath.Join(dir, "none", "below")} {
		if _, gone := readID(p, nil); !gone {
			t.Errorf("%s: not reported gone", p)
		}
	}
}
