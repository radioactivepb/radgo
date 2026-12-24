//go:build unix

package vt

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// t=s takes a name with one leading slash, as shm_open does, under the same
// rules as without it (#379).
func TestKittySharedMemoryLeadingSlash(t *testing.T) {
	old := shmDir
	top := t.TempDir()
	shmDir = filepath.Join(top, "shm")
	t.Cleanup(func() { shmDir = old })
	if err := os.MkdirAll(filepath.Join(shmDir, "a"), 0o700); err != nil {
		t.Fatal(err)
	}
	pix := []byte{1, 2, 3, 255}
	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(shmDir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := os.Symlink(write("../target", pix), filepath.Join(shmDir, "link")); err != nil {
		t.Fatal(err)
	}
	write("a/b", pix)
	write("sem.app", pix)
	s, rep := newGfxScreen(20, 10)
	s.SetFileMedia(true)
	send := func(name, more string) string {
		*rep = nil
		feed(s, "\x1b_Ga=t,i=1,t=s,f=32,s=1,v=1"+more+";"+b64(name)+"\x1b\\")
		return string(*rep)
	}
	for _, name := range []string{"obj", "/obj"} {
		for _, more := range []string{"", ",m=1"} {
			p := write("obj", pix)
			if got := send(name, more); got != "\x1b_Gi=1;OK\x1b\\" || s.gfx.pending != nil {
				t.Errorf("%q%s: reply %q", name, more, got)
			}
			if _, err := os.Stat(p); err == nil {
				t.Errorf("%q%s: the object is still there", name, more)
			}
		}
		// Not the size of the picture: another program's (#358).
		p := write("obj", bytes.Repeat(pix, 10))
		if got := send(name, ""); !strings.Contains(got, ";OK") {
			t.Errorf("%q, larger: reply %q", name, got)
		}
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%q: removed an object larger than the picture", name)
		}
	}
	for name, want := range map[string]string{
		"": "EINVAL", "/": "EINVAL", "//": "EINVAL", "/.": "EINVAL", "/..": "EINVAL",
		"//obj": "EINVAL", "/../target": "EINVAL", "/a/b": "EINVAL", "a/b": "EINVAL", "/obj/": "EINVAL",
		"sem.app": "EINVAL", "/sem.app": "EINVAL", "//sem.app": "EINVAL",
		"link": "EBADF", "/link": "EBADF",
	} {
		if got := send(name, ""); !strings.HasPrefix(got, "\x1b_Gi=1;"+want+":") {
			t.Errorf("%q: reply %q, want %s", name, got, want)
		}
	}
	for _, name := range []string{"obj", "a/b", "sem.app", "link", "../target"} {
		if _, err := os.Stat(filepath.Join(shmDir, name)); err != nil {
			t.Errorf("%s was removed", name)
		}
	}
}

// An image in a file or object has no chunks to wait for: each command with
// m=1 is a whole one, as mpv sends its frames (#379).
func TestKittyFileMediaIgnoresMore(t *testing.T) {
	old := shmDir
	shmDir = t.TempDir()
	t.Cleanup(func() { shmDir = old })
	name := filepath.Join(shmDir, "obj")
	s, rep := newGfxScreen(20, 10)
	s.SetFileMedia(true)
	for i := range 3 {
		for _, m := range []string{"f", "t", "s"} {
			if err := os.WriteFile(name, []byte{byte(i), 0, 0, 255}, 0o600); err != nil {
				t.Fatal(err)
			}
			arg := name
			if m == "s" {
				arg = "/obj"
			}
			*rep = nil
			feed(s, "\x1b[H\x1b_Ga=T,i=1,f=32,s=1,v=1,C=1,m=1,t="+m+";"+b64(arg)+"\x1b\\")
			v := s.Images(0)
			if string(*rep) != "\x1b_Gi=1;OK\x1b\\" || len(v) != 1 || v[0].Image.Pix.Pix[0] != byte(i) {
				t.Errorf("t=%s, frame %d: reply %q, %d images", m, i, *rep, len(v))
			}
		}
	}
	*rep = nil
	feed(s, "\x1b_Ga=f,i=1,f=32,s=1,v=1,m=1,t=f;"+b64(name)+"\x1b\\")
	if !strings.Contains(string(*rep), "EBADF") || s.gfx.pending != nil {
		t.Errorf("a frame from a missing file: reply %q", *rep)
	}
}

// What goes wrong with a named file or object gets one reply, whatever it
// is, so the program can't tell which exist or how large they are (#379).
func TestKittyFileMediaOneError(t *testing.T) {
	old := shmDir
	shmDir = t.TempDir()
	t.Cleanup(func() { shmDir = old })
	os.Mkdir(filepath.Join(shmDir, "dir"), 0o700)
	os.WriteFile(filepath.Join(shmDir, "empty"), nil, 0o600)
	os.WriteFile(filepath.Join(shmDir, "text"), []byte("short"), 0o600)
	os.WriteFile(filepath.Join(shmDir, "secret"), []byte("short"), 0)
	os.Symlink("loop", filepath.Join(shmDir, "loop"))
	// A PNG cut short.
	png := pngBytes(t)
	os.WriteFile(filepath.Join(shmDir, "cut"), png[:len(png)-20], 0o600)
	const want = "\x1b_Gi=5;EBADF:failed to read image file\x1b\\"
	s, rep := newGfxScreen(20, 10)
	s.SetFileMedia(true)
	names := []string{"missing", "dir", "empty", "text", "secret", "loop", "cut", strings.Repeat("x", 300)}
	for _, m := range []string{"f", "t", "s"} {
		for _, ctrl := range []string{"f=100", "f=32,s=9,v=9", "f=24,s=9,v=9", "f=100,o=z", "f=32,s=9,v=9,o=z", "f=32,s=9,v=9,O=99", "f=100,S=3"} {
			paths := []string{"/proc/self/status", "/proc/none", "/dev/zero", "/dev/none"}
			if m == "s" {
				paths = nil
			}
			for _, n := range names {
				if m == "s" {
					paths = append(paths, "/"+n)
				} else {
					paths = append(paths, filepath.Join(shmDir, n))
				}
			}
			for _, p := range paths {
				*rep = nil
				feed(s, fmt.Sprintf("\x1b_Ga=q,i=5,t=%s,%s;%s\x1b\\", m, ctrl, b64(p)))
				if got := string(*rep); got != want {
					t.Errorf("t=%s,%s %.60s: reply %q", m, ctrl, p, got)
				}
			}
		}
		// What is wrong with the command itself is said, and said alike
		// for a file that is there and one that is not.
		for ctrl, want := range map[string]string{"f=32": "EINVAL", "f=32,o=z": "EINVAL", "f=8": "EINVAL", "f=24,s=9999,v=9999": "EFBIG"} {
			var got [2]string
			for i, n := range []string{"text", "missing"} {
				p := "/" + n
				if m != "s" {
					p = filepath.Join(shmDir, n)
				}
				*rep = nil
				feed(s, fmt.Sprintf("\x1b_Ga=q,i=5,t=%s,%s;%s\x1b\\", m, ctrl, b64(p)))
				got[i] = string(*rep)
			}
			if got[0] != got[1] || !strings.Contains(got[0], want) {
				t.Errorf("t=%s,%s: replies %q, want %s", m, ctrl, got, want)
			}
		}
	}
}
