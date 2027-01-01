package pack

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/archive/squashfs"
)

// TestAppDirFSModes builds an image from an AppDir whose disk modes are
// wrong, as every mode is on Windows (#185): the image must still have the
// package's modes, so the program in an AppImage built there runs.
func TestAppDirFSModes(t *testing.T) {
	root := t.TempDir()
	mk := func(rel string, mode os.FileMode) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(rel), mode); err != nil {
			t.Fatal(err)
		}
		os.Chmod(p, mode)
	}
	mk("usr/bin/notes", 0o666) // what os.Stat says on Windows
	mk("usr/share/applications/n.desktop", 0o600)
	os.Chmod(filepath.Join(root, "usr", "share"), 0o700)
	t.Cleanup(func() { os.Chmod(filepath.Join(root, "usr", "share"), 0o755) })
	hasLink := os.Symlink("usr/bin/notes", filepath.Join(root, "AppRun")) == nil
	if !hasLink && runtime.GOOS != "windows" {
		t.Fatal("symlink failed")
	}

	fsys := appDirFS{os.DirFS(root), root, packMode}
	want := map[string]fs.FileMode{
		".":                                fs.ModeDir | 0o755,
		"usr":                              fs.ModeDir | 0o755,
		"usr/share":                        fs.ModeDir | 0o755,
		"usr/bin/notes":                    0o755,
		"usr/share/applications/n.desktop": 0o644,
	}
	if hasLink {
		want["AppRun"] = fs.ModeSymlink | 0o777
		if tg, err := fsys.ReadLink("AppRun"); err != nil || tg != "usr/bin/notes" {
			t.Errorf("AppRun target %q, %v", tg, err)
		}
	}
	for name, m := range want {
		fi, err := fsys.Lstat(name)
		if name == "." {
			fi, err = fsys.Stat(name)
		}
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode() != m {
			t.Errorf("%s: mode %v, want %v", name, fi.Mode(), m)
		}
	}

	us, err := exec.LookPath("unsquashfs")
	if err != nil {
		t.Skip("unsquashfs not installed")
	}
	img := filepath.Join(t.TempDir(), "img.sqfs")
	f, err := os.Create(img)
	if err != nil {
		t.Fatal(err)
	}
	err = squashfs.Write(f, fsys, nil)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(us, "-lls", img).CombinedOutput()
	if err != nil {
		t.Fatalf("unsquashfs: %v\n%s", err, out)
	}
	perms := map[string]string{}
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Fields(l); len(f) >= 6 && strings.HasPrefix(f[5], "squashfs-root/") {
			perms[strings.TrimPrefix(f[5], "squashfs-root/")] = f[0]
		}
	}
	for name, p := range map[string]string{
		"usr/bin/notes":                    "-rwxr-xr-x",
		"usr/share":                        "drwxr-xr-x",
		"usr/share/applications/n.desktop": "-rw-r--r--",
	} {
		if perms[name] != p {
			t.Errorf("image %s: %q, want %q\n%s", name, perms[name], p, out)
		}
	}
}
