//go:build unix

package atomicfile

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// Another user of a shared folder puts a link in the file's place between
// Create and Commit: the backup must not hold what it points at.
func TestBackupForeignLinkMeanwhile(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to make files of another user")
	}
	dir, secret := t.TempDir(), filepath.Join(t.TempDir(), "secret")
	name := filepath.Join(dir, "f")
	for _, err := range []error{
		os.Chmod(dir, 0o777|fs.ModeSticky),
		os.WriteFile(secret, []byte("secret"), 0o600),
		os.WriteFile(name, []byte("theirs"), 0o644),
		os.Lchown(name, 65534, 65534),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	f, err := Create(name, &Options{Backup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Abort()
	for _, err := range []error{os.Remove(name), os.Symlink(secret, name), os.Lchown(name, 65534, 65534)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	f.Commit()
	if b, _ := os.ReadFile(name + "~"); string(b) == "secret" {
		t.Error("the backup holds what the link points at")
	}
}
