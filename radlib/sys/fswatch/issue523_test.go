package fswatch

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

// watchedPaths lists what the watcher's backend watches.
func watchedPaths(t *testing.T, w *Watcher) []string {
	t.Helper()
	be, ok := w.be.(interface{ paths() []string })
	if !ok {
		t.Fatalf("backend %T does not list its paths", w.be)
	}
	return be.paths()
}

// mustRename renames from to to. Windows refuses to rename a directory
// while anything below it is open, and the watcher opens the directories
// of a new tree for a moment to list them: there it tries for a second,
// as programs that move directories on Windows do.
func mustRename(t *testing.T, from, to string) {
	t.Helper()
	err := os.Rename(from, to)
	for i := 0; err != nil && runtime.GOOS == "windows" && errors.Is(err, fs.ErrPermission) && i < 100; i++ {
		time.Sleep(10 * time.Millisecond)
		err = os.Rename(from, to)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// writeAndCount creates file, waits for the watcher to go quiet and
// checks that the file was reported created exactly once and that
// nothing was reported under one of the stale directory names.
func writeAndCount(t *testing.T, w *Watcher, file string, stale ...string) {
	t.Helper()
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	creates := 0
	for _, ev := range drain(t, w, settle(w)) {
		if ev.Name == file && ev.Op.Has(Create) {
			creates++
		}
		for _, old := range stale {
			if below(ev.Name, old) {
				t.Errorf("event under %s, a name the directory no longer has: %v", old, ev)
			}
		}
	}
	if creates != 1 {
		t.Errorf("%d Create events for %s, want 1", creates, file)
	}
}

// #523: a directory renamed below a recursive root kept its old name in
// the inotify table next to the new one. Every later event came twice,
// once more per rename, and the new name was reported renamed away.
func TestIssue523RecursiveDirRename(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		root := t.TempDir()
		a, b, c := filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "c")
		if err := os.MkdirAll(filepath.Join(a, "x", "y"), 0o755); err != nil {
			t.Fatal(err)
		}
		w := newW(t, o)
		if err := w.AddRecursive(root); err != nil {
			t.Fatal(err)
		}

		mustRename(t, a, b)
		var fromA bool
		for _, ev := range drain(t, w, settle(w)) {
			if ev.Name == b && ev.Op.Has(Rename) {
				t.Errorf("the new name is reported renamed away: %v", ev)
			}
			if ev.Name == b && ev.Op.Has(Create) && ev.From == a {
				fromA = true
			}
		}
		if !fromA {
			t.Errorf("no Create for %s from %s", b, a)
		}
		want := []string{root, b, filepath.Join(b, "x"), filepath.Join(b, "x", "y")}
		if got := watchedPaths(t, w); !slices.Equal(got, want) {
			t.Errorf("watched after the rename:\n got %v\nwant %v", got, want)
		}
		writeAndCount(t, w, filepath.Join(b, "f"), a)
		writeAndCount(t, w, filepath.Join(b, "x", "y", "deep"), a)

		// Each further rename used to add one more copy.
		mustRename(t, b, c)
		drain(t, w, settle(w))
		writeAndCount(t, w, filepath.Join(c, "x", "y", "deep2"), a, b)

		// A rename further down, and a directory made afterwards.
		mustRename(t, filepath.Join(c, "x"), filepath.Join(c, "z"))
		drain(t, w, settle(w))
		writeAndCount(t, w, filepath.Join(c, "z", "y", "deep3"), a, b, filepath.Join(c, "x"))
		if err := os.Mkdir(filepath.Join(c, "z", "new"), 0o755); err != nil {
			t.Fatal(err)
		}
		drain(t, w, settle(w))
		writeAndCount(t, w, filepath.Join(c, "z", "new", "f"), a, b, filepath.Join(c, "x"))
	})
}

// #523: Remove of a recursive root walked the tree as it was on disk, so
// a directory still watched under an old name stayed watched.
func TestIssue523RemoveAfterRename(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "sub", "deep"), 0o755); err != nil {
			t.Fatal(err)
		}
		w := newW(t, o)
		if err := w.AddRecursive(root); err != nil {
			t.Fatal(err)
		}
		mustRename(t, filepath.Join(root, "sub"), filepath.Join(root, "sub2"))
		drain(t, w, settle(w))
		if err := w.Remove(root); err != nil {
			t.Fatal(err)
		}
		if got := watchedPaths(t, w); len(got) != 0 {
			t.Errorf("still watched after Remove: %v", got)
		}
		drain(t, w, 50*time.Millisecond)
		for _, f := range []string{"f", "sub2/f", "sub2/deep/f"} {
			if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(f)), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if evs := drain(t, w, settle(w)); len(evs) != 0 {
			t.Errorf("events after Remove(root): %v", evs)
		}
	})
}

// Remove of a recursive root goes by what is watched, not by what is on
// disk: a directory renamed since the watcher last looked is dropped
// too. The interval is long enough that the poller never looks.
func TestIssue523RemoveBeforeRescan(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := newW(t, &Options{PollInterval: time.Hour})
	if err := w.AddRecursive(root); err != nil {
		t.Fatal(err)
	}
	if got := watchedPaths(t, w); len(got) != 3 {
		t.Fatalf("watched: %v", got)
	}
	mustRename(t, filepath.Join(root, "sub"), filepath.Join(root, "sub2"))
	if err := w.Remove(root); err != nil {
		t.Fatal(err)
	}
	if got := watchedPaths(t, w); len(got) != 0 {
		t.Errorf("still watched after Remove: %v", got)
	}
}

// Remove of a recursive root also stops what Add put below it.
func TestIssue523RemoveCoversAdd(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		root := t.TempDir()
		file := filepath.Join(root, "sub", "file")
		if err := os.Mkdir(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		w := newW(t, o)
		if err := w.Add(file); err != nil {
			t.Fatal(err)
		}
		if err := w.AddRecursive(root); err != nil {
			t.Fatal(err)
		}
		if err := w.Remove(root); err != nil {
			t.Fatal(err)
		}
		if got := watchedPaths(t, w); len(got) != 0 {
			t.Errorf("still watched after Remove: %v", got)
		}
		if err := os.WriteFile(file, []byte("more"), 0o644); err != nil {
			t.Fatal(err)
		}
		if evs := drain(t, w, settle(w)); len(evs) != 0 {
			t.Errorf("events after Remove(root): %v", evs)
		}
	})
}

// Remove of a recursive root also ends a recursive root below it: a
// directory made later below the inner root, after only that directory
// was added again with Add, is not watched.
func TestIssue523RemoveNestedRoot(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		root := t.TempDir()
		sub := filepath.Join(root, "sub")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		w := newW(t, o)
		for _, p := range []string{root, sub} {
			if err := w.AddRecursive(p); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Remove(root); err != nil {
			t.Fatal(err)
		}
		if err := w.Add(sub); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(sub, "new"), 0o755); err != nil {
			t.Fatal(err)
		}
		drain(t, w, settle(w))
		if got := watchedPaths(t, w); !slices.Equal(got, []string{sub}) {
			t.Errorf("watched: %v, want only %s", got, sub)
		}
	})
}

// A directory moved out of a recursive root is no longer watched; one
// moved in is.
func TestIssue523MoveOutAndIn(t *testing.T) {
	eachBackend(t, func(t *testing.T, o *Options) {
		top := t.TempDir()
		root, outside := filepath.Join(top, "root"), filepath.Join(top, "outside")
		for _, d := range []string{filepath.Join(root, "a", "x"), outside} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		w := newW(t, o)
		if err := w.AddRecursive(root); err != nil {
			t.Fatal(err)
		}
		mustRename(t, filepath.Join(root, "a"), filepath.Join(outside, "a"))
		drain(t, w, settle(w))
		if got := watchedPaths(t, w); !slices.Equal(got, []string{root}) {
			t.Errorf("watched after the move out: %v, want only %s", got, root)
		}
		for _, f := range []string{"a/f", "a/x/f"} {
			if err := os.WriteFile(filepath.Join(outside, filepath.FromSlash(f)), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if evs := drain(t, w, settle(w)); len(evs) != 0 {
			t.Errorf("events from outside the root: %v", evs)
		}

		back := filepath.Join(root, "back")
		mustRename(t, filepath.Join(outside, "a"), back)
		drain(t, w, settle(w))
		want := []string{root, back, filepath.Join(back, "x")}
		if got := watchedPaths(t, w); !slices.Equal(got, want) {
			t.Errorf("watched after the move in:\n got %v\nwant %v", got, want)
		}
		writeAndCount(t, w, filepath.Join(back, "x", "g"), filepath.Join(root, "a"))
	})
}

func TestBelow(t *testing.T) {
	sep := string(filepath.Separator)
	for _, c := range []struct {
		p, dir string
		want   bool
	}{
		{"a" + sep + "b", "a", true},
		{"a", "a", false},
		{"ab", "a", false},
		{"a" + sep + "b" + sep + "c", "a", true},
		{sep + "x", sep, true},
		{sep, sep, false},
		{"a", "a" + sep + "b", false},
	} {
		if got := below(c.p, c.dir); got != c.want {
			t.Errorf("below(%q, %q) = %v", c.p, c.dir, got)
		}
	}
}
