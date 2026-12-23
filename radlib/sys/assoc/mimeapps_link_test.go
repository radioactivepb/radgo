//go:build unix && !darwin

package assoc

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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
		"link":          {[]string{"../dot/mimeapps.list"}, "dot/mimeapps.list", false},
		"chain":         {[]string{"second", "../dot/mimeapps.list"}, "dot/mimeapps.list", false},
		"dangling":      {[]string{"../dot/mimeapps.list"}, "dot/mimeapps.list", true},
		"dangling deep": {[]string{"second", "../dot/none/mimeapps.list"}, "dot/none/mimeapps.list", true},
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
			if err := RegisterContext(ctx, mimeappsApp, mimeappsTypes); err == nil {
				t.Error("no error")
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
	if err := UnregisterContext(ctx, mimeappsApp); err == nil {
		t.Error("no error")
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
