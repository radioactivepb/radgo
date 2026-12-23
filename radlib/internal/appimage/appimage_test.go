package appimage

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"
)

type fakeInfo struct{ mode fs.FileMode }

func (f fakeInfo) Name() string       { return "x" }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return nil }

const mounts = `22 1 0:21 / / rw,relatime shared:1 - ext4 /dev/sda1 rw
88 22 0:50 / /tmp/.mount_PadAbC rw,nosuid,nodev,relatime shared:40 - fuse.Pad.AppImage Pad.AppImage ro,user_id=1000,group_id=1000
89 22 0:51 / /tmp/with\040space rw - fuse.x x ro
90 22 0:52 / /var/home/u/tmp/.mount_PadAbC rw - fuse.x x ro
`

func fake(env map[string]string, exe string, files map[string]fs.FileMode) sys {
	return sys{
		getenv:    func(k string) string { return env[k] },
		exe:       func() (string, error) { return exe, nil },
		mountinfo: func() ([]byte, error) { return []byte(mounts), nil },
		lstat: func(p string) (os.FileInfo, error) {
			if m, ok := files[p]; ok {
				return fakeInfo{m}, nil
			}
			return nil, fs.ErrNotExist
		},
		resolve: func(p string) (string, error) {
			if strings.HasSuffix(p, "/hostlink") {
				return "/x/host", nil
			}
			if strings.HasPrefix(p, "/home/") {
				return "/var" + p, nil
			}
			return p, nil
		},
		goos: "linux",
	}
}

func TestPath(t *testing.T) {
	img := "/home/u/Downloads/Pad.AppImage"
	regular := map[string]fs.FileMode{img: 0o755, "/home/u/link": fs.ModeSymlink | 0o777,
		"/tmp/appimage_extracted_0123abcd": fs.ModeDir | 0o700, "/var/t/appimage_extracted_ff": fs.ModeDir | 0o700,
		"/home/u/t/appimage_extracted_ff":  fs.ModeDir | 0o700,
		"/tmp/appimage_extracted_0badc0de": fs.ModeSymlink | 0o777}
	ex := func(dir string, more ...string) map[string]string {
		m := map[string]string{"APPIMAGE": img, "APPDIR": dir}
		for i := 0; i+1 < len(more); i += 2 {
			m[more[i]] = more[i+1]
		}
		return m
	}
	ok := map[string]string{"APPIMAGE": img, "APPDIR": "/tmp/.mount_PadAbC"}
	tests := []struct {
		name  string
		env   map[string]string
		exe   string
		files map[string]fs.FileMode
		goos  string
		want  bool
	}{
		{"own AppImage", ok, "/tmp/.mount_PadAbC/usr/bin/pad", regular, "", true},
		{"inherited from a terminal AppImage", ok, "/home/u/pad/pad", regular, "", false},
		{"APPDIR not a mount point", map[string]string{"APPIMAGE": img, "APPDIR": "/tmp/fake"}, "/tmp/fake/pad", regular, "", false},
		{"no APPDIR", map[string]string{"APPIMAGE": img}, "/tmp/.mount_PadAbC/pad", regular, "", false},
		{"relative APPIMAGE", map[string]string{"APPIMAGE": "Pad.AppImage", "APPDIR": "/tmp/.mount_PadAbC"}, "/tmp/.mount_PadAbC/pad", regular, "", false},
		{"APPIMAGE missing", ok, "/tmp/.mount_PadAbC/pad", nil, "", false},
		{"APPIMAGE a symlink", map[string]string{"APPIMAGE": "/home/u/link", "APPDIR": "/tmp/.mount_PadAbC"}, "/tmp/.mount_PadAbC/pad", regular, "", false},
		{"APPDIR is /", map[string]string{"APPIMAGE": img, "APPDIR": "/"}, "/usr/bin/pad", regular, "", false},
		{"exe is APPDIR prefix sibling", ok, "/tmp/.mount_PadAbCX/pad", regular, "", false},
		{"escaped mount point", map[string]string{"APPIMAGE": img, "APPDIR": "/tmp/with space"}, "/tmp/with space/pad", regular, "", true},
		{"extract-and-run", ex("/tmp/appimage_extracted_0123abcd"), "/tmp/appimage_extracted_0123abcd/usr/bin/pad", regular, "", true},
		{"extract-and-run with TMPDIR", ex("/var/t/appimage_extracted_ff", "TMPDIR", "/var/t/"), "/var/t/appimage_extracted_ff/pad", regular, "", true},
		{"extracted folder outside TMPDIR", ex("/tmp/appimage_extracted_0123abcd", "TMPDIR", "/var/t"), "/tmp/appimage_extracted_0123abcd/pad", regular, "", false},
		{"extracted folder not hex", ex("/tmp/appimage_extracted_xyz"), "/tmp/appimage_extracted_xyz/pad", map[string]fs.FileMode{img: 0o755, "/tmp/appimage_extracted_xyz": fs.ModeDir | 0o700}, "", false},
		{"extracted folder missing", ex("/tmp/appimage_extracted_abc"), "/tmp/appimage_extracted_abc/pad", regular, "", false},
		{"extracted folder a symlink", ex("/tmp/appimage_extracted_0badc0de"), "/tmp/appimage_extracted_0badc0de/pad", regular, "", false},
		{"inherited from an extracted AppImage", ex("/tmp/appimage_extracted_0123abcd"), "/home/u/pad/pad", regular, "", false},
		{"APPDIR through a link", map[string]string{"APPIMAGE": img, "APPDIR": "/home/u/tmp/.mount_PadAbC"}, "/var/home/u/tmp/.mount_PadAbC/usr/bin/pad", regular, "", true},
		{"APPDIR inside the mount", ex("/tmp/.mount_PadAbC/usr"), "/tmp/.mount_PadAbC/usr/bin/pad", regular, "", true},
		{"APPDIR inside another mount", ex("/tmp/with space/usr"), "/tmp/with space/usr/pad", regular, "", false},
		{"APPDIR inside the extracted folder", ex("/tmp/appimage_extracted_0123abcd/usr"), "/tmp/appimage_extracted_0123abcd/usr/bin/pad", regular, "", true},
		{"APPDIR a link out of the extracted folder", ex("/tmp/appimage_extracted_0123abcd/hostlink"), "/x/host/pad", regular, "", false},
		{"extract-and-run, TMPDIR through a link", ex("/home/u/t/appimage_extracted_ff", "TMPDIR", "/home/u/t"), "/var/home/u/t/appimage_extracted_ff/pad", regular, "", true},
		{"not linux", ok, "/tmp/.mount_PadAbC/pad", regular, "freebsd", false},
	}
	for _, tt := range tests {
		s := fake(tt.env, tt.exe, tt.files)
		if tt.goos != "" {
			s.goos = tt.goos
		}
		p, _, got := s.path()
		if got != tt.want || (got && p != tt.env["APPIMAGE"]) {
			t.Errorf("%s: path() = %q, %v; want %v", tt.name, p, got, tt.want)
		}
	}
}

// TestInside: Executable must not fall back to an executable that is gone
// when the AppImage ends, but must for an inherited $APPDIR.
func TestInside(t *testing.T) {
	env := map[string]string{"APPIMAGE": "/a/moved.AppImage", "APPDIR": "/tmp/.mount_PadAbC"}
	// A program in an unpacked AppDir that stays, started from an
	// AppImage terminal, and one whose TMPDIR changed since.
	img := map[string]fs.FileMode{"/a/T.AppImage": 0o755}
	for dir, want := range map[string]bool{"/opt/pad": false, "/var/t/appimage_extracted_0a": true} {
		e := map[string]string{"APPIMAGE": "/a/T.AppImage", "APPDIR": dir}
		if _, inside, ok := fake(e, dir+"/usr/bin/pad", img).path(); ok || inside != want {
			t.Errorf("%s: inside %v, ok %v; want %v, false", dir, inside, ok, want)
		}
	}
	for exe, want := range map[string]bool{"/tmp/.mount_PadAbC/usr/bin/pad": true, "/usr/bin/pad": false} {
		if _, inside, ok := fake(env, exe, nil).path(); ok || inside != want {
			t.Errorf("%s: inside %v, ok %v; want %v, false", exe, inside, ok, want)
		}
	}
}

func TestPathErrors(t *testing.T) {
	s := fake(map[string]string{"APPIMAGE": "/a/P.AppImage", "APPDIR": "/tmp/.mount_PadAbC"}, "/tmp/.mount_PadAbC/p", map[string]fs.FileMode{"/a/P.AppImage": 0o755})
	s.exe = func() (string, error) { return "", errors.New("no proc") }
	if _, _, ok := s.path(); ok {
		t.Error("exe error: trusted APPIMAGE")
	}
	s = fake(map[string]string{"APPIMAGE": "/a/P.AppImage", "APPDIR": "/tmp/.mount_PadAbC"}, "/tmp/.mount_PadAbC/p", map[string]fs.FileMode{"/a/P.AppImage": 0o755})
	s.mountinfo = func() ([]byte, error) { return nil, errors.New("no proc") }
	if _, _, ok := s.path(); ok {
		t.Error("mountinfo error: trusted APPIMAGE")
	}
}

func TestUnescape(t *testing.T) {
	for in, want := range map[string]string{`a\040b`: "a b", `a\134b`: `a\b`, `a\`: `a\`, `a\04`: `a\04`, `plain`: "plain", `\011x`: "\tx"} {
		if got := unescape(in); got != want {
			t.Errorf("unescape(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRealProcess: the test binary is not an AppImage, whatever the
// environment says.
func TestRealProcess(t *testing.T) {
	t.Setenv("APPIMAGE", "/bin/sh")
	t.Setenv("APPDIR", "/")
	if p, ok := Path(); ok {
		t.Errorf("Path() = %q, true for a test binary", p)
	}
}
