//go:build unix && !darwin

package assoc

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A mimeapps.list that is a link (dotfiles) is edited where it points:
// the links stay, and the file keeps its mode.
func TestMimeappsLink(t *testing.T) {
	const before = "[Default Applications]\nimage/png=a.desktop\n"
	for name, c := range map[string]struct {
		chain    []string // link targets after mimeapps.list, relative to its folder
		file     string   // the file at the end, relative to the home
		dangling bool
	}{
		"link":     {[]string{"../dot/mimeapps.list"}, "dot/mimeapps.list", false},
		"chain":    {[]string{"second", "../dot/mimeapps.list"}, "dot/mimeapps.list", false},
		"dangling": {[]string{"../dot/mimeapps.list"}, "dot/mimeapps.list", true},
	} {
		t.Run(name, func(t *testing.T) {
			path := mimeappsHome(t)
			home := os.Getenv("HOME")
			file := filepath.Join(home, c.file)
			if err := os.MkdirAll(filepath.Join(home, "dot"), 0o755); err != nil {
				t.Fatal(err)
			}
			if !c.dangling {
				if err := os.WriteFile(file, []byte(before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			links := []string{path}
			for _, to := range c.chain {
				last := links[len(links)-1]
				if err := os.Symlink(to, last); err != nil {
					t.Fatal(err)
				}
				links = append(links, filepath.Join(filepath.Dir(last), to))
			}
			checkLinks := func() {
				t.Helper()
				for i, to := range c.chain {
					if got, err := os.Readlink(links[i]); err != nil || got != to {
						t.Errorf("link %s: %q, %v", links[i], got, err)
					}
				}
			}
			ctx := context.Background()
			if err := RegisterContext(ctx, mimeappsApp, mimeappsTypes); err != nil {
				t.Fatal(err)
			}
			checkLinks()
			if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), "org.example.Pad.desktop") {
				t.Errorf("not written through the link: %q %v", b, err)
			}
			if err := UnregisterContext(ctx, mimeappsApp); err != nil {
				t.Fatal(err)
			}
			checkLinks()
			b, err := os.ReadFile(file)
			if c.dangling {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("file left: %q %v", b, err)
				}
				return
			}
			if err != nil || string(b) != before {
				t.Errorf("got %q %v", b, err)
			}
			if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
				t.Errorf("mode = %v", fi.Mode())
			}
		})
	}
}

// A file radlib created that the user then moved behind a link is theirs:
// removal empties it but deletes neither.
func TestMimeappsMovedBehindLink(t *testing.T) {
	path := mimeappsHome(t)
	ctx := context.Background()
	if err := RegisterContext(ctx, mimeappsApp, mimeappsTypes); err != nil {
		t.Fatal(err)
	}
	file := path + ".mine"
	if err := os.Rename(path, file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, path); err != nil {
		t.Fatal(err)
	}
	if err := UnregisterContext(ctx, mimeappsApp); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("link gone: %v", err)
	}
	if b, err := os.ReadFile(file); err != nil || len(b) != 0 {
		t.Errorf("got %q %v", b, err)
	}
}

// Links that cannot be written are an error and stay, and removal still
// takes the desktop file away.
func TestMimeappsBadLink(t *testing.T) {
	ctx := context.Background()
	for name, to := range map[string]string{"loop": "mimeapps.list", "folder": ".", "device": os.DevNull} {
		t.Run(name, func(t *testing.T) {
			path := mimeappsHome(t)
			if err := os.Symlink(to, path); err != nil {
				t.Fatal(err)
			}
			if err := RegisterContext(ctx, mimeappsApp, mimeappsTypes); !errors.Is(err, ErrDefaults) {
				t.Errorf("RegisterContext = %v", err)
			}
			if got, err := os.Readlink(path); err != nil || got != to {
				t.Errorf("link: %q %v", got, err)
			}
		})
	}
	path := mimeappsHome(t)
	if err := RegisterContext(ctx, mimeappsApp, mimeappsTypes); err != nil {
		t.Fatal(err)
	}
	os.Remove(path)
	os.Symlink("mimeapps.list", path)
	if err := UnregisterContext(ctx, mimeappsApp); !errors.Is(err, ErrDefaults) {
		t.Errorf("UnregisterContext = %v", err)
	}
	desktop := filepath.Join(os.Getenv("XDG_DATA_HOME"), "applications", "org.example.Pad.desktop")
	if _, err := os.Stat(desktop); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("desktop file left: %v", err)
	}
}

// A chmod that fails (some file systems refuse it) fails the write only
// when the new file would be more open than the old one, and the
// temporary file is never more open than the old one before it.
func TestWriteFileChmod(t *testing.T) {
	old := chmod
	defer func() { chmod = old }()
	for name, c := range map[string]struct {
		mode, left os.FileMode // of the old file; of the temporary file when chmod fails, 0 as made
		fail       bool
	}{
		"private":          {0o600, 0, false},
		"public":           {0o644, 0, false},
		"ignores modes":    {0o600, 0o644, true},
		"stricter than it": {0o644, 0o600, false},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f")
			if err := os.WriteFile(path, []byte("old"), c.mode); err != nil {
				t.Fatal(err)
			}
			chmod = func(f *os.File, m os.FileMode) error {
				fi, err := f.Stat()
				if err != nil || fi.Mode().Perm()&^c.mode != 0 {
					t.Errorf("temporary file before chmod: %v %v", fi.Mode(), err)
				}
				if c.left != 0 {
					f.Chmod(c.left)
				}
				return errors.New("refused")
			}
			err := writeFile(path, []byte("new"))
			b, _ := os.ReadFile(path)
			want := "new"
			if c.fail {
				want = "old"
			}
			if (err != nil) != c.fail || string(b) != want {
				t.Errorf("got %q, %v", b, err)
			}
			if m, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".f.tmp-*")); len(m) != 0 {
				t.Errorf("left: %v", m)
			}
		})
	}
}

// A link into a folder that is not there makes no folders: its disk may
// not be mounted.
func TestMimeappsLinkMissingFolder(t *testing.T) {
	path := mimeappsHome(t)
	home := os.Getenv("HOME")
	if err := os.Symlink("../mnt/dot/mimeapps.list", path); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := RegisterContext(ctx, mimeappsApp, mimeappsTypes); !errors.Is(err, ErrDefaults) {
		t.Errorf("RegisterContext = %v", err)
	}
	if err := UnregisterContext(ctx, mimeappsApp); err != nil {
		t.Errorf("UnregisterContext = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "mnt")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("folder made: %v", err)
	}
	if _, err := os.Readlink(path); err != nil {
		t.Error(err)
	}
}

// A linked list that must not be written: the rest is registered and
// removed, the list and the link stay, and there is no error when the
// list makes the program the default already.
func TestMimeappsLinkReadOnly(t *testing.T) {
	for name, c := range map[string]struct {
		file, dir os.FileMode
		list      string
		root      bool // refused to root as well
		already   bool
	}{
		"file":    {0o444, 0o755, "[Default Applications]\ntext/plain=ed.desktop\n", true, false},
		"folder":  {0o644, 0o555, "[Default Applications]\ntext/plain=ed.desktop\n", false, false},
		"already": {0o444, 0o555, "[Default Applications]\ntext/plain=org.example.Pad.desktop\napplication/x-pad=org.example.Pad.desktop\nx-scheme-handler/pad=org.example.Pad.desktop\n", true, true},
	} {
		t.Run(name, func(t *testing.T) {
			if !c.root && os.Geteuid() == 0 {
				t.Skip("root may write there")
			}
			path := mimeappsHome(t)
			store := filepath.Join(os.Getenv("HOME"), "store")
			file := filepath.Join(store, "list")
			os.Mkdir(store, 0o755)
			if err := os.WriteFile(file, []byte(c.list), c.file); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(file, path); err != nil {
				t.Fatal(err)
			}
			os.Chmod(store, c.dir)
			t.Cleanup(func() { os.Chmod(store, 0o755) })
			ctx := context.Background()
			err := RegisterContext(ctx, mimeappsApp, mimeappsTypes)
			if c.already && err != nil || !c.already && !errors.Is(err, ErrDefaults) {
				t.Errorf("RegisterContext = %v", err)
			}
			desktop := filepath.Join(os.Getenv("XDG_DATA_HOME"), "applications", "org.example.Pad.desktop")
			if _, err := os.Stat(desktop); err != nil {
				t.Error(err)
			}
			// Only a list that names the program is a problem for removal.
			err = UnregisterContext(ctx, mimeappsApp)
			if !c.already && err != nil || c.already && !errors.Is(err, ErrDefaults) {
				t.Errorf("UnregisterContext = %v", err)
			}
			if _, err := os.Stat(desktop); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("desktop file left: %v", err)
			}
			if b, err := os.ReadFile(file); err != nil || string(b) != c.list {
				t.Errorf("list: %q %v", b, err)
			}
			if to, err := os.Readlink(path); err != nil || to != file {
				t.Errorf("link: %q %v", to, err)
			}
		})
	}
}

// Root leaves a user's file to the user, or does not write it.
func TestWriteFileOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, 1234, 2345); err != nil {
		t.Skip(err)
	}
	check := func(want string) {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Errorf("got %q, %v", b, err)
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st := fi.Sys().(*syscall.Stat_t); st.Uid != 1234 || st.Gid != 2345 || fi.Mode().Perm() != 0o600 {
			t.Errorf("owner %d:%d, mode %v", st.Uid, st.Gid, fi.Mode())
		}
	}
	if err := writeFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	check("new")
	old := chown
	defer func() { chown = old }()
	chown = func(*os.File, int, int) error { return errors.New("refused") }
	if err := writeFile(path, []byte("newer")); err == nil {
		t.Error("no error")
	}
	check("new")
}
