package pack

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// readyAppDir writes an AppDir such as another tool would.
func readyAppDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("an AppDir from elsewhere cannot be packed on Windows")
	}
	dir := filepath.Join(t.TempDir(), "Pad.AppDir")
	for name, f := range map[string]struct {
		data string
		mode os.FileMode
	}{
		"usr/bin/pad":                {"#!/bin/sh\necho hello from pad \"$@\"\n", 0o755},
		"usr/libexec/helper/helper":  {"#!/bin/sh\n", 0o700},
		"usr/lib/libthing.so":        {"lib", 0o600},
		"usr/share/applications/p.d": {"[Desktop Entry]\nType=Application\nName=Pad\nExec=pad\nIcon=org.example.Pad\n", 0o644},
		"org.example.Pad.png":        {"png", 0o664},
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.data), f.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, f.mode); err != nil {
			t.Fatal(err)
		}
	}
	link(t, "usr/bin/pad", filepath.Join(dir, "AppRun"))
	link(t, "usr/share/applications/p.d", filepath.Join(dir, "org.example.Pad.desktop"))
	link(t, "../share/applications", filepath.Join(dir, "usr/lib/apps"))
	return dir
}

func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func TestAppImageFromDir(t *testing.T) {
	dir := readyAppDir(t)
	tmp := t.TempDir()
	rt := fakeRuntime(t, tmp)
	out := filepath.Join(tmp, "Pad.AppImage")
	viaLink := filepath.Join(tmp, "dirlink")
	link(t, dir, viaLink)
	if err := AppImageFromDir(out, viaLink, &AppImageOptions{Runtime: rt, UpdateInfo: "zsync|https://example.org/p.zsync"}); err != nil {
		t.Fatal(err)
	}
	us, err := exec.LookPath("unsquashfs")
	if err != nil {
		t.Skip("unsquashfs not installed")
	}
	st, err := os.Stat(rt)
	if err != nil {
		t.Fatal(err)
	}
	x := filepath.Join(tmp, "x")
	if b, err := exec.Command(us, "-no-progress", "-d", x, "-o", strconv.FormatInt(st.Size(), 10), out).CombinedOutput(); err != nil {
		t.Fatalf("unsquashfs: %v\n%s", err, b)
	}
	// The modes on disk count, as 0755 or 0644.
	for name, want := range map[string]os.FileMode{
		"usr/bin/pad": 0o755, "usr/libexec/helper/helper": 0o755, "usr/lib/libthing.so": 0o644,
		"org.example.Pad.png": 0o644, "usr/libexec": 0o755,
	} {
		if fi, err := os.Lstat(filepath.Join(x, name)); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v, %v, want mode %o", name, fi.Mode(), err, want)
		}
	}
	if got, err := os.Readlink(filepath.Join(x, "AppRun")); err != nil || got != "usr/bin/pad" {
		t.Errorf("AppRun -> %q, %v", got, err)
	}
	// Nothing was added to the folder.
	var n int
	if b, err := exec.Command("find", dir, "-mindepth", "1").Output(); err == nil {
		n = len(bytes.Fields(b))
	}
	if n != 15 {
		t.Errorf("the AppDir has %d entries, want 15", n)
	}
}

func TestAppImageFromDirRefused(t *testing.T) {
	desktop := "[Desktop Entry]\nType=Application\nName=Pad\nExec=pad\nIcon=%\n"
	write := func(t *testing.T, p, s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		want   string
		change func(t *testing.T, dir string)
	}{
		{"AppRun", func(t *testing.T, d string) { os.Remove(filepath.Join(d, "AppRun")) }},
		{"not executable", func(t *testing.T, d string) { os.Chmod(filepath.Join(d, "usr/bin/pad"), 0o644) }},
		{"one desktop entry", func(t *testing.T, d string) { os.Remove(filepath.Join(d, "org.example.Pad.desktop")) }},
		{"one desktop entry", func(t *testing.T, d string) { write(t, filepath.Join(d, "other.desktop"), desktop) }},
		{"no org.example.Pad.png", func(t *testing.T, d string) { os.Remove(filepath.Join(d, "org.example.Pad.png")) }},
		{"Icon must name", func(t *testing.T, d string) {
			write(t, filepath.Join(d, "usr/share/applications/p.d"), strings.Replace(desktop, "%", "/usr/share/pad.png", 1))
		}},
		{"leads out", func(t *testing.T, d string) { link(t, "/usr/bin/env", filepath.Join(d, "usr/env")) }},
		{"leads out", func(t *testing.T, d string) { link(t, "../..", filepath.Join(d, "usr/up")) }},
		// Out and back in by the folder's own name: in the image that
		// name is not there.
		{"leads out", func(t *testing.T, d string) { link(t, "../Pad.AppDir/AppRun", filepath.Join(d, "back")) }},
		// Through a link to a folder, ".." means something else.
		{"leads out", func(t *testing.T, d string) {
			link(t, "usr/lib", filepath.Join(d, "lib"))
			link(t, "lib/../../../x", filepath.Join(d, "through"))
		}},
		{"circle", func(t *testing.T, d string) { link(t, "loop", filepath.Join(d, "loop")) }},
		{"the runtime for EM_X86_64", func(t *testing.T, d string) {
			// An ELF header of an arm64 program.
			hdr := make([]byte, 64)
			copy(hdr, "\x7fELF\x02\x01\x01")
			hdr[16], hdr[18], hdr[20] = 2, 183, 1
			write(t, filepath.Join(d, "usr/bin/pad"), string(hdr))
		}},
	} {
		dir := readyAppDir(t)
		c.change(t, dir)
		tmp := t.TempDir()
		out := filepath.Join(tmp, "Pad.AppImage")
		err := AppImageFromDir(out, dir, &AppImageOptions{Runtime: fakeRuntime(t, tmp)})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("err = %v, want %q", err, c.want)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("%s: an image was written", c.want)
		}
	}
	dir := readyAppDir(t)
	err := AppImageFromDir(filepath.Join(dir, "usr/Pad.AppImage"), dir, &AppImageOptions{Runtime: fakeRuntime(t, t.TempDir())})
	if err == nil || !strings.Contains(err.Error(), "inside its AppDir") {
		t.Errorf("output inside the folder: %v", err)
	}
}

// An image is not written into its own folder, also when both are named
// from a folder reached through a link.
func TestAppImageFromDirInsideThroughLink(t *testing.T) {
	dir := readyAppDir(t)
	rt := fakeRuntime(t, t.TempDir())
	via := filepath.Join(t.TempDir(), "via")
	link(t, filepath.Dir(dir), via)
	t.Chdir(via) // sets PWD, which os.Getwd prefers
	err := AppImageFromDir("Pad.AppDir/usr/Pad.AppImage", "Pad.AppDir", &AppImageOptions{Runtime: rt})
	if err == nil || !strings.Contains(err.Error(), "inside its AppDir") {
		t.Errorf("err = %v", err)
	}
}
