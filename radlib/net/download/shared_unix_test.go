//go:build unix

package download

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// downloadForeign gives name, itself and not what it links to, to another
// user, and makes its folder one like /tmp.
func downloadForeign(t *testing.T, name string) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root to make a file of another user")
	}
	if err := os.Chmod(filepath.Dir(name), 0o777|fs.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := os.Lchown(name, 65534, 65534); err != nil {
		t.Skip(err)
	}
}

// A link that another user puts at the target in a shared folder is not
// followed, whether it is there before or comes during the download.
func TestDownloadForeignLink(t *testing.T) {
	for _, during := range []bool{false, true} {
		dir := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside")
		os.WriteFile(outside, []byte("keep"), 0o600)
		name := filepath.Join(dir, "f.txt")
		plant := func() {
			downloadSymlink(t, outside, name)
			downloadForeign(t, name)
		}
		part := name + PartSuffix
		if !during {
			plant()
			plant = func() {}
			part = dir
		} else if os.Geteuid() != 0 {
			t.Skip("needs root to make a file of another user")
		}
		u := downloadDuring(t, part, plant)
		if _, err := File(context.Background(), u, name, nil); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("during %v: err %v, want ErrPermission", during, err)
		}
		downloadWant(t, outside, []byte("keep"))
	}
}

// Another user's ".part" or ".part.meta" file in a shared folder is not
// used.
func TestDownloadForeignPart(t *testing.T) {
	u := downloadStart(t, &downloadServer{data: []byte("tool\n"), disposition: "attachment; filename=f.bin"})
	for _, suffix := range []string{PartSuffix, MetaSuffix} {
		dir := t.TempDir()
		name := filepath.Join(dir, "f.bin")
		os.WriteFile(name+suffix, nil, 0o666)
		downloadForeign(t, name+suffix)
		if _, err := File(context.Background(), u, name, nil); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("%s: err %v, want ErrPermission", suffix, err)
		}
		res, err := ToDir(context.Background(), u, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		downloadOnly(t, dir, "f (1).bin", "f.bin"+suffix)
		if fi, err := os.Stat(res.Name); err != nil {
			t.Error(err)
		} else if uid, _, _ := ownerAndLinks(fi); uid != os.Geteuid() {
			t.Errorf("the file belongs to user %d", uid)
		}
	}
}

// A ".part" file that is a hard link is not written through.
func TestDownloadLinkedPart(t *testing.T) {
	u := downloadStart(t, &downloadServer{data: []byte("tool\n"), disposition: "attachment; filename=f.bin"})
	dir := t.TempDir()
	keep := filepath.Join(dir, "keep")
	os.WriteFile(keep, []byte("precious"), 0o644)
	name := filepath.Join(dir, "f.bin")
	if err := os.Link(keep, name+PartSuffix); err != nil {
		t.Skip(err)
	}
	if _, err := ToDir(context.Background(), u, dir, nil); err != nil {
		t.Fatal(err)
	}
	downloadWant(t, keep, []byte("precious"))
	downloadOnly(t, dir, "f (1).bin", "f.bin"+PartSuffix, "keep")
	if _, err := File(context.Background(), u, name, nil); err != nil {
		t.Fatal(err)
	}
	downloadWant(t, keep, []byte("precious"))
	downloadWant(t, name, []byte("tool\n"))
	downloadOnly(t, dir, "f (1).bin", "f.bin", "keep")
}
