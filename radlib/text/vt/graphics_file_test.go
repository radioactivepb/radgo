//go:build unix

package vt

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.NRGBA{0, 255, 0, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// sendFile transmits an image by naming a file and returns the reply. It
// fails the test if the screen doesn't answer promptly: reading media
// happens on the UI goroutine and must never block.
func sendFile(t *testing.T, s *Screen, rep *[]byte, medium, name string) string {
	t.Helper()
	*rep = nil
	done := make(chan struct{})
	go func() {
		s.Write([]byte("\x1b_Ga=t,f=100,i=5,t=" + medium + ";" + b64(name) + "\x1b\\"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("t=%s %s: Write blocked", medium, name)
	}
	return string(*rep)
}

func TestKittyFileMediaRefusesUnsafePaths(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}
	link := filepath.Join(dir, "link")
	os.Symlink("/dev/zero", link)
	fifoLink := filepath.Join(dir, "fifolink")
	os.Symlink(fifo, fifoLink)

	s, rep := newGfxScreen(20, 10)
	s.SetFileMedia(true)
	for _, path := range []string{
		fifo, fifoLink, link, dir, "/dev/zero", "/dev/tty", "/dev/stdin",
		"/proc/self/status", "/sys/kernel/notes", "relative/path", "", filepath.Join(dir, "missing"),
	} {
		for _, medium := range []string{"f", "t"} {
			got := sendFile(t, s, rep, medium, path)
			if !strings.HasPrefix(got, "\x1b_Gi=5;E") {
				t.Errorf("t=%s %q: reply %q, want an error", medium, path, got)
			}
		}
	}
	for _, name := range []string{"", ".", "..", "a/b", "../etc/passwd"} {
		if got := sendFile(t, s, rep, "s", name); !strings.Contains(got, "EINVAL") {
			t.Errorf("t=s %q: reply %q, want EINVAL", name, got)
		}
	}
}

func TestKittyFileMediaDeletesOnlyDecodedImages(t *testing.T) {
	dir := t.TempDir()
	s, rep := newGfxScreen(20, 10)
	s.SetFileMedia(true)
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }

	// A plain file (t=f) is never removed.
	plain := filepath.Join(dir, "tty-graphics-protocol-plain.png")
	os.WriteFile(plain, pngBytes(t), 0o600)
	if got := sendFile(t, s, rep, "f", plain); !strings.HasSuffix(got, ";OK\x1b\\") {
		t.Fatalf("t=f: reply %q", got)
	}
	if !exists(plain) {
		t.Error("t=f removed the file")
	}

	// A temp file (t=t) made for the protocol is removed once it decoded...
	tmp := filepath.Join(dir, "tty-graphics-protocol-1.png")
	os.WriteFile(tmp, pngBytes(t), 0o600)
	if got := sendFile(t, s, rep, "t", tmp); !strings.HasSuffix(got, ";OK\x1b\\") {
		t.Fatalf("t=t: reply %q", got)
	}
	if exists(tmp) && inTempDir(tmp) {
		t.Error("t=t left the temp file behind")
	}
	// ...but not when it isn't an image, or isn't named for the protocol.
	junk := filepath.Join(dir, "tty-graphics-protocol-junk")
	os.WriteFile(junk, []byte("not a png"), 0o600)
	if got := sendFile(t, s, rep, "t", junk); !strings.Contains(got, "EBADPNG") {
		t.Errorf("junk: reply %q", got)
	}
	other := filepath.Join(dir, "holiday.png")
	os.WriteFile(other, pngBytes(t), 0o600)
	sendFile(t, s, rep, "t", other)
	if !exists(junk) || !exists(other) {
		t.Error("t=t removed a file it had no business removing")
	}
}

func TestKittySharedMemoryDeletedOnlyWhenValid(t *testing.T) {
	// Not the real /dev/shm: nothing is left there if the test stops early.
	old := shmDir
	shmDir = t.TempDir()
	t.Cleanup(func() { shmDir = old })
	s, rep := newGfxScreen(20, 10)
	s.SetFileMedia(true)
	f, err := os.CreateTemp(shmDir, "radterm-test-")
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("some other program's data")
	f.Close()
	name := filepath.Base(f.Name())

	if got := sendFile(t, s, rep, "s", name); !strings.Contains(got, "EBADPNG") {
		t.Errorf("bogus shm: reply %q", got)
	}
	if _, err := os.Stat(f.Name()); err != nil {
		t.Fatal("a shm object that is not an image was removed")
	}

	os.WriteFile(f.Name(), pngBytes(t), 0o600)
	if got := sendFile(t, s, rep, "s", name); !strings.HasSuffix(got, ";OK\x1b\\") {
		t.Errorf("valid shm: reply %q", got)
	}
	if _, err := os.Stat(f.Name()); err == nil {
		t.Error("a consumed shm object was left behind")
	}
}

func TestKittyFileMediaCanBeDisabled(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.png")
	os.WriteFile(p, pngBytes(t), 0o600)
	s, rep := newGfxScreen(20, 10)
	// Off by default.
	if got := sendFile(t, s, rep, "f", p); !strings.Contains(got, "EPERM") {
		t.Errorf("default: reply %q, want EPERM", got)
	}
	s.SetFileMedia(true)
	s.SetFileMedia(false)
	*rep = nil
	if got := sendFile(t, s, rep, "f", p); !strings.Contains(got, "EPERM") {
		t.Errorf("reply %q, want EPERM", got)
	}
	// Direct transmission still works.
	*rep = nil
	s.Write([]byte("\x1b_Ga=t,f=100,i=6;" + base64.StdEncoding.EncodeToString(pngBytes(t)) + "\x1b\\"))
	if got := string(*rep); got != "\x1b_Gi=6;OK\x1b\\" {
		t.Errorf("direct: reply %q", got)
	}
}
