package fileop

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Data-loss regression tests from the takeover of radlib PR 133. Every
// test works under t.TempDir() only.

// noLeftovers fails if a temporary or set-aside name is left under dir.
func noLeftovers(t *testing.T, dir string) {
	t.Helper()
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.Contains(d.Name(), ".fileop-") {
			t.Errorf("left behind: %s", p)
		}
		return nil
	})
}

func cancelAfter(bytes int64) (context.Context, context.CancelFunc, func(Progress)) {
	ctx, cancel := context.WithCancel(bg)
	return ctx, cancel, func(p Progress) {
		if p.BytesDone >= bytes {
			cancel()
		}
	}
}

// A cross-device Move cancelled part-way keeps every source file, even
// those whose copy had finished, and leaves no partial file.
func TestCrossDeviceMoveCancelledKeepsAllSources(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/tree/a"), strings.Repeat("a", 2<<20))
	write(t, filepath.Join(d, "src/tree/b"), strings.Repeat("b", 2<<20))
	write(t, filepath.Join(d, "src/tree/c"), strings.Repeat("c", 2<<20))
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	crossDeviceRename(t)
	ctx, cancel, prog := cancelAfter(3 << 20) // inside "b", after "a" is complete
	defer cancel()
	err := Move(ctx, []string{filepath.Join(d, "src/tree")}, filepath.Join(d, "dst"), &Options{OnProgress: prog})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	for _, n := range []string{"a", "b", "c"} {
		if got := read(t, filepath.Join(d, "src/tree", n)); len(got) != 2<<20 {
			t.Fatalf("source %s: %d bytes", n, len(got))
		}
	}
	if exists(filepath.Join(d, "dst/tree/b")) || exists(filepath.Join(d, "dst/tree/c")) {
		t.Fatal("unfinished file in destination")
	}
	noLeftovers(t, d)
}

// A source file changed after it was copied is not removed by a
// cross-device Move.
func TestCrossDeviceMoveKeepsChangedSource(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/tree/a"), "first")
	write(t, filepath.Join(d, "src/tree/b"), "second")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	crossDeviceRename(t)
	changed := false
	opt := &Options{OnProgress: func(p Progress) {
		if p.Name == "b" && !changed {
			changed = true
			// "a" is already copied; the user keeps writing to it.
			if err := os.WriteFile(filepath.Join(d, "src/tree/a"), []byte("first, edited"), 0o644); err != nil {
				t.Error(err)
			}
		}
	}}
	err := Move(bg, []string{filepath.Join(d, "src/tree")}, filepath.Join(d, "dst"), opt)
	if !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("err=%v", err)
	}
	if got := read(t, filepath.Join(d, "src/tree/a")); got != "first, edited" {
		t.Fatalf("edited source = %q", got)
	}
	if read(t, filepath.Join(d, "dst/tree/b")) != "second" {
		t.Fatal("copy missing")
	}
}

// The same for a source that another file has replaced, even one of the
// same size and time.
func TestCrossDeviceMoveKeepsReplacedSource(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "src/a")
	write(t, src, "first")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	crossDeviceRename(t)
	replaced := false
	real := syncFolder
	t.Cleanup(func() { syncFolder = real })
	syncFolder = func(dir string) error { // after the copy, before src goes
		if err := real(dir); err != nil || replaced {
			return err
		}
		replaced = true
		was := mustStat(t, src)
		if err := os.Rename(src, filepath.Join(d, "src/old")); err != nil {
			t.Error(err)
		}
		write(t, src, "other")
		if err := os.Chtimes(src, time.Time{}, was.ModTime()); err != nil {
			t.Error(err)
		}
		return nil
	}
	err := Move(bg, []string{src}, filepath.Join(d, "dst"), nil)
	if !replaced || !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("replaced=%v err=%v", replaced, err)
	}
	if got := read(t, src); got != "other" {
		t.Fatalf("new source = %q", got)
	}
	if got := read(t, filepath.Join(d, "dst/a")); got != "first" {
		t.Fatalf("copy = %q", got)
	}
}

// A file added to a source folder during a cross-device Move is kept
// with its folder instead of being deleted.
func TestCrossDeviceMoveKeepsFileAddedMeanwhile(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/tree/a"), "a")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	crossDeviceRename(t)
	opt := &Options{OnProgress: func(p Progress) {
		if p.Name == "a" && !exists(filepath.Join(d, "src/tree/late")) {
			os.WriteFile(filepath.Join(d, "src/tree/late"), []byte("late"), 0o644)
		}
	}}
	if err := Move(bg, []string{filepath.Join(d, "src/tree")}, filepath.Join(d, "dst"), opt); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "src/tree/late")) != "late" {
		t.Fatal("file added during the move was lost")
	}
	if read(t, filepath.Join(d, "dst/tree/a")) != "a" || exists(filepath.Join(d, "src/tree/a")) {
		t.Fatal("a not moved")
	}
}

// A file replacing a folder, cancelled part-way, puts the folder back.
func TestReplaceFolderWithFileCancelledRestoresFolder(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/thing"), strings.Repeat("n", 3<<20))
	write(t, filepath.Join(d, "dst/thing/inner"), "precious")
	ctx, cancel, prog := cancelAfter(1 << 20)
	defer cancel()
	opt := answer(Replace, false)
	opt.OnProgress = prog
	if err := Copy(ctx, []string{filepath.Join(d, "src/thing")}, filepath.Join(d, "dst"), opt); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if read(t, filepath.Join(d, "dst/thing/inner")) != "precious" {
		t.Fatal("replaced folder lost")
	}
	noLeftovers(t, d)
}

// A folder replacing a file, cancelled part-way, puts the file back and
// removes the partial folder; a completed one leaves nothing set aside.
func TestReplaceFileWithFolder(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/thing/a"), strings.Repeat("a", 2<<20))
	write(t, filepath.Join(d, "src/thing/b"), strings.Repeat("b", 2<<20))
	write(t, filepath.Join(d, "dst/thing"), "precious")
	ctx, cancel, prog := cancelAfter(3 << 20)
	defer cancel()
	opt := answer(Replace, false)
	opt.OnProgress = prog
	if err := Copy(ctx, []string{filepath.Join(d, "src/thing")}, filepath.Join(d, "dst"), opt); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if read(t, filepath.Join(d, "dst/thing")) != "precious" {
		t.Fatal("replaced file lost")
	}
	noLeftovers(t, d)

	if err := Copy(bg, []string{filepath.Join(d, "src/thing")}, filepath.Join(d, "dst"), answer(Replace, false)); err != nil {
		t.Fatal(err)
	}
	if len(read(t, filepath.Join(d, "dst/thing/b"))) != 2<<20 {
		t.Fatal("folder not copied")
	}
	noLeftovers(t, d)
}

// A cross-device Move replacing a file with a folder that cannot be
// moved (here: cancelled) keeps both the old destination and the source.
func TestCrossDeviceMoveReplaceCancelled(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/thing/a"), strings.Repeat("a", 2<<20))
	write(t, filepath.Join(d, "src/thing/b"), strings.Repeat("b", 2<<20))
	write(t, filepath.Join(d, "dst/thing"), "precious")
	crossDeviceRename(t)
	ctx, cancel, prog := cancelAfter(3 << 20)
	defer cancel()
	opt := answer(Replace, false)
	opt.OnProgress = prog
	if err := Move(ctx, []string{filepath.Join(d, "src/thing")}, filepath.Join(d, "dst"), opt); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if read(t, filepath.Join(d, "dst/thing")) != "precious" {
		t.Fatal("replaced file lost")
	}
	if len(read(t, filepath.Join(d, "src/thing/a"))) != 2<<20 || len(read(t, filepath.Join(d, "src/thing/b"))) != 2<<20 {
		t.Fatal("source lost")
	}
	noLeftovers(t, d)
}

// Merging into a folder that holds a link to a folder elsewhere never
// writes into the link's target: the incoming folder is a type change,
// so it lands next to the link as with KeepBoth (S6).
func TestMergeDoesNotWriteThroughInnerLink(t *testing.T) {
	for _, f := range []func(context.Context, []string, string, *Options) error{Copy, Move} {
		d := t.TempDir()
		write(t, filepath.Join(d, "src/Photos/sub/x"), "new")
		write(t, filepath.Join(d, "outside/x"), "keep")
		os.MkdirAll(filepath.Join(d, "dst/Photos"), 0o755)
		symlinkOrSkip(t, filepath.Join(d, "outside"), filepath.Join(d, "dst/Photos/sub"))
		if err := f(bg, []string{filepath.Join(d, "src/Photos")}, filepath.Join(d, "dst"), answer(Replace, true)); err != nil {
			t.Fatal(err)
		}
		if read(t, filepath.Join(d, "outside/x")) != "keep" {
			t.Fatal("wrote through a link inside the merged folder")
		}
		if li, err := os.Lstat(filepath.Join(d, "dst/Photos/sub")); err != nil || li.Mode()&fs.ModeSymlink == 0 {
			t.Fatalf("sub: %v %v", li, err)
		}
		if read(t, filepath.Join(d, "dst/Photos/sub (2)/x")) != "new" {
			t.Fatal("merge content wrong")
		}
		noLeftovers(t, d)
	}
}

// A cross-device Move merging into a folder whose inner link points back
// into the source must not delete the source's files through that link.
func TestCrossDeviceMergeLinkBackIntoSource(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/Photos/sub/x"), "precious")
	os.MkdirAll(filepath.Join(d, "dst/Photos"), 0o755)
	symlinkOrSkip(t, filepath.Join(d, "src/Photos/sub"), filepath.Join(d, "dst/Photos/sub"))
	crossDeviceRename(t)
	if err := Move(bg, []string{filepath.Join(d, "src/Photos")}, filepath.Join(d, "dst"), answer(Replace, true)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(d, "dst/Photos/sub (2)/x")); got != "precious" {
		t.Fatalf("x = %q", got)
	}
	noLeftovers(t, d)
}

// S6 (lead decision 2026-12-14): inside a merge, a type change is never
// replaced without asking; the incoming item lands as with KeepBoth and
// the existing one stays. A file over a file is still replaced.
func TestMergeTypeChanges(t *testing.T) {
	for _, f := range []func(context.Context, []string, string, *Options) error{Copy, Move} {
		d := t.TempDir()
		write(t, filepath.Join(d, "src/P/was-dir"), "file now")
		write(t, filepath.Join(d, "src/P/was-file/inner"), "dir now")
		write(t, filepath.Join(d, "src/P/same"), "new")
		write(t, filepath.Join(d, "dst/P/was-dir/photo.jpg"), "o")
		write(t, filepath.Join(d, "dst/P/was-file"), "o")
		write(t, filepath.Join(d, "dst/P/same"), "old")
		asked := 0
		opt := &Options{OnConflict: func(string, bool) (Resolution, bool) { asked++; return Replace, false }}
		if err := f(bg, []string{filepath.Join(d, "src/P")}, filepath.Join(d, "dst"), opt); err != nil {
			t.Fatal(err)
		}
		if asked != 1 {
			t.Fatalf("asked %d times", asked)
		}
		if read(t, filepath.Join(d, "dst/P/was-dir/photo.jpg")) != "o" || read(t, filepath.Join(d, "dst/P/was-file")) != "o" {
			t.Fatal("type change below a merge removed an existing item")
		}
		if read(t, filepath.Join(d, "dst/P/was-dir (2)")) != "file now" || read(t, filepath.Join(d, "dst/P/was-file (2)/inner")) != "dir now" {
			t.Fatal("incoming items not kept next to the existing ones")
		}
		if read(t, filepath.Join(d, "dst/P/same")) != "new" || exists(filepath.Join(d, "dst/P/same (2)")) {
			t.Fatal("file over file inside a merge not replaced")
		}
		noLeftovers(t, d)
	}
}

// S6: a remembered "Replace for all" is not applied to a later conflict
// between items of different kinds; an answer given for that conflict is.
func TestRememberedReplaceKeepsTypeChanges(t *testing.T) {
	for _, f := range []func(context.Context, []string, string, *Options) error{Copy, Move} {
		d := t.TempDir()
		write(t, filepath.Join(d, "src/a"), "new a")
		write(t, filepath.Join(d, "src/b"), "new b")
		write(t, filepath.Join(d, "dst/a"), "old a")
		write(t, filepath.Join(d, "dst/b/photo.jpg"), "keep")
		asked := 0
		opt := &Options{OnConflict: func(string, bool) (Resolution, bool) { asked++; return Replace, true }}
		srcs := []string{filepath.Join(d, "src/a"), filepath.Join(d, "src/b")}
		if err := f(bg, srcs, filepath.Join(d, "dst"), opt); err != nil {
			t.Fatal(err)
		}
		if asked != 1 {
			t.Fatalf("asked %d times", asked)
		}
		if read(t, filepath.Join(d, "dst/a")) != "new a" {
			t.Fatal("file over file not replaced")
		}
		if read(t, filepath.Join(d, "dst/b/photo.jpg")) != "keep" || read(t, filepath.Join(d, "dst/b (2)")) != "new b" {
			t.Fatal("remembered Replace removed a folder")
		}
		noLeftovers(t, d)
	}
	// Asked explicitly, Replace of a folder by a file still replaces.
	d := t.TempDir()
	write(t, filepath.Join(d, "src/b"), "new b")
	write(t, filepath.Join(d, "dst/b/photo.jpg"), "old")
	if err := Copy(bg, []string{filepath.Join(d, "src/b")}, filepath.Join(d, "dst"), answer(Replace, false)); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "dst/b")) != "new b" {
		t.Fatal("explicit Replace of a type change did not replace")
	}
	noLeftovers(t, d)
}

// A Move merge on one file system renames entries instead of copying
// them, and removes the emptied source folder.
func TestMoveMergeRenames(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/P/sub/new"), "n")
	write(t, filepath.Join(d, "dst/P/sub/old"), "o")
	before := statHandle(t, filepath.Join(d, "src/P/sub/new"))
	if err := Move(bg, []string{filepath.Join(d, "src/P")}, filepath.Join(d, "dst"), answer(Replace, true)); err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, mustStat(t, filepath.Join(d, "dst/P/sub/new"))) {
		t.Fatal("file was copied, not renamed")
	}
	if exists(filepath.Join(d, "src/P")) || read(t, filepath.Join(d, "dst/P/sub/old")) != "o" {
		t.Fatal("merge result wrong")
	}
}

// Copy skips dangling links instead of failing the whole copy.
func TestCopySkipsDanglingLink(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/f"), "f")
	symlinkOrSkip(t, "missing", filepath.Join(d, "src/dangling"))
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	if err := Copy(bg, []string{filepath.Join(d, "src")}, filepath.Join(d, "dst"), nil); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(d, "dst/src/dangling")) || read(t, filepath.Join(d, "dst/src/f")) != "f" {
		t.Fatal("dangling link handling wrong")
	}
}

// Replacing a read-only file either succeeds or keeps the old file
// (Windows refuses to rename over a read-only file).
func TestReplaceReadOnlyFile(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/f"), "new")
	write(t, filepath.Join(d, "dst/f"), "old")
	os.Chmod(filepath.Join(d, "dst/f"), 0o444)
	t.Cleanup(func() { os.Chmod(filepath.Join(d, "dst/f"), 0o644) })
	err := Copy(bg, []string{filepath.Join(d, "src/f")}, filepath.Join(d, "dst"), answer(Replace, false))
	got := read(t, filepath.Join(d, "dst/f"))
	if (err == nil && got != "new") || (err != nil && got != "old") {
		t.Fatalf("err=%v content=%q", err, got)
	}
	noLeftovers(t, d)
}

// Move with Replace over an existing file renames over it (os.Rename
// replaces files on every platform) and keeps nothing set aside.
func TestMoveReplaceFile(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/f"), "new")
	write(t, filepath.Join(d, "dst/f"), "old")
	if err := Move(bg, []string{filepath.Join(d, "src/f")}, filepath.Join(d, "dst"), answer(Replace, false)); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "dst/f")) != "new" || exists(filepath.Join(d, "src/f")) {
		t.Fatal("move replace wrong")
	}
	noLeftovers(t, d)
}
