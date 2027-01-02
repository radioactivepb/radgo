package fswatch

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// exchange gives two files each other's name in one step.
func exchange(t *testing.T, a, b string) {
	t.Helper()
	nr, ok := map[string]uintptr{"386": 353, "amd64": 316, "arm64": 276}[runtime.GOARCH]
	if !ok {
		t.Skip("renameat2's number isn't known here")
	}
	pa, err := syscall.BytePtrFromString(a)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := syscall.BytePtrFromString(b)
	if err != nil {
		t.Fatal(err)
	}
	here := -100 // AT_FDCWD
	const renameExchange = 2
	if _, _, e := syscall.Syscall6(nr, uintptr(here), uintptr(unsafe.Pointer(pa)), uintptr(here), uintptr(unsafe.Pointer(pb)), renameExchange, 0); e == syscall.EINVAL || e == syscall.ENOSYS {
		t.Skip("this file system can't exchange files")
	} else if e != 0 {
		t.Fatal(e)
	}
}

// TestExchange: after two files were exchanged both are still there.
func TestExchange(t *testing.T) {
	dir := t.TempDir()
	p := func(n string) string { return filepath.Join(dir, n) }
	for _, n := range []string{"a", "b"} {
		if err := os.WriteFile(p(n), []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Without Debounce.
	w := newW(t, nil)
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	exchange(t, p("a"), p("b"))
	there := map[string]bool{}
	for _, ev := range drain(t, w, 500*time.Millisecond) {
		there[ev.Name] = ev.Op&Create != 0
	}
	if want := map[string]bool{p("a"): true, p("b"): true}; !reflect.DeepEqual(there, want) {
		t.Errorf("there are %v, want %v", there, want)
	}

	w = newW(t, &Options{Debounce: 100 * time.Millisecond})
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	exchange(t, p("a"), p("b"))
	got := drain(t, w, 500*time.Millisecond)
	for _, want := range []Event{{Name: p("a"), Op: Rename}, {Name: p("b"), Op: Rename},
		{Name: p("a"), Op: Create, From: p("b")}, {Name: p("b"), Op: Create, From: p("a")}} {
		if len(got) != 4 || !slices.Contains(got, want) {
			t.Fatalf("got %v, want %v in it", got, want)
		}
	}
	// What is known of the names is still right: this replaces a file.
	if err := os.WriteFile(p("new"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	mustRename(t, p("new"), p("b"))
	if got, want := drain(t, w, 500*time.Millisecond), []Event{{Name: p("b"), Op: Write}}; !reflect.DeepEqual(got, want) {
		t.Errorf("a save: got %v, want %v", got, want)
	}
	// A file that goes over another one and back again is no exchange.
	mustRename(t, p("a"), p("b"))
	mustRename(t, p("b"), p("a"))
	got = drain(t, w, 500*time.Millisecond)
	slices.SortFunc(got, func(a, b Event) int { return len(a.Op.String()) - len(b.Op.String()) })
	if want := []Event{{Name: p("a"), Op: Write}, {Name: p("b"), Op: Rename}}; !reflect.DeepEqual(got, want) {
		t.Errorf("there and back: got %v, want %v", got, want)
	}
}

// TestExchangeDirs: folders that were exchanged are watched on under the
// names that they have now.
func TestExchangeDirs(t *testing.T) {
	for _, debounce := range []time.Duration{0, 100 * time.Millisecond} {
		dir := t.TempDir()
		p := func(n string) string { return filepath.Join(dir, filepath.FromSlash(n)) }
		for _, n := range []string{"a/sub", "b/sub"} {
			if err := os.MkdirAll(p(n), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		w := newW(t, &Options{Debounce: debounce})
		if err := w.AddRecursive(dir); err != nil {
			t.Fatal(err)
		}
		exchange(t, p("a"), p("b"))
		drain(t, w, 500*time.Millisecond)
		for _, n := range []string{"a/x", "b/x", "a/sub/x", "b/sub/x"} {
			if err := os.WriteFile(p(n), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			got := drain(t, w, 500*time.Millisecond)
			if len(got) != 1 || got[0] != (Event{Name: p(n), Op: Create}) {
				t.Errorf("debounce %v, a new file %s: got %v", debounce, n, got)
			}
		}
	}
}
