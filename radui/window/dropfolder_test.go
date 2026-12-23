package window

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestDropFolder(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir()) // TMPDIR for Unix, TMP for Windows
	t.Setenv("TMP", os.Getenv("TMPDIR"))
	var d dropFolder
	d.remove() // nothing made yet
	a, err := d.next()
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.next()
	if err != nil || a == b || filepath.Dir(a) != d.root || filepath.Dir(b) != d.root {
		t.Fatalf("folders %q and %q in %q: %v", a, b, d.root, err)
	}
	if err := os.WriteFile(filepath.Join(a, "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	root := d.root
	d.remove()
	if _, err := os.Stat(root); !os.IsNotExist(err) || d.root != "" {
		t.Errorf("left %q: %v", root, err)
	}
}

// TestSweepDrops: what ended processes left goes, and nothing else.
func TestSweepDrops(t *testing.T) {
	tmp := t.TempDir()
	gone := []string{"radui-drop-41-123", "radui-drop-42-9"}
	kept := []string{"radui-drop-7-55", "radui-drop-123", "radui-drop--5", "radui-drop-x-1", "radui-drop--41-1", "radui-drop-+41-1", "radui-drop-0-1", "radui-drop-4294967337-1", "radui-drag-41-1", "other"}
	for _, n := range slices.Concat(gone, kept) {
		if err := os.MkdirAll(filepath.Join(tmp, n, "1", "sub"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, n, "1", "a.txt"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	file := "radui-drop-41-file"
	if err := os.WriteFile(filepath.Join(tmp, file), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sweepDrops(tmp, func(pid int) bool { return pid == 7 })
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	want := append(kept, file)
	slices.Sort(want)
	if !slices.Equal(left, want) {
		t.Errorf("left %q, want %q", left, want)
	}
}

// TestDropFolderSweeps: the first folder an App makes starts the sweep, and
// its own name says that this process is alive.
func TestDropFolderSweeps(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TMP", os.Getenv("TMPDIR"))
	left := filepath.Join(os.TempDir(), "radui-drop-41-1")
	if err := os.Mkdir(left, 0o700); err != nil {
		t.Fatal(err)
	}
	asked := make(chan int, 10)
	d := dropFolder{alive: func(pid int) bool { asked <- pid; return pid == os.Getpid() }}
	for range 2 {
		if _, err := d.next(); err != nil {
			t.Fatal(err)
		}
	}
	defer d.remove()
	pids := []int{<-asked, <-asked}
	slices.Sort(pids)
	want := []int{41, os.Getpid()}
	slices.Sort(want)
	if !slices.Equal(pids, want) {
		t.Errorf("asked about %d, want %d", pids, want)
	}
	for limit := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(left); os.IsNotExist(err) {
			break
		}
		if time.Now().After(limit) {
			t.Fatal("the folder of the ended process stays")
		}
	}
	if _, err := os.Stat(d.root); err != nil {
		t.Errorf("our own: %v", err)
	}
}
