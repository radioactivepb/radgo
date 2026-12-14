package fileop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Regression tests for the review of radlib PR 133.

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
}

// Probe 1a: the destination folder is a link to the source's folder.
func TestReplaceSameFileThroughLinkedFolder(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a/x.txt"), "precious")
	symlinkOrSkip(t, filepath.Join(d, "a"), filepath.Join(d, "b"))
	if err := Copy(bg, []string{filepath.Join(d, "a/x.txt")}, filepath.Join(d, "b"), answer(Replace, true)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(d, "a/x.txt")); got != "precious" {
		t.Fatalf("source became %q", got)
	}
	if got := read(t, filepath.Join(d, "a/x (2).txt")); got != "precious" {
		t.Fatalf("duplicate = %q", got)
	}
	if err := Move(bg, []string{filepath.Join(d, "a/x.txt")}, filepath.Join(d, "b"), answer(Replace, true)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(d, "a/x.txt")); got != "precious" {
		t.Fatalf("move onto itself: source became %q", got)
	}
}

// Probe 1b: the destination is a hard link to the source.
func TestReplaceSameFileThroughHardLink(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a/x.txt"), "precious")
	os.Mkdir(filepath.Join(d, "b"), 0o755)
	if err := os.Link(filepath.Join(d, "a/x.txt"), filepath.Join(d, "b/x.txt")); err != nil {
		t.Skip("hard links unavailable:", err)
	}
	if err := Copy(bg, []string{filepath.Join(d, "a/x.txt")}, filepath.Join(d, "b"), answer(Replace, true)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(d, "a/x.txt")); got != "precious" {
		t.Fatalf("source became %q", got)
	}
}

// Probe 2: a folder copied into its own subfolder through a link.
func TestIntoItselfThroughLink(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a/sub/x"), "x")
	symlinkOrSkip(t, filepath.Join(d, "a/sub"), filepath.Join(d, "alias"))
	for _, f := range []func(context.Context, []string, string, *Options) error{Copy, Move} {
		if err := f(bg, []string{filepath.Join(d, "a")}, filepath.Join(d, "alias"), nil); !errors.Is(err, ErrIntoItself) {
			t.Fatalf("err=%v", err)
		}
	}
	if exists(filepath.Join(d, "a/sub/a")) {
		t.Fatal("copied into itself")
	}
	// A link to the source given as the source is a link, which Copy
	// skips (re-review nit 1): no error, nothing copied, no recursion.
	symlinkOrSkip(t, filepath.Join(d, "a"), filepath.Join(d, "alink"))
	if err := Copy(bg, []string{filepath.Join(d, "alink")}, filepath.Join(d, "a/sub"), nil); err != nil {
		t.Fatalf("linked source: err=%v", err)
	}
	if exists(filepath.Join(d, "a/sub/alink")) {
		t.Fatal("linked source copied")
	}
}

func crossDeviceRename(t *testing.T) {
	rename = func(o, n string) error { return &os.LinkError{Op: "rename", Old: o, New: n, Err: syscall.EXDEV} }
	t.Cleanup(func() { rename = os.Rename })
}

// Probe 3: a cross-device Move keeps symbolic links.
func TestCrossDeviceMoveKeepsLinks(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/tree/f"), "f")
	write(t, filepath.Join(d, "elsewhere/g"), "g")
	symlinkOrSkip(t, filepath.Join(d, "elsewhere"), filepath.Join(d, "src/tree/dirlink"))
	symlinkOrSkip(t, "f", filepath.Join(d, "src/tree/filelink"))
	symlinkOrSkip(t, "missing", filepath.Join(d, "src/tree/dangling"))
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	crossDeviceRename(t)
	if err := Move(bg, []string{filepath.Join(d, "src/tree")}, filepath.Join(d, "dst"), nil); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"dirlink": filepath.Join(d, "elsewhere"), "filelink": "f", "dangling": "missing"} {
		got, err := os.Readlink(filepath.Join(d, "dst/tree", name))
		if err != nil || got != want {
			t.Errorf("%s -> %q, %v; want %q", name, got, err, want)
		}
	}
	if read(t, filepath.Join(d, "dst/tree/f")) != "f" || exists(filepath.Join(d, "src/tree")) {
		t.Fatal("move incomplete")
	}
	if read(t, filepath.Join(d, "elsewhere/g")) != "g" {
		t.Fatal("link target touched")
	}
}

// Low: a cancelled Replace keeps the old file and leaves no temp file.
func TestCancelledReplaceKeepsOldFile(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/big"), strings.Repeat("n", 3<<20))
	write(t, filepath.Join(d, "dst/big"), "old")
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	opt := answer(Replace, false)
	opt.OnProgress = func(p Progress) {
		if p.BytesDone >= 1<<20 {
			cancel()
		}
	}
	if err := Copy(ctx, []string{filepath.Join(d, "src/big")}, filepath.Join(d, "dst"), opt); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if got := read(t, filepath.Join(d, "dst/big")); got != "old" {
		t.Fatalf("old file lost: %d bytes", len(got))
	}
	ents, _ := os.ReadDir(filepath.Join(d, "dst"))
	if len(ents) != 1 {
		t.Fatalf("left behind: %v", ents)
	}
}
