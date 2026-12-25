package dirs

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func touch(t *testing.T, path string) string {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Skip("no symbolic links:", err)
	}
}

// foldsCase reports whether the file system under dir ignores case.
func foldsCase(t *testing.T, dir string) bool {
	t.Helper()
	touch(t, filepath.Join(dir, "probe"))
	defer os.Remove(filepath.Join(dir, "probe"))
	_, err := os.Stat(filepath.Join(dir, "PROBE"))
	return err == nil
}

// check asserts the relation of a to b, and the mirrored one of b to a.
func check(t *testing.T, a, b string, want Relation) {
	t.Helper()
	mirror := map[Relation]Relation{Apart: Apart, Same: Same, Inside: Holds, Holds: Inside}
	for _, c := range []struct {
		a, b string
		want Relation
	}{{a, b, want}, {b, a, mirror[want]}} {
		got, err := Compare(c.a, c.b)
		if err != nil || got != c.want {
			t.Errorf("Compare(%q, %q) = %v, %v; want %v", c.a, c.b, got, err, c.want)
		}
	}
}

func TestCompare(t *testing.T) {
	d := t.TempDir()
	j := func(p string) string { return filepath.Join(d, filepath.FromSlash(p)) }
	mkdir(t, j("a/b/c"))
	mkdir(t, j("ab"))
	touch(t, j("a/file"))
	sep := string(os.PathSeparator)

	check(t, j("a"), j("a"), Same)
	check(t, j("a"), j("a")+sep+"."+sep, Same)
	check(t, j("a"), j("a/b")+sep+"..", Same)
	check(t, j("a/b/c"), j("a"), Inside)
	check(t, j("a"), j("a/b"), Holds)
	check(t, j("a/file"), j("a"), Inside)
	check(t, j("a"), j("ab"), Apart)
	check(t, j("a/b"), j("ab"), Apart)
	root := filepath.VolumeName(d) + sep
	check(t, d, root, Inside)

	// Paths that do not exist.
	check(t, j("a/new"), j("a/new"), Same)
	check(t, j("a/new/x/y"), j("a/new"), Inside)
	check(t, j("a/new"), j("a"), Inside)
	check(t, j("new/x"), j("a"), Apart)
	check(t, j("a/new"), j("a/b"), Apart)
	check(t, j("a/new"), j("a/file"), Apart)
	check(t, j("a/new"), j("ab/new"), Apart)
	check(t, j("a/b/new"), j("a/new"), Apart)
	check(t, j("a/new1"), j("a/new2"), Apart)
	check(t, j("a/new")+sep+".."+sep+"b", j("a/b"), Same)

	// Letter case, as this file system judges it.
	want, wantIn := Apart, Apart
	if foldsCase(t, d) {
		want, wantIn = Same, Inside
	} else {
		mkdir(t, j("A2"))
		mkdir(t, j("a2"))
		check(t, j("A2"), j("a2"), Apart)
	}
	check(t, j("a/B"), j("a/b"), want)
	check(t, j("A/b/c"), j("a"), wantIn)
	check(t, j("a/New"), j("a/new"), want)
	check(t, j("a/New/x"), j("a/new"), wantIn)
	check(t, j("A/New"), j("a/new"), want)
}

func TestCompareRelative(t *testing.T) {
	d := t.TempDir()
	mkdir(t, filepath.Join(d, "w/sub"))
	t.Chdir(filepath.Join(d, "w"))
	check(t, ".", filepath.Join(d, "w"), Same)
	check(t, "..", d, Same)
	check(t, "sub", ".", Inside)
	check(t, "new/x", filepath.Join(d, "w/new"), Inside)
}

func TestCompareLinks(t *testing.T) {
	d := t.TempDir()
	j := func(p string) string { return filepath.Join(d, filepath.FromSlash(p)) }
	mkdir(t, j("real/sub"))
	mkdir(t, j("other"))
	symlink(t, j("real"), j("abs"))
	symlink(t, "real", j("rel"))
	symlink(t, filepath.FromSlash("../real/sub"), j("other/in"))
	symlink(t, j("later/deeper"), j("dangling"))

	check(t, j("abs"), j("real"), Same)
	check(t, j("rel"), j("abs"), Same)
	check(t, j("abs/sub"), j("rel"), Inside)
	check(t, j("other/in"), j("real"), Inside)
	check(t, j("other/in/new"), j("real/sub"), Inside)
	check(t, j("abs/new"), j("real/new"), Same)
	// A link stands for where it leads, not for where it is.
	check(t, j("other/in"), j("other"), Apart)
	check(t, j("dangling"), j("later/deeper"), Same)
	check(t, j("dangling/x"), j("later"), Inside)

	// ".." after a link: the parent of what it leads to, but not on
	// Windows, which removes it from the path first.
	dotdot := j("other/in") + string(os.PathSeparator) + ".."
	if runtime.GOOS == "windows" {
		check(t, dotdot, j("other"), Same)
	} else {
		check(t, dotdot, j("real"), Same)
	}
}

func TestCompareHardLink(t *testing.T) {
	d := t.TempDir()
	a := touch(t, filepath.Join(d, "a"))
	b := filepath.Join(d, "b")
	if err := os.Link(a, b); err != nil {
		t.Skip("no hard links:", err)
	}
	check(t, a, b, Same)
}

// With an error the relation is Unknown, the zero value: a caller that
// drops the error must not read that the paths are apart.
func TestCompareErrors(t *testing.T) {
	d := t.TempDir()
	file := touch(t, filepath.Join(d, "file"))
	unknown := func(a, b string) {
		t.Helper()
		var zero Relation
		if r, err := Compare(a, b); err == nil || r != zero || r.String() != "unknown" {
			t.Errorf("Compare(%q, %q) = %v, %v; want unknown and an error", a, b, r, err)
		}
	}
	for _, p := range []string{"", filepath.Join(file, "x")} {
		unknown(p, d)
		unknown(d, p)
	}
	loop := filepath.Join(d, "loop")
	symlink(t, loop, loop)
	unknown(loop, d)
	unknown(d, loop)
}

// The case rule of a folder is learnt from a file system that ignores
// case, stood in for here: every name is found whatever its case.
func TestIgnoresCase(t *testing.T) {
	d := t.TempDir()
	full := mkdir(t, filepath.Join(d, "full"))
	touch(t, filepath.Join(full, "entry"))
	empty := mkdir(t, filepath.Join(d, "empty"))
	digits := mkdir(t, filepath.Join(empty, "123"))
	if foldsCase(t, d) {
		t.Skip("this file system ignores case")
	}
	new1, new2 := "New", "new"
	for _, dir := range []string{full, empty, digits} {
		check(t, filepath.Join(dir, new1), filepath.Join(dir, new2), Apart)
	}

	defer func() { lstatName = os.Lstat }()
	lstatName = func(p string) (fs.FileInfo, error) {
		dir, name := filepath.Split(p)
		list, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, e := range list {
			if strings.EqualFold(e.Name(), name) {
				return os.Lstat(dir + e.Name())
			}
		}
		return nil, fs.ErrNotExist
	}
	for _, dir := range []string{full, empty, digits} {
		check(t, filepath.Join(dir, new1), filepath.Join(dir, new2), Same)
		check(t, filepath.Join(dir, "New/x"), filepath.Join(dir, "new"), Inside)
		check(t, filepath.Join(dir, "New"), filepath.Join(dir, "newer"), Apart)
	}
}

// An entry that is deleted while it is asked for says nothing about case.
func TestIgnoresCaseEntryGone(t *testing.T) {
	d := t.TempDir()
	touch(t, filepath.Join(d, "entry"))
	if foldsCase(t, d) {
		t.Skip("this file system ignores case")
	}
	defer func() { lstatName = os.Lstat }()
	lstatName = func(p string) (fs.FileInfo, error) {
		os.Remove(filepath.Join(d, "entry"))
		return os.Lstat(p)
	}
	if folds, ok := probeFolder(d); ok {
		t.Errorf("probeFolder = %v, true; want no answer", folds)
	}
}

func TestIsVolume(t *testing.T) {
	for target, want := range map[string]bool{
		`\\?\Volume{01234567-0000-0000-0000-100000000000}\`:       true,
		`\\?\Volume{01234567-0000-0000-0000-100000000000}`:        true,
		`\\?\Volume{01234567-0000-0000-0000-100000000000}\folder`: false,
		`C:\folder`: false,
		``:          false,
	} {
		if got := isVolume(target); got != want {
			t.Errorf("isVolume(%q) = %v", target, got)
		}
	}
}

// A junction on a network share names a path of the server, which here is
// missing or another folder.
func TestLeadsTo(t *testing.T) {
	d := t.TempDir()
	real, other, gone := mkdir(t, filepath.Join(d, "real")), mkdir(t, filepath.Join(d, "other")), filepath.Join(d, "gone")
	link, dangling := filepath.Join(d, "link"), filepath.Join(d, "dangling")
	symlink(t, real, link)
	symlink(t, gone, dangling)
	for _, c := range []struct {
		link, target string
		want         bool
	}{{link, real, true}, {link, other, false}, {link, gone, false}, {dangling, gone, true}} {
		if got := leadsTo(c.link, c.target); got != c.want {
			t.Errorf("leadsTo(%q, %q) = %v", c.link, c.target, got)
		}
	}
}
