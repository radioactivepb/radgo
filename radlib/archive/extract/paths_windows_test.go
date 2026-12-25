package extract

import (
	"archive/tar"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// In a path that starts with \\?\ Windows keeps the dot at the end of a
// name, which os.Root drops: "d." and "d" are two names there, and a
// check of one says nothing about the other.
func TestExtendedPathSymlink(t *testing.T) {
	testutil.NeedSymlinks(t)
	for _, prefix := range []string{"", `\\?\`} {
		dst := prefix + filepath.Join(t.TempDir(), "dst")
		err := Reader(dst, paxTar(t,
			entry{name: "d.", link: ".", typ: tar.TypeSymlink},
			entry{name: "d./x", link: "..", typ: tar.TypeSymlink},
		), "x.tar", &Options{Symlinks: true})
		if !errors.Is(err, ErrUnsafePath) {
			t.Errorf("prefix %q: got %v, want ErrUnsafePath", prefix, err)
		}
		if target, err := os.Readlink(filepath.Join(dst, "x")); err == nil {
			t.Errorf("prefix %q: a link to %q was made", prefix, target)
		}
	}
}
