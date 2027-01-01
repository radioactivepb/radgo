package sevenzip

import (
	"bytes"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type testEntry struct {
	name string
	data []byte
	mode fs.FileMode
}

func testEntries() []testEntry {
	rng := rand.New(rand.NewSource(7))
	random := make([]byte, 70000)
	rng.Read(random)
	text, _ := os.ReadFile("reader.go")
	return []testEntry{
		{name: "dir", mode: fs.ModeDir | 0o755},
		{name: "dir/text.go", data: text, mode: 0o644},
		{name: "dir/empty", mode: 0o600},
		{name: "dir/sub", mode: fs.ModeDir | 0o700},
		{name: "random.bin", data: random, mode: 0o755},
		{name: "dir/sub/again.go", data: text, mode: 0o444},
		{name: "link", data: []byte("dir/text.go"), mode: fs.ModeSymlink | 0o777},
		{name: "ünïcødé 名前.txt", data: []byte("hello\n"), mode: 0o644},
		{name: "zeros", data: make([]byte, 200000), mode: 0o644},
	}
}

var mtime = time.Date(2024, 5, 6, 7, 8, 9, 100, time.UTC)

func writeTestArchive(t testing.TB, path string, opt *WriterOptions, entries []testEntry) {
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w, err := NewWriter(f, opt)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		fw, err := w.Create(&FileHeader{Name: e.name, Modified: mtime, Mode: e.mode})
		if err != nil {
			t.Fatal(err)
		}
		// Write in uneven pieces.
		for b := e.data; len(b) > 0; {
			n := min(len(b), 1+len(b)/3)
			if _, err := fw.Write(b[:n]); err != nil {
				t.Fatal(err)
			}
			b = b[n:]
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func writerConfigs() map[string]*WriterOptions {
	return map[string]*WriterOptions{
		"default":     nil,
		"lzma":        {Method: LZMA, Level: 3},
		"ppmd":        {Method: PPMd, Order: 8, DictSize: 1 << 20},
		"bzip2":       {Method: BZip2, Level: 1},
		"deflate":     {Method: Deflate},
		"copy":        {Method: Copy, NoHeaderCompression: true},
		"nonsolid":    {NonSolid: true, Level: 1},
		"blocks":      {SolidBlockSize: 50000, Level: 1},
		"x86":         {Filter: FilterX86, Level: 1},
		"arm64":       {Filter: FilterARM64, Method: Copy},
		"riscv":       {Filter: FilterRISCV, Level: 1},
		"delta":       {Filter: FilterDelta, DeltaDist: 4, Level: 1},
		"aes":         {Password: "Secret1", Level: 1},
		"aes-header":  {Password: "Secret1", EncryptHeader: true, Method: PPMd},
		"aes-copy-ns": {Password: "Secret1", Method: Copy, NonSolid: true},
	}
}

func TestWriterRoundTrip(t *testing.T) {
	dir := t.TempDir()
	entries := testEntries()
	for name, opt := range writerConfigs() {
		p := filepath.Join(dir, name+".7z")
		writeTestArchive(t, p, opt, entries)
		pw := ""
		if opt != nil {
			pw = opt.Password
		}
		r, err := OpenReader(p, pw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(r.File) != len(entries) {
			t.Fatalf("%s: %d files", name, len(r.File))
		}
		for i, f := range r.File {
			e := entries[i]
			if f.Name != e.name || f.Mode() != e.mode || !f.Modified.Equal(mtime) || f.IsDir != e.mode.IsDir() {
				t.Fatalf("%s: entry %d = %q %v %v, want %q %v", name, i, f.Name, f.Mode(), f.Modified, e.name, e.mode)
			}
			if f.IsDir {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("%s %s: %v", name, f.Name, err)
			}
			b, err := io.ReadAll(rc)
			if err != nil || !bytes.Equal(b, e.data) {
				t.Fatalf("%s %s: %v, %d bytes", name, f.Name, err, len(b))
			}
		}
		r.Close()
		if opt != nil && opt.EncryptHeader {
			if _, err := OpenReader(p, ""); err != ErrNeedPass {
				t.Fatalf("%s: open without password: %v", name, err)
			}
		}
	}
}

// TestWriter7Zip checks that 7-Zip accepts and extracts what Writer makes.
func TestWriter7Zip(t *testing.T) {
	exe, err := exec.LookPath("7z")
	if err != nil {
		t.Skip("7z not installed")
	}
	dir := t.TempDir()
	entries := testEntries()
	for name, opt := range writerConfigs() {
		p := filepath.Join(dir, name+".7z")
		writeTestArchive(t, p, opt, entries)
		out := filepath.Join(dir, name)
		args := []string{"x", "-y", "-o" + out}
		if opt != nil && opt.Password != "" {
			args = append(args, "-p"+opt.Password)
		}
		if b, err := exec.Command(exe, append(args, p)...).CombinedOutput(); err != nil {
			// The RISC-V branch filter arrived in 7-Zip 24, the ARM64 one in
			// 7-Zip 23: an older one (7-Zip 23 is Ubuntu 24.04's, p7zip 17 is
			// on GitHub's Macs) reports it as an unsupported method.
			if (name == "riscv" || name == "arm64") && strings.Contains(string(b), "Unsupported Method") {
				t.Logf("%s: this 7z does not have the filter; skipped", name)
				continue
			}
			t.Fatalf("%s: 7z: %v\n%s", name, err, b)
		}
		for _, e := range entries {
			fp := filepath.Join(out, e.name)
			fi, err := os.Lstat(fp)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if fi.Mode().Type() != e.mode.Type() {
				t.Fatalf("%s %s: type %v, want %v", name, e.name, fi.Mode().Type(), e.mode.Type())
			}
			switch {
			case e.mode.IsDir():
			case e.mode&fs.ModeSymlink != 0:
				// 7z on Windows writes the target with backslashes.
				if l, _ := os.Readlink(fp); filepath.ToSlash(l) != string(e.data) {
					t.Fatalf("%s %s: link %q", name, e.name, l)
				}
			default:
				b, _ := os.ReadFile(fp)
				if !bytes.Equal(b, e.data) {
					t.Fatalf("%s %s: content differs", name, e.name)
				}
				// p7zip on macOS sets times through utimes (microseconds), so
				// the 100 ns part is lost there; the archive's own time is
				// checked exactly in TestWriterRoundTrip.
				if d := fi.ModTime().Sub(mtime).Abs(); d >= time.Microsecond {
					t.Fatalf("%s %s: mtime %v", name, e.name, fi.ModTime())
				}
				if runtime.GOOS != "windows" && fi.Mode().Perm() != e.mode.Perm() { // no Unix modes on Windows
					t.Fatalf("%s %s: mode %v, want %v", name, e.name, fi.Mode(), e.mode)
				}
			}
		}
	}
}

func TestWriterAddFS(t *testing.T) {
	var buf seekBuffer
	w, err := NewWriter(&buf, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.AddFS(os.DirFS("testdata/src")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(buf.b), int64(len(buf.b)), "")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range r.File {
		if f.IsDir {
			continue
		}
		want, err := os.ReadFile(filepath.Join("testdata/src", f.Name))
		if err != nil {
			t.Fatal(err)
		}
		rc, _ := f.Open()
		got, err := io.ReadAll(rc)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %v", f.Name, err)
		}
		n++
	}
	if n == 0 {
		t.Fatal("no files")
	}
}

func TestWriterEmpty(t *testing.T) {
	var buf seekBuffer
	w, _ := NewWriter(&buf, nil)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(buf.b), int64(len(buf.b)), "")
	if err != nil || len(r.File) != 0 {
		t.Fatalf("%v %d", err, len(r.File))
	}
	if _, err := w.Create(&FileHeader{Name: "x"}); err == nil {
		t.Fatal("Create after Close")
	}
}

// seekBuffer is an in-memory io.WriteSeeker.
type seekBuffer struct {
	b   []byte
	off int
}

func (s *seekBuffer) Write(p []byte) (int, error) {
	if need := s.off + len(p); need > len(s.b) {
		s.b = append(s.b, make([]byte, need-len(s.b))...)
	}
	copy(s.b[s.off:], p)
	s.off += len(p)
	return len(p), nil
}

func (s *seekBuffer) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += int64(s.off)
	case io.SeekEnd:
		off += int64(len(s.b))
	}
	s.off = int(off)
	return off, nil
}
