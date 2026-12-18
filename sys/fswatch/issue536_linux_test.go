package fswatch

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// The two halves of a rename can come in separate reads of the inotify
// descriptor; they are still paired (#536). Many renames make a split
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
			if want := name(creates - 1); e.From != want {
				t.Errorf("%v: From = %q, want %q", e, e.From, want)
			}
		}
		return e.Name == name(n) && e.Op.Has(Create)
	})
}
