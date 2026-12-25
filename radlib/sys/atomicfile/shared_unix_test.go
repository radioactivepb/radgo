//go:build unix

package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const otherUID = 65534

// sharedLink makes a link of user uid to dest, called "f", in a new folder
// with the mode given, and returns its path.
func sharedLink(t *testing.T, dest string, uid int, mode fs.FileMode) string {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root to make a link of another user")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "f")
	if err := os.Symlink(dest, name); err != nil {
		t.Fatal(err)
	}
	if err := os.Lchown(name, uid, uid); err != nil {
		t.Skip(err)
	}
	return name
}

// In a folder like /tmp, a symbolic link of another user is not followed,
// as os.WriteFile does not on a system with fs.protected_symlinks.
func TestForeignLinkInSharedFolder(t *testing.T) {
	ways := map[string]func(t *testing.T, name string) error{
		"WriteFile": func(t *testing.T, name string) error {
			return WriteFile(name, []byte("new"), &Options{Backup: true})
		},
		"Create": func(t *testing.T, name string) error {
			f, err := Create(name, nil)
			if err == nil {
				f.WriteString("new")
				err = f.Commit()
			}
			return err
		},
		"Rename": func(t *testing.T, name string) error {
			src := filepath.Join(t.TempDir(), "src")
			os.WriteFile(src, []byte("new"), 0o644)
			err := Rename(src, name, nil)
			wantContent(t, src, "new")
			return err
		},
	}
	for how, write := range ways {
		for _, kind := range []string{"direct", "chain", "relative", "dotdot", "dangling"} {
			t.Run(how+"/"+kind, func(t *testing.T) {
				folder := t.TempDir()
				outside := filepath.Join(folder, "outside")
				if kind != "dangling" {
					os.WriteFile(outside, []byte("keep"), 0o600)
				}
				link := sharedLink(t, outside, otherUID, 0o777|fs.ModeSticky)
				name := link
				switch kind {
				case "chain": // the user's own link leads to it
					name = filepath.Join(t.TempDir(), "own")
					os.Symlink(link, name)
				case "relative":
					t.Chdir(filepath.Dir(link))
					name = filepath.Base(link)
				case "dotdot": // cleaned, the path would name another folder
					os.Mkdir(filepath.Join(filepath.Dir(link), "sub"), 0o755)
					via := filepath.Join(t.TempDir(), "via")
					os.Symlink(filepath.Join(filepath.Dir(link), "sub"), via)
					name = via + "/../f"
				}
				err := write(t, name)
				if !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), "link of another user in a shared folder") {
					t.Errorf("err %v, want ErrPermission and the reason", err)
				}
				if kind == "dangling" {
					if _, err := os.Lstat(outside); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("the link's target was made: %v", err)
					}
				} else {
					wantContent(t, outside, "keep")
				}
				if dest, err := os.Readlink(link); err != nil || dest != outside {
					t.Errorf("the link is now %q, %v", dest, err)
				}
				for _, dir := range []string{folder, filepath.Dir(link)} {
					if left, _ := filepath.Glob(filepath.Join(dir, ".*tmp-*")); len(left) != 0 {
						t.Errorf("left behind: %q", left)
					}
				}
			})
		}
	}
}

// The links that fs.protected_symlinks allows are followed as before.
func TestLinksFollowedInSharedFolder(t *testing.T) {
	for _, c := range []struct {
		what        string
		uid, folder int
		mode        fs.FileMode
	}{
		{"own link", 0, 0, 0o777 | fs.ModeSticky},
		{"link of the folder's owner", otherUID, otherUID, 0o777 | fs.ModeSticky},
		{"no sticky bit", otherUID, 0, 0o777},
		{"nobody else may write", otherUID, 0, 0o755 | fs.ModeSticky},
	} {
		outside := filepath.Join(t.TempDir(), "outside")
		os.WriteFile(outside, []byte("old"), 0o600)
		name := sharedLink(t, outside, c.uid, c.mode)
		if err := os.Chown(filepath.Dir(name), c.folder, -1); err != nil {
			t.Skip(err)
		}
		if err := WriteFile(name, []byte("new"), nil); err != nil {
			t.Errorf("%s: %v", c.what, err)
		}
		wantContent(t, outside, "new")
		if fi, err := os.Lstat(name); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
			t.Errorf("%s: the link is gone", c.what)
		}
	}
}
