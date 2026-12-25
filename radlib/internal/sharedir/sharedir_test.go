//go:build unix

package sharedir

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestForeign(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to make links of other users")
	}
	const other, third = 65534, 65533
	for _, c := range []struct {
		mode             fs.FileMode
		folderUID, owner int
		want             bool
	}{
		{0o777 | fs.ModeSticky, 0, other, true},
		{0o777 | fs.ModeSticky, third, other, true},
		{0o777 | fs.ModeSticky, other, other, false},
		{0o777 | fs.ModeSticky, third, 0, false},
		{0o777, 0, other, false},
		{0o755 | fs.ModeSticky, 0, other, false},
	} {
		dir := t.TempDir()
		link := filepath.Join(dir, "l")
		// What it points at is root's own, which must not matter.
		if err := os.Symlink("/", link); err != nil {
			t.Fatal(err)
		}
		if err := os.Lchown(link, c.owner, -1); err != nil {
			t.Skip(err)
		}
		if err := os.Chown(dir, c.folderUID, -1); err != nil {
			t.Skip(err)
		}
		if err := os.Chmod(dir, c.mode); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Lstat(link)
		if err != nil {
			t.Fatal(err)
		}
		if got := Foreign(dir, fi); got != c.want {
			t.Errorf("folder %v of %d, link of %d: %v, want %v", c.mode, c.folderUID, c.owner, got, c.want)
		}
		if got, want := Is(dir), c.mode&fs.ModeSticky != 0 && c.mode&0o022 != 0; got != want {
			t.Errorf("Is with %v: %v", c.mode, got)
		}
	}
}
