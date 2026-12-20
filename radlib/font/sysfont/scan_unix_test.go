//go:build linux || darwin

package sysfont

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// scanWithin runs Scan with a deadline: a FIFO or a link loop must not
// hang it.
func scanWithin(t *testing.T, dirs ...string) []Font {
	t.Helper()
	done := make(chan []Font, 1)
	go func() { done <- Scan(dirs...) }()
	select {
	case fonts := <-done:
		return fonts
	case <-time.After(testutil.Scale(20 * time.Second)):
		t.Fatal("Scan hangs")
		return nil
	}
}

// Font directories are full of links: distributions link whole
// directories into /usr/share/fonts, NixOS's font directory is a link into
// the store, and users link ~/.fonts. Scan follows them as fontconfig
// does, and survives loops, FIFOs and dangling links.
func TestScanLinks(t *testing.T) {
	font, err := os.ReadFile("../sfnt/testdata/dejavu-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.ReadFile("../sfnt/testdata/inter-subset.otf")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	root := filepath.Join(tmp, "root")
	store := filepath.Join(tmp, "store") // outside root
	for _, d := range []string{root, store, filepath.Join(root, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(root, "sub", "a.ttf"), font, 0o644))
	must(os.WriteFile(filepath.Join(store, "b.otf"), other, 0o644))
	must(os.Symlink(store, filepath.Join(root, "linked")))                 // directory link
	must(os.Symlink(root, filepath.Join(root, "sub", "loop")))             // loop back up
	must(os.Symlink(filepath.Join(tmp, "gone"), filepath.Join(root, "x"))) // dangling
	must(syscall.Mkfifo(filepath.Join(root, "fifo.ttf"), 0o644))
	must(os.Symlink(filepath.Join(root, "fifo.ttf"), filepath.Join(root, "fifolink.otf")))

	fonts := scanWithin(t, root)
	if fams := Families(fonts); !slices.Equal(fams, []string{"DejaVu Sans", "Inter"}) || len(fonts) != 2 {
		for _, f := range fonts {
			t.Log(f.Path)
		}
		t.Errorf("found %q in %d fonts, want DejaVu Sans and Inter once each", fams, len(fonts))
	}

	// The directory given may itself be a link.
	link := filepath.Join(tmp, "rootlink")
	must(os.Symlink(root, link))
	if fonts := scanWithin(t, link); len(fonts) != 2 {
		t.Errorf("through a linked root: %d fonts, want 2", len(fonts))
	}
}

// A FIFO can replace a font between the walk's check of its mode and the
// open. Opening it must not wait for a writer.
func TestReadFileFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "swapped.ttf")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan []Font, 1)
	go func() { done <- readFile(fifo) }()
	select {
	case fonts := <-done:
		if len(fonts) != 0 {
			t.Errorf("read %d fonts from a FIFO", len(fonts))
		}
	case <-time.After(testutil.Scale(5 * time.Second)):
		// Unblock the open so the test binary can exit.
		if w, err := os.OpenFile(fifo, os.O_WRONLY, 0); err == nil {
			w.Close()
		}
		t.Fatal("readFile blocks on a FIFO")
	}
}
