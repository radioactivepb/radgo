package sevenzip

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/internal/testutil"
)

// testdata/*.7z were made by 7-Zip 23 from testdata/src with each method
// and filter; the encrypted ones use the password "Secret1".
func TestReferenceArchives(t *testing.T) {
	want := map[string][]byte{}
	filepath.Walk("testdata/src", func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			b, _ := os.ReadFile(p)
			want[filepath.ToSlash(strings.TrimPrefix(p, "testdata/src/"))] = b
		}
		return nil
	})
	files, _ := filepath.Glob("testdata/*.7z")
	if len(files) < 10 {
		t.Fatal("missing testdata")
	}
	for _, f := range files {
		if strings.Contains(f, "ppmd") {
			continue
		}
		pw := ""
		if strings.Contains(f, "aes") {
			pw = "Secret1"
		}
		r, err := OpenReader(f, pw)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		got := map[string][]byte{}
		dirs := 0
		for _, e := range r.File {
			if e.IsDir {
				dirs++
				continue
			}
			rc, err := e.Open()
			if err != nil {
				t.Fatalf("%s %s: %v", f, e.Name, err)
			}
			b, err := io.ReadAll(rc)
			if err != nil {
				t.Fatalf("%s %s: %v", f, e.Name, err)
			}
			got[e.Name] = b
			if e.Modified.IsZero() {
				t.Fatalf("%s %s: no mtime", f, e.Name)
			}
		}
		if dirs != 3 || len(got) != len(want) {
			t.Fatalf("%s: %d dirs, %d files", f, dirs, len(got))
		}
		for name, b := range want {
			if !bytes.Equal(got[name], b) {
				t.Fatalf("%s %s: content mismatch", f, name)
			}
		}
		// Reverse order: each file decodes its folder again.
		for i := len(r.File) - 1; i >= 0; i-- {
			e := r.File[i]
			if e.IsDir {
				continue
			}
			rc, _ := e.Open()
			b, err := io.ReadAll(rc)
			if err != nil || !bytes.Equal(b, want[e.Name]) {
				t.Fatalf("%s %s reverse: %v", f, e.Name, err)
			}
		}
		r.Close()
	}
}

func TestPasswords(t *testing.T) {
	if _, err := OpenReader("testdata/aes-header.7z", ""); !errors.Is(err, ErrNeedPass) {
		t.Fatalf("no password: %v", err)
	}
	if _, err := OpenReader("testdata/aes-header.7z", "wrong"); err == nil {
		t.Fatal("wrong password accepted for encrypted header")
	}
	r, err := OpenReader("testdata/aes.7z", "wrong")
	if err != nil {
		t.Fatal(err) // names are not encrypted
	}
	for _, e := range r.File {
		if e.IsDir || e.Size == 0 {
			continue
		}
		rc, err := e.Open()
		if err == nil {
			_, err = io.ReadAll(rc)
		}
		if err == nil {
			t.Fatalf("%s: wrong password accepted", e.Name)
		}
		break
	}
}

func TestPPMd(t *testing.T) {
	r, err := OpenReader("testdata/ppmd.7z", "")
	if err != nil {
		t.Fatal(err)
	}
	rc, err := r.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(rc) // Open's reader checks the CRC
	if err != nil || len(b) != int(r.File[0].Size) {
		t.Fatalf("%d bytes, %v", len(b), err)
	}
}

func TestCorruptNoPanic(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.7z")
	for _, f := range files {
		c, _ := os.ReadFile(f)
		step := 1 + len(c)/300
		if testutil.RaceEnabled {
			// 100 flips a file instead of 300, spread over the whole
			// file as before: the full run took over 100 s under -race
			// (#143).
			step = 1 + len(c)/100
		}
		if strings.Contains(f, "aes") {
			step = 1 + len(c)/20 // key derivation is slow on purpose
		}
		for i := 0; i < len(c); i += step {
			m := append([]byte(nil), c...)
			m[i] ^= 0x55
			readAllEntries(m)
		}
	}
}

func readAllEntries(b []byte) {
	r, err := NewReader(bytes.NewReader(b), int64(len(b)), "Secret1")
	if err != nil {
		return
	}
	for _, e := range r.File {
		if rc, err := e.Open(); err == nil {
			io.Copy(io.Discard, io.LimitReader(rc, 1<<22))
		}
	}
}

func FuzzReader(f *testing.F) {
	for _, n := range []string{"testdata/lzma-nonsolid.7z", "testdata/copy.7z"} {
		if c, err := os.ReadFile(n); err == nil {
			f.Add(c)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) { readAllEntries(b) })
}
