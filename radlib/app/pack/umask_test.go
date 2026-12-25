//go:build unix

package pack

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestModesIgnoreUmask checks that a package built under a strict umask
// gets the usual permissions, not files only their owner can read.
func TestModesIgnoreUmask(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	dir := t.TempDir()
	exe := filepath.Join(dir, "notes")
	os.WriteFile(exe, []byte("binary"), 0o700)
	a := linuxApp(t, dir, exe)
	a.Icons = a.Icons[1:] // .icns has no 48-pixel size
	a.Resources = map[string]string{"sub/readme.txt": exe}
	bundle, err := a.Bundle(dir)
	if err != nil {
		t.Fatal(err)
	}
	appdir, err := a.AppDir(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	flatpak := filepath.Join(dir, "flatpak")
	os.Mkdir(flatpak, 0o755)
	if _, err := a.Flatpak(flatpak, nil); err != nil {
		t.Fatal(err)
	}
	programs := map[string]bool{
		filepath.Join(bundle, "Contents/MacOS/notes"): true,
		filepath.Join(appdir, "usr/bin/notes"):        true,
		filepath.Join(appdir, "AppRun"):               true,
		filepath.Join(flatpak, "app/bin/notes"):       true,
	}
	for _, root := range []string{bundle, appdir, filepath.Join(flatpak, "app")} {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				t.Fatal(err)
			}
			info, _ := os.Lstat(p)
			want := fs.FileMode(0o644)
			switch {
			case info.Mode()&fs.ModeSymlink != 0:
				return nil
			case d.IsDir() || programs[p]:
				want = 0o755
			}
			if info.Mode().Perm() != want {
				t.Errorf("%s: mode %v, want %v", p, info.Mode().Perm(), want)
			}
			return nil
		})
	}
	if info, _ := os.Stat(filepath.Join(flatpak, "org.example.Notes.json")); info.Mode().Perm() != 0o644 {
		t.Errorf("manifest mode %v", info.Mode().Perm())
	}
}
