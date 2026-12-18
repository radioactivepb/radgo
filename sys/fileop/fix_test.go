package fileop

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Fix round of the second review of PR 133 (B1, B2, S1-S5).

// B1: a panic in OnProgress during a type-change Replace puts the
// replaced folder back and leaves no temporary file.
func TestReplaceAbortedByPanicRestores(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/x"), strings.Repeat("n", 100))
	write(t, filepath.Join(d, "dst/x/precious.txt"), "precious")
	opt := answer(Replace, false)
	opt.BufferSize = 10
	opt.OnProgress = func(p Progress) {
		if p.BytesDone >= 20 {
			panic("handler bug")
		}
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("no panic")
			}
		}()
		Copy(bg, []string{filepath.Join(d, "src/x")}, filepath.Join(d, "dst"), opt)
	}()
	if read(t, filepath.Join(d, "dst/x/precious.txt")) != "precious" {
		t.Fatal("replaced folder lost")
	}
	noLeftovers(t, d)
}

// B1: the same with runtime.Goexit (t.FailNow in a callback).
func TestReplaceAbortedByGoexitRestores(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/x"), strings.Repeat("n", 100))
	write(t, filepath.Join(d, "dst/x/precious.txt"), "precious")
	opt := answer(Replace, false)
	opt.BufferSize = 10
	opt.OnProgress = func(p Progress) {
		if p.BytesDone >= 20 {
			runtime.Goexit()
		}
	}
	returned := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		Copy(bg, []string{filepath.Join(d, "src/x")}, filepath.Join(d, "dst"), opt)
		returned = true
	}()
	<-done
	if returned {
		t.Fatal("Goexit did not happen")
	}
	if read(t, filepath.Join(d, "dst/x/precious.txt")) != "precious" {
		t.Fatal("replaced folder lost")
	}
	noLeftovers(t, d)
}

// B1: a panic in OnConflict-free progress right after a Move renamed the
// source over a set-aside item never "restores" the moved item away.
func TestReplaceRenamePanicKeepsMovedItem(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/x"), "new")
	write(t, filepath.Join(d, "dst/x/old.txt"), "old")
	opt := answer(Replace, false)
	opt.OnProgress = func(p Progress) {
		if p.FilesDone > 0 {
			panic("handler bug")
		}
	}
	func() {
		defer func() { recover() }()
		Move(bg, []string{filepath.Join(d, "src/x")}, filepath.Join(d, "dst"), opt)
	}()
	if read(t, filepath.Join(d, "dst/x")) != "new" {
		t.Fatal("moved file lost")
	}
	noLeftovers(t, d)
}

// B2: the identity check over the source tree catches a destination
// whose path does not show it lies inside the source (here a linked
// parent, without the path checks that already resolve links).
func TestMeasureFindsDestinationByIdentity(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "x/a/sub/f"), "f")
	symlinkOrSkip(t, filepath.Join(d, "x/a"), filepath.Join(d, "alias"))
	dest, err := os.Stat(filepath.Join(d, "alias/sub"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := measure(context.Background(), filepath.Join(d, "x/a"), dest); !errors.Is(err, ErrIntoItself) {
		t.Fatalf("err=%v", err)
	}
	other, _ := os.Stat(d)
	if _, _, err := measure(context.Background(), filepath.Join(d, "x/a"), other); err != nil {
		t.Fatalf("unrelated destination: %v", err)
	}
}

// B2, second line of defence: even past the up-front check, the copy
// never descends into the destination folder.
func TestCopyNeverDescendsIntoDestination(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "x/a/sub/f"), "f")
	destDir := filepath.Join(d, "x/a/sub")
	o := &op{all: map[bool]Resolution{}, opt: Options{BufferSize: DefaultBufferSize}}
	o.destInfo = mustStat(t, destDir)
	if err := o.one(bg, filepath.Join(d, "x/a"), destDir); !errors.Is(err, ErrIntoItself) {
		t.Fatalf("err=%v", err)
	}
	if exists(filepath.Join(d, "x/a/sub/a/sub")) {
		t.Fatal("recursed into itself")
	}
}

// S1: long names can be copied and replaced (temporary names do not
// embed the base name).
func TestLongNames(t *testing.T) {
	d := t.TempDir()
	long := strings.Repeat("n", 250)
	write(t, filepath.Join(d, "src", long), "f")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	if err := Copy(bg, []string{filepath.Join(d, "src", long)}, filepath.Join(d, "dst"), nil); err != nil {
		t.Fatal(err)
	}
	if err := Copy(bg, []string{filepath.Join(d, "src", long)}, filepath.Join(d, "dst"), answer(Replace, false)); err != nil {
		t.Fatal(err)
	}
	// A folder with a long name replaced by a file.
	name := strings.Repeat("m", 240)
	write(t, filepath.Join(d, "src2", name), "file")
	write(t, filepath.Join(d, "dst", name, "inner"), "folder")
	if err := Copy(bg, []string{filepath.Join(d, "src2", name)}, filepath.Join(d, "dst"), answer(Replace, false)); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "dst", name)) != "file" || read(t, filepath.Join(d, "dst", long)) != "f" {
		t.Fatal("content")
	}
	noLeftovers(t, d)
}

// S2: a cross-device Move syncs the destination folders it wrote before
// it removes any source.
func TestCrossDeviceMoveSyncsFoldersFirst(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/tree/sub/f"), "f")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	crossDeviceRename(t)
	synced := map[string]bool{}
	syncFolder = func(dir string) error {
		if !exists(filepath.Join(d, "src/tree/sub/f")) {
			t.Errorf("%s synced after the source was removed", dir)
		}
		synced[dir] = true
		return syncDir(dir)
	}
	t.Cleanup(func() { syncFolder = syncDir })
	if err := Move(bg, []string{filepath.Join(d, "src/tree")}, filepath.Join(d, "dst"), nil); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"dst", "dst/tree", "dst/tree/sub"} {
		if !synced[filepath.Join(d, dir)] {
			t.Errorf("%s not synced (synced: %v)", dir, synced)
		}
	}
	if exists(filepath.Join(d, "src/tree")) || read(t, filepath.Join(d, "dst/tree/sub/f")) != "f" {
		t.Fatal("move incomplete")
	}
}

// S3: moving a dangling link, and moving a link into the folder it
// points at, both work; Copy skips a dangling link.
func TestMoveLinkSources(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "data/sub/f"), "f")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	symlinkOrSkip(t, "nowhere", filepath.Join(d, "dangling"))
	symlinkOrSkip(t, filepath.Join(d, "data"), filepath.Join(d, "l"))
	if err := Copy(bg, []string{filepath.Join(d, "dangling")}, filepath.Join(d, "dst"), nil); err != nil || exists(filepath.Join(d, "dst/dangling")) {
		t.Fatalf("copy dangling: %v", err)
	}
	if err := Move(bg, []string{filepath.Join(d, "dangling")}, filepath.Join(d, "dst"), nil); err != nil {
		t.Fatalf("move dangling: %v", err)
	}
	if got, err := os.Readlink(filepath.Join(d, "dst/dangling")); err != nil || got != "nowhere" {
		t.Fatalf("dangling -> %q, %v", got, err)
	}
	if err := Move(bg, []string{filepath.Join(d, "l")}, filepath.Join(d, "data/sub"), nil); err != nil {
		t.Fatalf("move link into its target: %v", err)
	}
	if fi, err := os.Lstat(filepath.Join(d, "data/sub/l")); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("link not moved: %v", err)
	}
	if read(t, filepath.Join(d, "data/sub/f")) != "f" {
		t.Fatal("target touched")
	}
}

// S4: Move with Replace of a file by a link to that file is refused.
func TestMoveReplaceByLinkToItself(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "b/x"), "precious")
	os.Mkdir(filepath.Join(d, "a"), 0o755)
	symlinkOrSkip(t, filepath.Join("..", "b", "x"), filepath.Join(d, "a/x"))
	err := Move(bg, []string{filepath.Join(d, "a/x")}, filepath.Join(d, "b"), answer(Replace, false))
	if !errors.Is(err, ErrLinkToReplaced) {
		t.Fatalf("err=%v", err)
	}
	if read(t, filepath.Join(d, "b/x")) != "precious" {
		t.Fatal("file lost")
	}
	noLeftovers(t, d)
}

// Nit 4: a source removed by someone else after its copy counts as
// removed.
func TestCrossDeviceMoveSourceGoneMeanwhile(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "src/tree/a"), "a")
	write(t, filepath.Join(d, "src/tree/b"), "b")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	crossDeviceRename(t)
	opt := &Options{OnProgress: func(p Progress) {
		if p.FilesDone == 2 {
			os.Remove(filepath.Join(d, "src/tree/a"))
		}
	}}
	if err := Move(bg, []string{filepath.Join(d, "src/tree")}, filepath.Join(d, "dst"), opt); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(d, "src/tree")) || read(t, filepath.Join(d, "dst/tree/b")) != "b" {
		t.Fatal("move incomplete")
	}
}

// R1: a link moved over a link it points at (b/x -> T, a/x -> ../b/x)
// must not leave b/x pointing at itself. The same through a longer chain.
func TestMoveReplaceLinkByLinkToIt(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "T"), "target")
	os.MkdirAll(filepath.Join(d, "a"), 0o755)
	os.MkdirAll(filepath.Join(d, "b"), 0o755)
	os.MkdirAll(filepath.Join(d, "c"), 0o755)
	symlinkOrSkip(t, filepath.Join("..", "T"), filepath.Join(d, "b/x"))
	symlinkOrSkip(t, filepath.Join("..", "b", "x"), filepath.Join(d, "a/x"))
	symlinkOrSkip(t, filepath.Join("..", "a", "x"), filepath.Join(d, "c/x")) // c/x -> a/x -> b/x
	for _, src := range []string{"a/x", "c/x"} {
		err := Move(bg, []string{filepath.Join(d, src)}, filepath.Join(d, "b"), answer(Replace, false))
		if !errors.Is(err, ErrLinkToReplaced) {
			t.Fatalf("%s: err=%v", src, err)
		}
		if read(t, filepath.Join(d, "b/x")) != "target" {
			t.Fatalf("%s: b/x lost its target", src)
		}
		if _, err := os.Lstat(filepath.Join(d, src)); err != nil {
			t.Fatalf("%s: source gone: %v", src, err)
		}
	}
	// A link to an unrelated item still replaces a link.
	write(t, filepath.Join(d, "U"), "other")
	os.MkdirAll(filepath.Join(d, "e"), 0o755)
	symlinkOrSkip(t, filepath.Join("..", "U"), filepath.Join(d, "e/x"))
	if err := Move(bg, []string{filepath.Join(d, "e/x")}, filepath.Join(d, "b"), answer(Replace, false)); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "b/x")) != "other" || read(t, filepath.Join(d, "T")) != "target" {
		t.Fatal("unrelated link not replaced")
	}
	noLeftovers(t, d)
}

// Re-review 2 B1: a link reached through a linked folder (home/lnk ->
// data/a) is resolved by the kernel, not lexically, so moving it over the
// file it points at is still refused. The same when a later hop of the
// chain goes through a linked folder, and when the replaced item is
// itself a link.
func TestMoveReplaceLinkThroughLinkedFolder(t *testing.T) {
	for _, tc := range []struct{ name, src, dst, want string }{
		{"one hop", "home/lnk/x", "data/b/x", "T"},
		{"two hops", "data/c/x", "data/b/x", "T"},
		{"link over link", "home/lnk/y", "data/b/y", "U"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := t.TempDir()
			for _, dir := range []string{"data/a", "data/b", "data/c", "home"} {
				os.MkdirAll(filepath.Join(d, dir), 0o755)
			}
			write(t, filepath.Join(d, "data/b/x"), "T")
			write(t, filepath.Join(d, "data/U"), "U")
			symlinkOrSkip(t, filepath.Join("..", "b", "x"), filepath.Join(d, "data/a/x"))
			symlinkOrSkip(t, filepath.Join("..", "U"), filepath.Join(d, "data/b/y"))
			symlinkOrSkip(t, filepath.Join("..", "b", "y"), filepath.Join(d, "data/a/y"))
			symlinkOrSkip(t, filepath.Join(d, "data/a"), filepath.Join(d, "home/lnk"))
			// data/c/x -> home/lnk/x (= data/a/x) -> ../b/x: the second
			// hop's folder is the linked one.
			symlinkOrSkip(t, filepath.Join("..", "..", "home", "lnk", "x"), filepath.Join(d, "data/c/x"))
			err := Move(bg, []string{filepath.Join(d, tc.src)}, filepath.Join(d, "data/b"), answer(Replace, false))
			if !errors.Is(err, ErrLinkToReplaced) {
				t.Fatalf("err=%v", err)
			}
			if read(t, filepath.Join(d, tc.dst)) != tc.want {
				t.Fatalf("%s lost", tc.dst)
			}
			if _, err := os.Lstat(filepath.Join(d, tc.src)); err != nil {
				t.Fatalf("source gone: %v", err)
			}
			noLeftovers(t, d)
		})
	}
}

// Re-review 3 N1: ".." in a link's own target is resolved by the file
// system, not lexically. data/a/y -> ../q/../y with data/q -> data/b/sub
// names data/b/y (a link), so moving it over data/b/y is refused. The
// same with an absolute first target (data/a/y -> <d>/data/q/../m, with
// data/b/m -> y): the ".." is then left in the path of the next hop.
func TestMoveReplaceLinkDotDotThroughLinkedFolder(t *testing.T) {
	for _, tc := range []struct {
		name, src, dst, want string
		abs                  bool
	}{
		{"relative target", "data/a/y", "data/b/y", "U", false},
		{"absolute target", "data/a/y", "data/b/y", "U", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := t.TempDir()
			for _, dir := range []string{"data/a", "data/b/sub"} {
				os.MkdirAll(filepath.Join(d, dir), 0o755)
			}
			write(t, filepath.Join(d, "data/U"), "U")
			symlinkOrSkip(t, filepath.Join("..", "U"), filepath.Join(d, "data/b/y"))
			symlinkOrSkip(t, "y", filepath.Join(d, "data/b/m"))
			symlinkOrSkip(t, filepath.Join(d, "data/b/sub"), filepath.Join(d, "data/q"))
			target := "../q/../y"
			if tc.abs {
				target = filepath.Join(d, "data/q") + string(filepath.Separator) + filepath.Join("..", "m")
			}
			symlinkOrSkip(t, filepath.FromSlash(target), filepath.Join(d, tc.src))
			if got, err := os.Readlink(filepath.Join(d, tc.src)); err != nil {
				t.Fatal(err)
			} else if !slices.Contains(strings.Split(got, string(filepath.Separator)), "..") {
				// Windows (CreateSymbolicLinkW) cleans an absolute
				// target lexically when the link is made, so the link
				// really names <d>\data\m (absent), the ".." case cannot
				// be built, and moving the link is an ordinary replace.
				t.Skipf("the system cleaned the link's target to %q", got)
			}
			err := Move(bg, []string{filepath.Join(d, tc.src)}, filepath.Join(d, "data/b"), answer(Replace, false))
			if !errors.Is(err, ErrLinkToReplaced) {
				t.Fatalf("err=%v", err)
			}
			if read(t, filepath.Join(d, tc.dst)) != tc.want {
				t.Fatalf("%s lost its target", tc.dst)
			}
			if _, err := os.Lstat(filepath.Join(d, tc.src)); err != nil {
				t.Fatalf("source gone: %v", err)
			}
			noLeftovers(t, d)
		})
	}
}

// Re-review 3 N2: a link to something inside the folder it would replace
// (a/x -> ../b/x/inner over folder b/x) is refused; the folder is kept.
func TestMoveReplaceFolderByLinkIntoIt(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "b/x/inner/precious"), "precious")
	os.Mkdir(filepath.Join(d, "a"), 0o755)
	symlinkOrSkip(t, filepath.Join("..", "b", "x", "inner"), filepath.Join(d, "a/x"))
	err := Move(bg, []string{filepath.Join(d, "a/x")}, filepath.Join(d, "b"), answer(Replace, false))
	if !errors.Is(err, ErrLinkToReplaced) {
		t.Fatalf("err=%v", err)
	}
	if read(t, filepath.Join(d, "b/x/inner/precious")) != "precious" {
		t.Fatal("folder lost")
	}
	if _, err := os.Lstat(filepath.Join(d, "a/x")); err != nil {
		t.Fatalf("source gone: %v", err)
	}
	noLeftovers(t, d)
}

// Issue 454: Windows may apply ".." in a relative link target lexically
// (against the link's path as named) where POSIX resolves the linked
// folder first. data/a/y -> ../q/../y with data/q -> data/b/sub names
// data/b/y when walked and data/y when cleaned lexically. With
// lexicalDotDot (on by default on Windows) replacing either is refused.
func TestMoveReplaceLinkDotDotLexicalOrWalked(t *testing.T) {
	for _, tc := range []struct {
		name, dstDir, dst string
		walked            bool // the POSIX model alone leads to dst
	}{
		{"walked leads", "data/b", "data/b/y", true},
		{"lexical leads", "data", "data/y", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := t.TempDir()
			for _, dir := range []string{"data/a", "data/b/sub"} {
				os.MkdirAll(filepath.Join(d, dir), 0o755)
			}
			write(t, filepath.Join(d, "data/b/y"), "walked")
			write(t, filepath.Join(d, "data/y"), "lexical")
			symlinkOrSkip(t, filepath.Join(d, "data/b/sub"), filepath.Join(d, "data/q"))
			src := filepath.Join(d, "data/a/y")
			symlinkOrSkip(t, filepath.FromSlash("../q/../y"), src)
			if got, err := os.Readlink(src); err != nil {
				t.Fatal(err)
			} else if !slices.Contains(strings.Split(got, string(filepath.Separator)), "..") {
				t.Skipf("the system cleaned the link's target to %q", got)
			}
			di, err := os.Lstat(filepath.Join(d, tc.dst))
			if err != nil {
				t.Fatal(err)
			}
			old := lexicalDotDot
			t.Cleanup(func() { lexicalDotDot = old })
			lexicalDotDot = false
			if got := linkLeadsTo(src, di); got != tc.walked && runtime.GOOS != "windows" {
				// On Windows the kernel check (os.Stat) follows Windows'
				// own rule, so only the union below is asserted there.
				t.Fatalf("walked model alone: linkLeadsTo=%v, want %v", got, tc.walked)
			}
			lexicalDotDot = true
			err = Move(bg, []string{src}, filepath.Join(d, tc.dstDir), answer(Replace, false))
			if !errors.Is(err, ErrLinkToReplaced) {
				t.Fatalf("err=%v", err)
			}
			if read(t, filepath.Join(d, "data/b/y")) != "walked" || read(t, filepath.Join(d, "data/y")) != "lexical" {
				t.Fatal("a target was lost")
			}
			if _, err := os.Lstat(src); err != nil {
				t.Fatalf("source gone: %v", err)
			}
			noLeftovers(t, d)
		})
	}
}
