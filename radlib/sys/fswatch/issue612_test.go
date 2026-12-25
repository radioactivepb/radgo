package fswatch

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestRenamedBeforeIdentityRead (#612): where the identity of an entry is
// read by its name (Windows), a rename can come between the listing and
// that read. It is still reported as a rename, not as a removal. The hook
// puts the rename there on every system.
func TestRenamedBeforeIdentityRead(t *testing.T) {
	defer func(v bool) { reuseIDs = v }(reuseIDs)
	reuseIDs = true
	defer func(f func(string, fs.FileInfo) (fileID, bool)) { entryID = f }(entryID)

	for _, tc := range []struct {
		name  string
		isDir bool
	}{{"file", false}, {"directory", true}} {
		t.Run(tc.name, func(t *testing.T) {
			entryID = readID
			root := t.TempDir()
			a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
			var err error
			if tc.isDir {
				err = os.Mkdir(a, 0o755)
			} else {
				err = os.WriteFile(a, []byte("a"), 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
			w := newW(t, &Options{PollInterval: time.Hour})
			if err := w.Add(root); err != nil {
				t.Fatal(err)
			}
			// A changed entry has its identity read again.
			old := time.Now().Add(-time.Hour)
			if err := os.Chtimes(a, old, old); err != nil {
				t.Fatal(err)
			}
			renamed := false
			entryID = func(p string, _ fs.FileInfo) (fileID, bool) {
				if p == a && !renamed {
					renamed = true
					mustRename(t, a, b)
				}
				info, err := os.Lstat(p) // by name, as Windows does
				if err != nil {
					return fileID{}, true
				}
				return idOf(p, info), false
			}
			s := w.be.(*poller).scanner
			evs := s.rescan(root)
			evs = append(evs, s.rescan(root)...)
			drain(t, w, 50*time.Millisecond)
			if !renamed {
				t.Fatal("the identity was not read again")
			}
			want := []Event{
				{Name: a, Op: Rename, IsDir: tc.isDir},
				{Name: b, Op: Create, IsDir: tc.isDir, From: a},
			}
			if !slices.Equal(evs, want) {
				t.Errorf("events %v, want %v", evs, want)
			}
		})
	}

	// A name that stays unreadable while its directory lists it (Windows
	// cannot open one that ends in a dot by the plain path) keeps the
	// identity it had, and its changes are still reported.
	t.Run("never readable", func(t *testing.T) {
		entryID = readID
		root := t.TempDir()
		a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
		if err := os.WriteFile(a, []byte("a"), 0o644); err != nil {
			t.Fatal(err)
		}
		w := newW(t, &Options{PollInterval: time.Hour})
		if err := w.Add(root); err != nil {
			t.Fatal(err)
		}
		s := w.be.(*poller).scanner
		before := s.roots[root].snap["a"]
		entryID = func(string, fs.FileInfo) (fileID, bool) { return fileID{}, true }

		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(a, old, old); err != nil {
			t.Fatal(err)
		}
		if evs, want := s.rescan(root), []Event{{Name: a, Op: Write}}; !slices.Equal(evs, want) {
			t.Errorf("changed file: events %v, want %v", evs, want)
		}
		if got := s.roots[root].snap["a"].id; got != before.id {
			t.Errorf("identity %v, want %v as before", got, before.id)
		}

		// One that was never readable is reported all the same.
		if err := os.WriteFile(b, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if evs, want := s.rescan(root), []Event{{Name: b, Op: Create}}; !slices.Equal(evs, want) {
			t.Errorf("new file: events %v, want %v", evs, want)
		}
		drain(t, w, 50*time.Millisecond)
	})
}

// TestRenamedWhileListed (#612): a directory renamed while it is being
// listed gives a listing of where it went, without what has left it since.
// Nothing is reported removed from the old name: the parent's rescan
// reports the rename.
func TestRenamedWhileListed(t *testing.T) {
	defer func(f func(string) ([]os.DirEntry, error)) { scanDir = f }(scanDir)
	root := t.TempDir()
	a, b, other := filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "other")
	for _, d := range []string{filepath.Join(a, "x", "y"), other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w := newW(t, &Options{PollInterval: time.Hour})
	if err := w.AddRecursive(root); err != nil {
		t.Fatal(err)
	}
	s := w.be.(*poller).scanner
	s.moved = func(string) bool { return true }
	s.left = func(dirs []string) {
		for _, d := range dirs {
			s.dropTree(d)
		}
	}
	renamed := false
	scanDir = func(p string) ([]os.DirEntry, error) {
		if p != a || renamed {
			return listDir(p)
		}
		renamed = true
		mustRename(t, a, b)
		mustRename(t, filepath.Join(b, "x"), filepath.Join(other, "x"))
		return listDir(b) // as the handle opened on a lists it
	}
	for _, d := range []string{a, root, other} {
		s.rescan(d)
	}
	if !renamed {
		t.Fatal("a was not listed")
	}
	var seen bool
	for _, ev := range drain(t, w, 50*time.Millisecond) {
		if ev.Op.Has(Remove) {
			t.Errorf("a moved directory reported removed: %v", ev)
		}
		seen = seen || (ev.Name == b && ev.From == a)
	}
	if !seen {
		t.Error("the rename was not reported")
	}
	want := []string{root, b, other, filepath.Join(other, "x"), filepath.Join(other, "x", "y")}
	if got := watchedPaths(t, w); !slices.Equal(got, want) {
		t.Errorf("watched:\n got %v\nwant %v", got, want)
	}
}
