//go:build unix || windows

package fswatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestStatEntryReusesID checks the rule Windows scans use (reuseIDs): an
// entry keeps the identity seen last time when nothing about it changed,
// and reads it again from the file otherwise.
func TestStatEntryReusesID(t *testing.T) {
	defer func(v bool) { reuseIDs = v }(reuseIDs)
	reuseIDs = true
	dir := t.TempDir()
	p := filepath.Join(dir, "f")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	real := idOf(p, info)
	if !real.valid() {
		t.Fatal("no identity for a real file")
	}
	stale := fileID{1, 12345}
	same := entry{size: info.Size(), mtime: info.ModTime().UnixNano(), mode: info.Mode(), id: stale}
	if got := statEntry(p, info, same, true).id; got != stale {
		t.Errorf("unchanged entry: identity read again (%v), want the previous one", got)
	}
	changed := same
	changed.mtime++
	if got := statEntry(p, info, changed, true).id; got != real {
		t.Errorf("changed entry: identity %v, want %v", got, real)
	}
	if got := statEntry(p, info, entry{}, false).id; got != real {
		t.Errorf("new entry: identity %v, want %v", got, real)
	}
}

// TestPollRenameReusingIDs runs the poll backend the way it runs on Windows
// (identities reused between scans) and checks that a rename is still
// reported as a rename, and that a file renamed over another still shows.
func TestPollRenameReusingIDs(t *testing.T) {
	defer func(v bool) { reuseIDs = v }(reuseIDs)
	reuseIDs = true
	dir := t.TempDir()
	a, b, c := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "c")
	os.WriteFile(a, []byte("a"), 0o644)
	os.WriteFile(c, []byte("cc"), 0o644)
	w := newW(t, &Options{PollInterval: 15 * time.Millisecond})
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // a few scans with nothing changed
	if err := os.Rename(a, b); err != nil {
		t.Fatal(err)
	}
	evs := waitFor(t, w, func(e Event) bool { return e.Name == b && e.Op.Has(Create) })
	if last := evs[len(evs)-1]; last.From != a {
		t.Errorf("rename a to b: %v", evs)
	}
	drain(t, w, 100*time.Millisecond)
	if err := os.Rename(b, c); err != nil {
		t.Fatal(err)
	}
	evs = waitFor(t, w, func(e Event) bool { return e.Name == c && e.Op.Has(Create) })
	if last := evs[len(evs)-1]; last.From != b {
		t.Errorf("rename b over c: %v", evs)
	}
}
