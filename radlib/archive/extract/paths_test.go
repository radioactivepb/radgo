package extract

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func paxTar(t *testing.T, es ...entry) *bytes.Reader {
	t.Helper()
	b, ok := fuzzTar(es)
	if !ok {
		t.Fatal("cannot write the tar")
	}
	return bytes.NewReader(b)
}

// The work for one entry grows with the depth of its path, so the depth
// has a limit, for every kind of entry.
func TestDepthLimit(t *testing.T) {
	deep := func(n int) string { return strings.Repeat("a/", n-1) + "f" }
	for _, typ := range []byte{tar.TypeReg, tar.TypeDir, tar.TypeSymlink} {
		dst := t.TempDir()
		opt := &Options{Symlinks: true, MaxFiles: -1}
		err := Reader(dst, paxTar(t, entry{name: deep(maxDepth + 1), link: "x", typ: typ}), "x.tar", opt)
		if !errors.Is(err, ErrTooMany) {
			t.Errorf("type %c, %d names: got %v, want ErrTooMany", typ, maxDepth+1, err)
		}
		if ents, _ := os.ReadDir(dst); len(ents) != 0 {
			t.Errorf("type %c: made %v", typ, ents)
		}
	}
	if err := Reader(t.TempDir(), paxTar(t, entry{name: deep(maxDepth), typ: tar.TypeReg}), "x.tar", nil); err != nil {
		t.Errorf("%d names: %v", maxDepth, err)
	}
}

// Directories that no entry names have a count of their own.
func TestImpliedDirsLimit(t *testing.T) {
	old := defaultMaxFiles
	t.Cleanup(func() { defaultMaxFiles = old })
	defaultMaxFiles = 10
	files := func(n int) (es []entry) { // n directories, each implied by one file
		for i := range n {
			es = append(es, entry{name: strings.Repeat("a/", i+1) + "f", typ: tar.TypeReg})
		}
		return es
	}
	one := func(n int) []entry {
		return []entry{{name: strings.Repeat("a/", n) + "f", typ: tar.TypeReg}}
	}
	dirs := func(n int) (es []entry) {
		for i := range n {
			es = append(es, entry{name: strings.Repeat("a/", i+1), typ: tar.TypeDir})
		}
		return es
	}
	for _, c := range []struct {
		name string
		es   []entry
		max  int
		want error
	}{
		{"10 of one file", one(10), 1, nil},
		{"11 of one file", one(11), 1, ErrTooMany},
		{"11, MaxFiles above the default", one(11), 11, nil},
		{"12 of 12 files", files(12), 12, nil},
		{"11, no limit", one(11), -1, nil},
		{"named directories", dirs(12), 12, nil},
	} {
		if err := Reader(t.TempDir(), paxTar(t, c.es...), "x.tar", &Options{MaxFiles: c.max}); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

// A symlink is made by its path while its parents are checked through
// the os.Root, so names that the two can read differently are refused.
func TestSymlinkWindowsNames(t *testing.T) {
	testutil.NeedSymlinks(t)
	old := windowsNames
	t.Cleanup(func() { windowsNames = old })
	windowsNames = true
	for _, e := range []entry{
		{name: "d.", link: "x"}, {name: "d./l", link: "x"}, {name: "d /l", link: "x"}, {name: "a/l ", link: "x"},
		{name: "l", link: "x."}, {name: "l", link: "d./x"}, {name: "a/l", link: "../d /x"},
	} {
		e.typ = tar.TypeSymlink
		dst := t.TempDir()
		if err := Reader(dst, paxTar(t, e), "x.tar", &Options{Symlinks: true}); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("%q -> %q: got %v, want ErrUnsafePath", e.name, e.link, err)
		}
		if ents, _ := os.ReadDir(dst); len(ents) != 0 {
			t.Errorf("%q -> %q: made %v", e.name, e.link, ents)
		}
	}
	dst := t.TempDir()
	err := Reader(dst, paxTar(t,
		entry{name: "a/b/l", link: "../../c/x", typ: tar.TypeSymlink},
		entry{name: "here", link: ".", typ: tar.TypeSymlink},
		entry{name: "f.", body: "x", typ: tar.TypeReg}, // files are written through the os.Root
	), "x.tar", &Options{Symlinks: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(filepath.Join(dst, "a", "b", "l")); err != nil || filepath.ToSlash(got) != "../../c/x" {
		t.Errorf("a/b/l -> %q, %v", got, err)
	}
}
