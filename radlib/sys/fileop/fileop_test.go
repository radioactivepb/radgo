package fileop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func write(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func answer(r Resolution, all bool) *Options {
	return &Options{OnConflict: func(string, bool) (Resolution, bool) { return r, all }}
}

var bg = context.Background()

func TestCopyFileAndTree(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/a.txt"), "aaa")
	write(t, filepath.Join(d, "src/dir/b.txt"), "bbbb")
	write(t, filepath.Join(d, "src/dir/deep/c.txt"), "c")
	os.MkdirAll(filepath.Join(d, "dst"), 0o755)

	var last Progress
	err := Copy(bg, []string{filepath.Join(d, "src/a.txt"), filepath.Join(d, "src/dir")}, filepath.Join(d, "dst"),
		&Options{OnProgress: func(p Progress) { last = p }, BufferSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "dst/a.txt")) != "aaa" || read(t, filepath.Join(d, "dst/dir/b.txt")) != "bbbb" ||
		read(t, filepath.Join(d, "dst/dir/deep/c.txt")) != "c" {
		t.Fatal("content mismatch")
	}
	if last.FilesDone != 3 || last.FilesTotal != 3 || last.BytesDone != 8 || last.BytesTotal != 8 {
		t.Fatalf("progress = %+v", last)
	}
	if !exists(filepath.Join(d, "src/a.txt")) {
		t.Fatal("copy removed source")
	}
}

func TestCopyKeepsModeAndTime(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "src/run.sh")
	write(t, p, "#!/bin/sh")
	os.Chmod(p, 0o750)
	mt := mustStat(t, p).ModTime().Add(-48 * 3600e9)
	os.Chtimes(p, mt, mt)
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	if err := Copy(bg, []string{p}, filepath.Join(d, "dst"), nil); err != nil {
		t.Fatal(err)
	}
	got := mustStat(t, filepath.Join(d, "dst/run.sh"))
	if !got.ModTime().Equal(mt) {
		t.Errorf("mtime %v, want %v", got.ModTime(), mt)
	}
	if runtime.GOOS != "windows" && got.Mode().Perm()&0o100 == 0 { // Windows has no execute bits
		t.Errorf("mode %v lost the executable bit", got.Mode())
	}
}

func mustStat(t *testing.T, p string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}

// statHandle is os.Stat through an open handle. On Windows os.Stat only
// keeps the path and os.SameFile reads the file's identity from it when
// first asked, so after the file is renamed away the identity of an
// os.Stat result is lost and SameFile reports false; File.Stat reads the
// identity at once. Elsewhere the two are the same.
func statHandle(t *testing.T, p string) os.FileInfo {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	return fi
}

func TestCopyIntoSameFolderMakesDuplicate(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "report.pdf"), "x")
	for i := 0; i < 2; i++ {
		if err := Copy(bg, []string{filepath.Join(d, "report.pdf")}, d, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"report.pdf", "report (2).pdf", "report (3).pdf"} {
		if !exists(filepath.Join(d, n)) {
			t.Fatalf("missing %s", n)
		}
	}
}

func TestUniqueName(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a (2).txt"), "")
	write(t, filepath.Join(d, ".bashrc"), "")
	write(t, filepath.Join(d, "x (0).txt"), "")
	write(t, filepath.Join(d, "y (n).txt"), "")
	os.Mkdir(filepath.Join(d, "My.Folder"), 0o755)
	cases := map[string]string{
		"a (2).txt": "a (3).txt",
		".bashrc":   ".bashrc (2)",
		"My.Folder": "My.Folder (2)",
		"x (0).txt": "x (0) (2).txt",
		"y (n).txt": "y (n) (2).txt",
		"new.txt":   "new (2).txt",
	}
	for in, want := range cases {
		if got := filepath.Base(UniqueName(filepath.Join(d, in))); got != want {
			t.Errorf("UniqueName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConflictResolutions(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/x.txt"), "new")
	write(t, filepath.Join(d, "src/y.txt"), "new")
	write(t, filepath.Join(d, "dst/x.txt"), "old")
	write(t, filepath.Join(d, "dst/y.txt"), "old")
	srcs := []string{filepath.Join(d, "src/x.txt"), filepath.Join(d, "src/y.txt")}
	dst := filepath.Join(d, "dst")

	// Skip both via apply-to-all: asked exactly once.
	asked := 0
	err := Copy(bg, srcs, dst, &Options{OnConflict: func(string, bool) (Resolution, bool) { asked++; return Skip, true }})
	if err != nil {
		t.Fatal(err)
	}
	if asked != 1 || read(t, filepath.Join(d, "dst/x.txt")) != "old" {
		t.Fatalf("skip: asked=%d", asked)
	}

	if err := Copy(bg, srcs[:1], dst, answer(Replace, false)); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "dst/x.txt")) != "new" {
		t.Fatal("replace failed")
	}

	if err := Copy(bg, srcs[1:], dst, answer(KeepBoth, false)); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "dst/y.txt")) != "old" || read(t, filepath.Join(d, "dst/y (2).txt")) != "new" {
		t.Fatal("keep both failed")
	}

	if err := Copy(bg, srcs, dst, answer(Cancel, false)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: err=%v", err)
	}
	if err := Copy(bg, srcs, dst, answer(Resolution(99), false)); !errors.Is(err, context.Canceled) {
		t.Fatalf("unknown resolution: err=%v", err)
	}
}

func TestReplaceTypeChange(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/thing"), "file")
	write(t, filepath.Join(d, "dst/thing/inner"), "folder")
	if err := Copy(bg, []string{filepath.Join(d, "src/thing")}, filepath.Join(d, "dst"), answer(Replace, false)); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "dst/thing")) != "file" {
		t.Fatal("file did not replace folder")
	}
}

func TestReplaceDoesNotWriteThroughLink(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/f"), "new")
	write(t, filepath.Join(d, "victim"), "keep")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	if err := os.Symlink(filepath.Join(d, "victim"), filepath.Join(d, "dst/f")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := Copy(bg, []string{filepath.Join(d, "src/f")}, filepath.Join(d, "dst"), answer(Replace, false)); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "victim")) != "keep" || read(t, filepath.Join(d, "dst/f")) != "new" {
		t.Fatal("replace wrote through a symbolic link")
	}
}

func TestFolderLinksNotFollowed(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/a"), "a")
	if err := os.Symlink(filepath.Join(d, "src"), filepath.Join(d, "src/loop")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	if err := Copy(bg, []string{filepath.Join(d, "src")}, filepath.Join(d, "dst"), nil); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(d, "dst/src/loop")) || read(t, filepath.Join(d, "dst/src/a")) != "a" {
		t.Fatal("folder link handling wrong")
	}
}

func TestMergeFolders(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/Photos/new.jpg"), "n")
	write(t, filepath.Join(d, "src/Photos/same.jpg"), "updated")
	write(t, filepath.Join(d, "dst/Photos/old.jpg"), "o")
	write(t, filepath.Join(d, "dst/Photos/same.jpg"), "stale")
	err := Move(bg, []string{filepath.Join(d, "src/Photos")}, filepath.Join(d, "dst"), &Options{
		OnConflict: func(_ string, isDir bool) (Resolution, bool) {
			if !isDir {
				t.Fatal("asked about a file inside a merge")
			}
			return Replace, false
		}})
	if err != nil {
		t.Fatal(err)
	}
	for n, want := range map[string]string{"new.jpg": "n", "old.jpg": "o", "same.jpg": "updated"} {
		if got := read(t, filepath.Join(d, "dst/Photos", n)); got != want {
			t.Errorf("%s = %q", n, got)
		}
	}
	if exists(filepath.Join(d, "src/Photos")) {
		t.Fatal("move left source behind")
	}
}

func TestMoveRenameAndCrossDevice(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a/f.txt"), "1")
	write(t, filepath.Join(d, "a/sub/g.txt"), "2")
	os.MkdirAll(filepath.Join(d, "b"), 0o755)

	if err := Move(bg, []string{filepath.Join(d, "a/f.txt")}, filepath.Join(d, "b"), nil); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(d, "b/f.txt")) || exists(filepath.Join(d, "a/f.txt")) {
		t.Fatal("rename move failed")
	}

	// Simulated cross-device rename: copy then delete.
	rename = func(o, n string) error { return &os.LinkError{Op: "rename", Old: o, New: n, Err: syscall.EXDEV} }
	defer func() { rename = os.Rename }()
	if err := Move(bg, []string{filepath.Join(d, "a/sub")}, filepath.Join(d, "b"), nil); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "b/sub/g.txt")) != "2" || exists(filepath.Join(d, "a/sub")) {
		t.Fatal("cross-device move failed")
	}

	// Moving into its current folder is a no-op.
	if err := Move(bg, []string{filepath.Join(d, "b/f.txt")}, filepath.Join(d, "b"), nil); err != nil || !exists(filepath.Join(d, "b/f.txt")) {
		t.Fatalf("same-folder move: %v", err)
	}
}

func TestIntoItself(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "dir/sub/x"), "")
	for _, dest := range []string{"dir", "dir/sub"} {
		for _, f := range []func(context.Context, []string, string, *Options) error{Copy, Move} {
			if err := f(bg, []string{filepath.Join(d, "dir")}, filepath.Join(d, dest), nil); !errors.Is(err, ErrIntoItself) {
				t.Fatalf("dest %s: err=%v", dest, err)
			}
		}
	}
	// A sibling whose name merely starts with the same prefix is fine.
	os.Mkdir(filepath.Join(d, "dir2"), 0o755)
	if err := Copy(bg, []string{filepath.Join(d, "dir")}, filepath.Join(d, "dir2"), nil); err != nil {
		t.Fatal(err)
	}
}

func TestCancelRemovesPartialFile(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "big"), strings.Repeat("z", 5<<20))
	os.Mkdir(filepath.Join(d, "out"), 0o755)
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	err := Copy(ctx, []string{filepath.Join(d, "big")}, filepath.Join(d, "out"), &Options{
		OnProgress: func(p Progress) {
			if p.BytesDone >= 2<<20 {
				cancel()
			}
		}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if exists(filepath.Join(d, "out/big")) {
		t.Fatal("partial file left behind")
	}
}

func TestMissingSource(t *testing.T) {
	d := t.TempDir()
	err := Copy(bg, []string{filepath.Join(d, "nope")}, d, nil)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err=%v", err)
	}
}

func TestRemove(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a"), "")
	write(t, filepath.Join(d, "dir/b"), "")
	var seen []Progress
	err := Remove(bg, []string{filepath.Join(d, "a"), filepath.Join(d, "dir"), filepath.Join(d, "missing")},
		&Options{OnProgress: func(p Progress) { seen = append(seen, p) }})
	if err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(d, "a")) || exists(filepath.Join(d, "dir")) || len(seen) != 4 {
		t.Fatalf("remove failed, progress=%+v", seen)
	}
	if last := seen[3]; last.FilesDone != 3 || last.FilesTotal != 3 {
		t.Fatalf("last progress %+v", last)
	}
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if err := Remove(ctx, []string{d}, nil); !errors.Is(err, context.Canceled) || !exists(d) {
		t.Fatalf("cancelled remove: %v", err)
	}
}
