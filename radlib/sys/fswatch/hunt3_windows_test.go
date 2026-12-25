//go:build windows

package fswatch

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
)

func TestLongPath(t *testing.T) {
	long := `C:\` + strings.Repeat(`d\`, 150) + "f"
	for _, c := range []struct{ in, want string }{
		{`C:\short`, `C:\short`},
		{long, `\\?\` + long},
		{`\\?\` + long, `\\?\` + long},
		{`\\server\share\` + long[3:], `\\?\UNC\server\share\` + long[3:]},
		{`\\.\pipe\x`, `\\.\pipe\x`},
	} {
		if got := longPath(c.in); got != c.want {
			t.Errorf("longPath(%.40q...) = %.60q..., want %.60q...", c.in, got, c.want)
		}
	}
}

// deepDir makes a directory whose path is over 300 characters, more
// than MAX_PATH.
func deepDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for len(dir) < 300 {
		dir = filepath.Join(dir, strings.Repeat("n", 40))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// polledRoots returns how many roots the backend polls and how many
// directory handles it holds.
func polledRoots(w *Watcher) (polled, handles int) {
	b := w.be.(*rdcw)
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.polled), len(b.byDir)
}

// TestRDCWLongPath: a directory, a file and a tree below a path longer
// than MAX_PATH are watched with a handle each, not refused (A-1).
func TestRDCWLongPath(t *testing.T) {
	dir := deepDir(t)
	file := filepath.Join(dir, "conf")
	if err := os.WriteFile(file, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct {
		name      string
		recursive bool
		path      string
	}{{"dir", false, dir}, {"file", false, file}, {"tree", true, dir}} {
		// Another size each time: written again with the same one
		// within a tick of the clock, a file shows no change.
		content := []byte(strings.Repeat("b", i+2))
		t.Run(c.name, func(t *testing.T) {
			w := newW(t, nil)
			add := w.Add
			if c.recursive {
				add = w.AddRecursive
			}
			if err := add(c.path); err != nil {
				t.Fatalf("watch a %d-character path: %v", len(c.path), err)
			}
			if p, h := polledRoots(w); p != 0 || h != 1 {
				t.Errorf("%d roots polled, %d handles; want 0 and 1", p, h)
			}
			if err := os.WriteFile(file, content, 0o644); err != nil {
				t.Fatal(err)
			}
			waitFor(t, w, func(e Event) bool { return e.Name == file && e.Op.Has(Write) })
			if c.recursive {
				g := filepath.Join(dir, "sub", "g")
				os.WriteFile(g, nil, 0o644)
				waitFor(t, w, func(e Event) bool { return e.Name == g && e.Op.Has(Create) })
				os.Remove(g)
			}
		})
	}
}

// TestRDCWOpenFailurePolls: a root whose directory handle cannot be
// opened, for any reason, is polled rather than refused (A-1).
func TestRDCWOpenFailurePolls(t *testing.T) {
	dir := t.TempDir()
	openFault = func(string) error { return syscall.ERROR_ACCESS_DENIED }
	t.Cleanup(func() { openFault = nil })
	w := newW(t, nil)
	if err := w.Add(dir); err != nil {
		t.Fatalf("Add with the handle refused: %v", err)
	}
	if p, h := polledRoots(w); p != 1 || h != 0 {
		t.Errorf("%d roots polled, %d handles; want 1 and 0", p, h)
	}
	f := filepath.Join(dir, "f")
	os.WriteFile(f, nil, 0o644)
	waitFor(t, w, func(e Event) bool { return e.Name == f && e.Op.Has(Create) })
}

// TestRDCWReopens: a root polled because its handle failed to open gets
// one when opening works again, and changes in between are reported.
func TestRDCWReopens(t *testing.T) {
	dir := t.TempDir()
	var fail atomic.Bool
	fail.Store(true)
	openFault = func(string) error {
		if fail.Load() {
			return syscall.Errno(32) // ERROR_SHARING_VIOLATION
		}
		return nil
	}
	oldAfter := reopenAfter
	reopenAfter = 0
	t.Cleanup(func() { openFault, reopenAfter = nil, oldAfter })
	w := newW(t, nil)
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	if p, h := polledRoots(w); p != 1 || h != 0 {
		t.Fatalf("%d roots polled, %d handles; want 1 and 0", p, h)
	}
	fail.Store(false)
	f := filepath.Join(dir, "f")
	os.WriteFile(f, nil, 0o644)
	waitFor(t, w, func(e Event) bool { return e.Name == f && e.Op.Has(Create) })
	drain(t, w, settle(w)+fallbackPollInterval)
	if p, h := polledRoots(w); p != 0 || h != 1 {
		t.Errorf("after opening works again: %d roots polled, %d handles; want 0 and 1", p, h)
	}
	g := filepath.Join(dir, "g")
	os.WriteFile(g, nil, 0o644)
	waitFor(t, w, func(e Event) bool { return e.Name == g && e.Op.Has(Create) })
}

// TestRDCWRemovablePolls: a root on a removable drive holds no handle,
// so the drive can be ejected (A-3).
func TestRDCWRemovablePolls(t *testing.T) {
	dir := t.TempDir()
	old := onRemovable
	onRemovable = func(string) bool { return true }
	t.Cleanup(func() { onRemovable = old })
	w := newW(t, nil)
	if err := w.AddRecursive(dir); err != nil {
		t.Fatal(err)
	}
	if p, h := polledRoots(w); p != 1 || h != 0 {
		t.Errorf("%d roots polled, %d handles; want 1 and 0", p, h)
	}
	f := filepath.Join(dir, "f")
	os.WriteFile(f, nil, 0o644)
	waitFor(t, w, func(e Event) bool { return e.Name == f && e.Op.Has(Create) })
}

// TestRDCWAttributesNoWrite: setting the hidden attribute or clearing the
// archive bit, which Windows reports as a modification, is not a Write
// (A-2). A real write after it still is.
func TestRDCWAttributesNoWrite(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "f")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := newW(t, nil)
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	p, err := syscall.UTF16PtrFromString(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, attrs := range []uint32{syscall.FILE_ATTRIBUTE_HIDDEN, syscall.FILE_ATTRIBUTE_NORMAL} {
		if err := syscall.SetFileAttributes(p, attrs); err != nil {
			t.Fatal(err)
		}
		for _, ev := range drain(t, w, settle(w)) {
			if ev.Name == f && ev.Op.Has(Write) {
				t.Errorf("attributes %#x: %v", attrs, ev)
			}
		}
	}
	if err := os.WriteFile(f, []byte("yy"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, w, func(e Event) bool { return e.Name == f && e.Op.Has(Write) })
}

// TestListDirSharesDelete: a directory being listed can be renamed at the
// same time (os.ReadDir's handle would refuse it with a sharing
// violation; CI saw it as TestIssue564DeleteStillReported failing).
func TestListDirSharesDelete(t *testing.T) {
	top := t.TempDir()
	x, y := filepath.Join(top, "x"), filepath.Join(top, "y")
	if err := os.Mkdir(x, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		os.WriteFile(filepath.Join(x, strings.Repeat("f", i+1)), nil, 0o644)
	}
	var stop atomic.Bool
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				listDir(x)
				listDir(y)
			}
		}()
	}
	from, to := x, y
	for i := range 300 {
		if err := os.Rename(from, to); err != nil {
			t.Errorf("rename %d while listing: %v", i, err)
			break
		}
		from, to = to, from
	}
	stop.Store(true)
	wg.Wait()
}
