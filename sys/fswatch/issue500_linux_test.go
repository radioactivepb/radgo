package fswatch

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func init() {
	watchedHooks = append(watchedHooks, func(be backend, p string) (bool, bool) {
		in, ok := be.(*inotify)
		if !ok {
			return false, false
		}
		in.mu.Lock()
		defer in.mu.Unlock()
		_, watched := in.path[p]
		return watched, true
	})
}

// The two halves of a rename can come in separate reads of the inotify
// descriptor; they are still paired (#500). Many renames make a split
// likely; before the fix some Creates came without From.
func TestRenamePairedAcrossReads(t *testing.T) {
	dir := t.TempDir()
	w := newW(t, nil)
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	const n = 300
	name := func(i int) string { return filepath.Join(dir, "f"+strconv.Itoa(i)) }
	if err := os.WriteFile(name(0), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, w, func(e Event) bool { return e.Name == name(0) && e.Op.Has(Create) })
	drain(t, w, 50*time.Millisecond)
	go func() {
		for i := 0; i < n; i++ {
			os.Rename(name(i), name(i+1))
		}
	}()
	var creates int
	waitFor(t, w, func(e Event) bool {
		if e.Op.Has(Create) {
			creates++
			if want := filepath.Join(dir, "f"+strconv.Itoa(creates-1)); e.From != want {
				t.Errorf("%v: From = %q, want %q", e, e.From, want)
			}
		}
		return e.Name == name(n) && e.Op.Has(Create)
	})
}
