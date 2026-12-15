package fileop

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"testing"
)

// Regression tests for the v1.2 bug hunt (reviews/bughunt-v1.2-radlib-sys-net.md).
// Every test works under t.TempDir() only, except the opt-in
// case-insensitive test, which works in a temporary folder made inside
// the folder its environment variable names.

func names(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var n []string
	for _, e := range ents {
		n = append(n, e.Name())
	}
	sort.Strings(n)
	return n
}

// M1: a remembered Replace never replaces an item an earlier source of
// the same call put there; with Move that source would be gone.
func TestReplaceAllKeepsEarlierSource(t *testing.T) {
	for _, move := range []bool{false, true} {
		d := t.TempDir()
		write(t, filepath.Join(d, "a/y"), "a's y")
		write(t, filepath.Join(d, "a/x"), "a's x")
		write(t, filepath.Join(d, "b/x"), "b's x")
		write(t, filepath.Join(d, "dst/y"), "old y")
		asked := 0
		opt := &Options{OnConflict: func(string, bool) (Resolution, bool) {
			asked++
			return Replace, true
		}}
		srcs := []string{filepath.Join(d, "a/y"), filepath.Join(d, "a/x"), filepath.Join(d, "b/x")}
		if err := run(bg, move, srcs, filepath.Join(d, "dst"), opt); err != nil {
			t.Fatalf("move=%v: %v", move, err)
		}
		if asked != 1 {
			t.Errorf("move=%v: asked %d times, want 1", move, asked)
		}
		if got := read(t, filepath.Join(d, "dst/y")); got != "a's y" {
			t.Errorf("move=%v: dst/y=%q", move, got)
		}
		if got := read(t, filepath.Join(d, "dst/x")); got != "a's x" {
			t.Errorf("move=%v: dst/x=%q", move, got)
		}
		if got := read(t, filepath.Join(d, "dst/x (2)")); got != "b's x" {
			t.Errorf("move=%v: dst/x (2)=%q", move, got)
		}
		noLeftovers(t, d)
	}
}

// M1 without a remembered answer: the user is not asked about an item
// that did not exist when the call started.
func TestOwnItemIsNotAConflict(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a/x"), "a")
	write(t, filepath.Join(d, "b/x"), "b")
	opt := &Options{OnConflict: func(dst string, _ bool) (Resolution, bool) {
		t.Errorf("asked about %s", dst)
		return Replace, false
	}}
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	if err := Copy(bg, []string{filepath.Join(d, "a/x"), filepath.Join(d, "b/x")}, filepath.Join(d, "dst"), opt); err != nil {
		t.Fatal(err)
	}
	if a, b := read(t, filepath.Join(d, "dst/x")), read(t, filepath.Join(d, "dst/x (2)")); a != "a" || b != "b" {
		t.Errorf("x=%q x (2)=%q", a, b)
	}
}

// H1 without a case-insensitive file system: once "README" is written, a
// hard link "Readme" to it is made from the progress callback, so the
// next lookup of "Readme" finds the file just written under another name,
// as a case-insensitive destination does. That file must be kept and the
// second source written next to it, by Copy and by a cross-device Move,
// which then removes both sources.
func TestCaseFoldStandIn(t *testing.T) {
	for _, move := range []bool{false, true} {
		d := t.TempDir()
		needExactNames(t, d)
		write(t, filepath.Join(d, "src/P/README"), "upper")
		write(t, filepath.Join(d, "src/P/Readme"), "lower")
		os.Mkdir(filepath.Join(d, "dst"), 0o755)
		if move {
			crossDeviceRename(t)
		}
		linked := false
		opt := &Options{OnProgress: func(p Progress) {
			if !linked && p.FilesDone == 1 && p.Name == "README" {
				linked = true
				if err := os.Link(filepath.Join(d, "dst/P/README"), filepath.Join(d, "dst/P/Readme")); err != nil {
					t.Skip("no hard links here:", err)
				}
			}
		}}
		if err := run(bg, move, []string{filepath.Join(d, "src/P")}, filepath.Join(d, "dst"), opt); err != nil {
			t.Fatalf("move=%v: %v", move, err)
		}
		if !linked {
			t.Fatalf("move=%v: stand-in link never made", move)
		}
		if got := read(t, filepath.Join(d, "dst/P/README")); got != "upper" {
			t.Errorf("move=%v: README=%q", move, got)
		}
		if got := read(t, filepath.Join(d, "dst/P/Readme (2)")); got != "lower" {
			t.Errorf("move=%v: Readme (2)=%q", move, got)
		}
		_, err := os.Lstat(filepath.Join(d, "src/P"))
		if gone := errors.Is(err, os.ErrNotExist); gone != move {
			t.Errorf("move=%v: source gone=%v", move, gone)
		}
		noLeftovers(t, d)
		rename = os.Rename
	}
}

// caseFoldDir returns a new empty folder inside the folder named by
// RADLIB_FILEOP_CASEFOLD_DIR, removed when the test ends, and skips the
// test when that is not set or is case-sensitive.
func caseFoldDir(t *testing.T) string {
	t.Helper()
	root := os.Getenv("RADLIB_FILEOP_CASEFOLD_DIR")
	if root == "" {
		t.Skip("RADLIB_FILEOP_CASEFOLD_DIR not set")
	}
	dst, err := os.MkdirTemp(root, "fileop-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dst) })
	if _, err := os.Stat(filepath.Join(dst, "FILEOP-TEST")); err == nil {
		t.Fatal("dst name already folded before the test")
	}
	probe := filepath.Join(dst, "probe")
	write(t, probe, "")
	_, err = os.Stat(filepath.Join(dst, "PROBE"))
	os.Remove(probe)
	if err != nil {
		t.Skip("RADLIB_FILEOP_CASEFOLD_DIR is case-sensitive")
	}
	return dst
}

// caseVariantSources writes under d files whose names differ only by
// letter case and returns the sources to copy. Where d keeps exact names
// (Linux) one folder P holds README and Readme, Sub/x and sub/x, and the
// one source is P. Where d folds names (the temporary folder on macOS and
// Windows) such files cannot exist side by side: writing "Readme" writes
// over "README", which lost "upper" and "upper x" before any copy (M9 on
// APFS). There each variant is a separate source from its own folder, and
// the case-variant names meet only in the destination.
func caseVariantSources(t *testing.T, d string, fold bool) []string {
	t.Helper()
	if !fold {
		write(t, filepath.Join(d, "P/README"), "upper")
		write(t, filepath.Join(d, "P/Readme"), "lower")
		write(t, filepath.Join(d, "P/Sub/x"), "upper x")
		write(t, filepath.Join(d, "P/sub/x"), "lower x")
		return []string{filepath.Join(d, "P")}
	}
	write(t, filepath.Join(d, "a/README"), "upper")
	write(t, filepath.Join(d, "b/Readme"), "lower")
	write(t, filepath.Join(d, "a/Sub/x"), "upper x")
	write(t, filepath.Join(d, "b/sub/x"), "lower x")
	return []string{filepath.Join(d, "a/README"), filepath.Join(d, "b/Readme"),
		filepath.Join(d, "a/Sub"), filepath.Join(d, "b/sub")}
}

// caseVariantMergeSources writes under d two folders "Sub" and "sub",
// each holding a file x, to merge into a destination folder P that holds
// "sub", and returns the sources. As in caseVariantSources, where d folds
// names the two variants come from separate source folders a/P and b/P.
func caseVariantMergeSources(t *testing.T, d string, fold bool) []string {
	t.Helper()
	if !fold {
		write(t, filepath.Join(d, "P/Sub/x"), "upper x")
		write(t, filepath.Join(d, "P/sub/x"), "lower x")
		return []string{filepath.Join(d, "P")}
	}
	write(t, filepath.Join(d, "a/P/Sub/x"), "upper x")
	write(t, filepath.Join(d, "b/P/sub/x"), "lower x")
	return []string{filepath.Join(d, "a/P"), filepath.Join(d, "b/P")}
}

// contents maps the content of every regular file under dir to its path.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			got[read(t, p)] = p
		}
		return nil
	})
	return got
}

// checkCaseVariants copies or moves the case-variant sources into dst and
// checks that no content was lost and that a Move removed every source.
func checkCaseVariants(t *testing.T, move bool, srcs []string, dst string, opt *Options, want ...string) {
	t.Helper()
	if err := run(bg, move, srcs, dst, opt); err != nil {
		t.Fatalf("move=%v: %v", move, err)
	}
	got := contents(t, dst)
	for _, c := range want {
		if got[c] == "" {
			t.Errorf("move=%v: %q lost; dest holds %v", move, c, got)
		}
	}
	for _, s := range srcs {
		_, err := os.Lstat(s)
		if gone := errors.Is(err, os.ErrNotExist); gone != move {
			t.Errorf("move=%v: source %s gone=%v", move, s, gone)
		}
	}
}

// H1 on a real case-insensitive destination. Opt-in: set
// RADLIB_FILEOP_CASEFOLD_DIR to a writable folder on a case-insensitive
// file system (APFS, NTFS, exFAT/FAT stick, a casefold ext4 folder, a
// FUSE stand-in). The source is under t.TempDir(), so a Move there is
// often a real cross-device move.
func TestCaseInsensitiveDestination(t *testing.T) {
	for _, opt := range []*Options{nil, answer(Replace, true)} {
		for _, move := range []bool{false, true} {
			dst := caseFoldDir(t)
			d := t.TempDir()
			srcs := caseVariantSources(t, d, foldsNames(t, d))
			checkCaseVariants(t, move, srcs, dst, opt, "upper", "lower", "upper x", "lower x")
		}
	}
}

// H1 when the destination already holds the folder: two source folders
// that differ only in case both merge into it, and neither replaces what
// the other wrote. Opt-in like TestCaseInsensitiveDestination.
func TestCaseInsensitiveMerge(t *testing.T) {
	for _, move := range []bool{false, true} {
		dst := caseFoldDir(t)
		write(t, filepath.Join(dst, "P/sub/old"), "old")
		if _, err := os.Stat(filepath.Join(dst, "P/SUB/OLD")); err != nil {
			t.Fatal("RADLIB_FILEOP_CASEFOLD_DIR folds only some names:", err)
		}
		d := t.TempDir()
		srcs := caseVariantMergeSources(t, d, foldsNames(t, d))
		checkCaseVariants(t, move, srcs, dst, answer(Replace, true), "old", "upper x", "lower x")
	}
}

// M9: the case-insensitive tests above, with the sources they use where
// the temporary folder folds names (macOS, Windows), run by default
// against stand-in case-insensitive lookups. Before the fix these tests
// wrote both variants into one source folder, so on APFS and NTFS one of
// each pair was lost before the copy began.
func TestCaseFoldSeparateSources(t *testing.T) {
	for _, stable := range []bool{true, false} {
		for _, move := range []bool{false, true} {
			caseFoldLookups(t, stable)
			for _, opt := range []*Options{nil, answer(Replace, true)} {
				d := t.TempDir()
				dst := filepath.Join(d, "dst")
				os.Mkdir(dst, 0o755)
				srcs := caseVariantSources(t, filepath.Join(d, "s"), true)
				checkCaseVariants(t, move, srcs, dst, opt, "upper", "lower", "upper x", "lower x")
				noLeftovers(t, d)
			}

			d := t.TempDir()
			dst := filepath.Join(d, "dst")
			write(t, filepath.Join(dst, "P/sub/old"), "old")
			srcs := caseVariantMergeSources(t, filepath.Join(d, "s"), true)
			checkCaseVariants(t, move, srcs, dst, answer(Replace, true), "old", "upper x", "lower x")
			noLeftovers(t, d)
		}
	}
}

// M2: a destination that refuses chmod (gvfs MTP or SMB, some sshfs
// servers) still gets the copy, as with cp.
func TestCopyWhenChmodRefused(t *testing.T) {
	chmod = func(string, os.FileMode) error { return syscall.ENOTSUP }
	t.Cleanup(func() { chmod = os.Chmod })
	d := t.TempDir()
	write(t, filepath.Join(d, "src/f"), "data")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	if err := Copy(bg, []string{filepath.Join(d, "src/f")}, filepath.Join(d, "dst"), nil); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(d, "dst/f")); got != "data" {
		t.Errorf("dst/f=%q", got)
	}
	noLeftovers(t, d)
}

// L1: KeepBoth numbers by the kind of the new item: a file keeps its
// extension next to a folder of the same name, a folder gets the number
// at the end next to a file.
func TestKeepBothAcrossKinds(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/report.pdf"), "pdf")
	write(t, filepath.Join(d, "src/a.b/x"), "x")
	write(t, filepath.Join(d, "dst/report.pdf/keep"), "")
	write(t, filepath.Join(d, "dst/a.b"), "file")
	srcs := []string{filepath.Join(d, "src/report.pdf"), filepath.Join(d, "src/a.b")}
	if err := Copy(bg, srcs, filepath.Join(d, "dst"), answer(KeepBoth, false)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(d, "dst/report (2).pdf")); got != "pdf" {
		t.Errorf("report (2).pdf=%q (entries %v)", got, names(t, filepath.Join(d, "dst")))
	}
	if got := read(t, filepath.Join(d, "dst/a.b (2)/x")); got != "x" {
		t.Errorf("a.b (2)/x=%q (entries %v)", got, names(t, filepath.Join(d, "dst")))
	}
}

// L2: a merging Move where the destination entry is a hard link to the
// source entry finishes the move instead of leaving the source behind.
func TestMoveMergeOntoHardLink(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/P/x"), "x")
	os.MkdirAll(filepath.Join(d, "dst/P"), 0o755)
	if err := os.Link(filepath.Join(d, "src/P/x"), filepath.Join(d, "dst/P/x")); err != nil {
		t.Skip("no hard links here:", err)
	}
	if err := Move(bg, []string{filepath.Join(d, "src/P")}, filepath.Join(d, "dst"), answer(Replace, false)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(d, "dst/P/x")); got != "x" {
		t.Errorf("dst/P/x=%q", got)
	}
	if _, err := os.Lstat(filepath.Join(d, "src/P")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("source still there: %v", err)
	}
}

// L3: Move of a folder and something inside it (or of one path twice)
// moves it once and succeeds.
func TestMoveNestedSources(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a/b/f"), "f")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	a := filepath.Join(d, "a")
	if err := Move(bg, []string{a, filepath.Join(a, "b"), a}, filepath.Join(d, "dst"), nil); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(d, "dst/a/b/f")); got != "f" {
		t.Errorf("dst/a/b/f=%q", got)
	}
	if n := names(t, filepath.Join(d, "dst")); len(n) != 1 {
		t.Errorf("dst holds %v", n)
	}
}

// L4: a cancel during Skip's count of the skipped tree is honoured.
func TestCancelDuringSkipCount(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/P/f"), "f")
	write(t, filepath.Join(d, "dst/P/g"), "g")
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	opt := &Options{OnConflict: func(string, bool) (Resolution, bool) {
		cancel()
		return Skip, false
	}}
	err := Copy(ctx, []string{filepath.Join(d, "src/P")}, filepath.Join(d, "dst"), opt)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v, want context.Canceled", err)
	}
}

// L4: the count before any work and the movability check stop on cancel.
func TestCancelDuringWalks(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/P/f"), "f")
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, _, err := measure(ctx, filepath.Join(d, "src"), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("measure: %v", err)
	}
	if err := checkMovable(ctx, filepath.Join(d, "src")); !errors.Is(err, context.Canceled) {
		t.Errorf("checkMovable: %v", err)
	}
}

// S1 of the review on a real case-insensitive destination: after the call
// made "Docs", the user's existing "Photos" is still asked about when
// "photos" arrives, and Replace merges into it. Opt-in like
// TestCaseInsensitiveDestination.
func TestCaseInsensitiveExistingFolderIsAsked(t *testing.T) {
	root := os.Getenv("RADLIB_FILEOP_CASEFOLD_DIR")
	if root == "" {
		t.Skip("RADLIB_FILEOP_CASEFOLD_DIR not set")
	}
	for _, move := range []bool{false, true} {
		dst, err := os.MkdirTemp(root, "fileop-test-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dst) })
		write(t, filepath.Join(dst, "Photos/old.jpg"), "old")
		if _, err := os.Stat(filepath.Join(dst, "PHOTOS")); err != nil {
			t.Skip("RADLIB_FILEOP_CASEFOLD_DIR is case-sensitive")
		}
		d := t.TempDir()
		write(t, filepath.Join(d, "x/Docs/a"), "a")
		write(t, filepath.Join(d, "y/photos/new.jpg"), "new")
		asked := 0
		opt := &Options{OnConflict: func(string, bool) (Resolution, bool) {
			asked++
			return Replace, false
		}}
		srcs := []string{filepath.Join(d, "x/Docs"), filepath.Join(d, "y/photos")}
		if err := run(bg, move, srcs, dst, opt); err != nil {
			t.Fatalf("move=%v: %v", move, err)
		}
		if asked != 1 {
			t.Errorf("move=%v: asked %d times, want 1", move, asked)
		}
		if got := names(t, dst); len(got) != 2 {
			t.Errorf("move=%v: dst holds %v, want Docs and Photos", move, got)
		}
		if got := names(t, filepath.Join(dst, "Photos")); len(got) != 2 {
			t.Errorf("move=%v: Photos holds %v, want new.jpg and old.jpg", move, got)
		}
	}
}
