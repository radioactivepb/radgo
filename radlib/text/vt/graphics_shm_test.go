//go:build unix

package vt

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// t=s removes the object of the picture it was made for, and no other
// program's (#358).
func TestKittySharedMemoryRemovesOnlyItsOwn(t *testing.T) {
	old := shmDir
	shmDir = t.TempDir()
	t.Cleanup(func() { shmDir = old })
	page := os.Getpagesize()
	name := filepath.Join(shmDir, "object")
	pad := func(b []byte, n int) []byte { return append(bytes.Clone(b), make([]byte, n-len(b))...) }

	pix := bytes.Repeat([]byte{200, 100, 50, 255}, 30*20)
	png := pngBytes(t)
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	zw.Write(pix)
	zw.Close()
	z := zb.Bytes()
	const (
		raw = "f=32,s=30,v=20"
		one = "f=32,s=1,v=1"
	)
	junk := bytes.Repeat([]byte("data"), 1250)
	for _, tc := range []struct {
		name, ctrl string
		data       []byte
		removed    bool
	}{
		{"pixels", raw, pix, true},
		{"rgb pixels", "f=24,s=40,v=20", pix, true},
		{"pixels, page", raw, pad(pix, page), true},
		{"pixels, page, size", raw + fmt.Sprintf(",S=%d", len(pix)), pad(pix, page), true},
		{"png", "f=100", png, true},
		{"png, page", "f=100", pad(png, page), true},
		{"png, page, size", fmt.Sprintf("f=100,S=%d", len(png)), pad(png, page), true},
		{"zlib", raw + ",o=z", z, true},
		{"zlib, page", raw + ",o=z", pad(z, page), true},

		{"one pixel of 5000 bytes", one, junk, false},
		{"one pixel of a page", one, bytes.Repeat([]byte("data"), page/4), false},
		{"one pixel of a small object", one, junk[:40], false},
		{"one pixel of a small object, size", one + ",S=4", junk[:40], false},
		{"the last pixel", one + ",O=4996", junk, false},
		{"zeros, not a page", one, make([]byte, 100), false},
		{"zeros, two pages", one, make([]byte, 2*page), false},
		{"png and more", "f=100", append(bytes.Clone(png), "more"...), false},
		{"zlib and more", raw + ",o=z", append(bytes.Clone(z), "more"...), false},
		{"png and more, page", "f=100", pad(append(bytes.Clone(png), "more"...), page), false},
		{"zlib and more, page", raw + ",o=z", pad(append(bytes.Clone(z), "more"...), page), false},
	} {
		if err := os.WriteFile(name, tc.data, 0o600); err != nil {
			t.Fatal(err)
		}
		s, rep := newGfxScreen(20, 10)
		s.SetFileMedia(true)
		feed(s, "\x1b_Ga=t,i=1,t=s,"+tc.ctrl+";"+b64("object")+"\x1b\\")
		if !strings.Contains(string(*rep), ";OK") {
			t.Errorf("%s: reply %q", tc.name, *rep)
		}
		if _, err := os.Stat(name); (err != nil) != tc.removed {
			t.Errorf("%s: removed %v, want %v", tc.name, err != nil, tc.removed)
		}
	}

	// A named semaphore of glibc has the size of 8 x 1 pixels.
	sem := filepath.Join(shmDir, "sem.app")
	if err := os.WriteFile(sem, make([]byte, 32), 0o600); err != nil {
		t.Fatal(err)
	}
	s, rep := newGfxScreen(20, 10)
	s.SetFileMedia(true)
	feed(s, "\x1b_Ga=q,i=1,t=s,f=32,s=8,v=1;"+b64("sem.app")+"\x1b\\")
	if _, err := os.Stat(sem); err != nil || !strings.Contains(string(*rep), "EINVAL") {
		t.Errorf("semaphore: %v, reply %q", err, *rep)
	}

	// Nor does an object go that took the name while the image was decoded.
	if err := os.WriteFile(name, pix, 0o600); err != nil {
		t.Fatal(err)
	}
	_, consume, err := readMedium(&kittyCmd{medium: 's'}, "object", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name, name+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, pix, 0o600); err != nil {
		t.Fatal(err)
	}
	if consume(len(pix)) {
		t.Error("removed the object that took the name")
	}

	// Another user's object stays, whatever the directory allows.
	if os.Geteuid() != 0 {
		return // only root can make one
	}
	if err := os.WriteFile(name, pix, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(name, 1, 1); err != nil {
		t.Skip(err)
	}
	*rep = nil
	feed(s, "\x1b_Ga=t,i=1,t=s,"+raw+";"+b64("object")+"\x1b\\")
	if _, err := os.Stat(name); err != nil || !strings.Contains(string(*rep), ";OK") {
		t.Errorf("another user's object: %v, reply %q", err, *rep)
	}
}
