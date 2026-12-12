package zstd

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radlib-go/internal/testutil"
)

func seekInput() []byte {
	text, _ := os.ReadFile("zstd.go")
	rng := rand.New(rand.NewSource(2))
	var b []byte
	for len(b) < 1<<20 {
		b = append(b, text...)
		r := make([]byte, rng.Intn(3000))
		rng.Read(r)
		b = append(b, r...)
	}
	return b
}

func checkSeekable(t *testing.T, name string, comp, want []byte) {
	t.Helper()
	r, err := NewSeekableReader(bytes.NewReader(comp), int64(len(comp)))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	defer r.Close()
	if r.Size() != int64(len(want)) {
		t.Fatalf("%s: size %d, want %d", name, r.Size(), len(want))
	}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 100; i++ {
		off := rng.Int63n(int64(len(want)) + 1)
		n := rng.Intn(70000)
		buf := make([]byte, n)
		m, err := r.ReadAt(buf, off)
		end := min(off+int64(n), int64(len(want)))
		if m != int(end-off) || !bytes.Equal(buf[:m], want[off:end]) || (err != nil && err != io.EOF) {
			t.Fatalf("%s: ReadAt(%d, %d) = %d, %v", name, n, off, m, err)
		}
	}
	r.Seek(0, io.SeekStart)
	all, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(all, want) {
		t.Fatalf("%s: sequential read: %v", name, err)
	}
	// Ordinary decoders skip the seek table.
	if plain, err := DecodeDict(comp); err != nil || !bytes.Equal(plain, want) {
		t.Fatalf("%s: plain decode: %v", name, err)
	}
}

func writeSeekable(t *testing.T, src []byte, frame int, opt *WriterOptions) []byte {
	var buf bytes.Buffer
	w, err := NewSeekableWriter(&buf, frame, opt)
	if err != nil {
		t.Fatal(err)
	}
	for b := src; len(b) > 0; {
		k := min(len(b), 1+len(b)/5)
		w.Write(b[:k])
		b = b[k:]
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSeekableRoundTrip(t *testing.T) {
	want := seekInput()
	for _, fs := range []int{1000, 65536, 1 << 20, 4 << 20} {
		checkSeekable(t, "frames", writeSeekable(t, want, fs, &WriterOptions{Level: 1}), want)
	}
	empty := writeSeekable(t, nil, 100, nil)
	r, err := NewSeekableReader(bytes.NewReader(empty), int64(len(empty)))
	if err != nil || r.Size() != 0 {
		t.Fatalf("empty: %v", err)
	}
}

func TestSeekableCorrupt(t *testing.T) {
	want := seekInput()[:200000]
	comp := writeSeekable(t, want, 20000, &WriterOptions{Level: 1, NoChecksum: true})
	flips := 700
	if testutil.RaceEnabled {
		flips = 200 // #143: 700 took 15 s under -race
	}
	for i := 0; i < len(comp); i += 1 + len(comp)/flips {
		c := append([]byte{}, comp...)
		c[i] ^= 0x55
		r, err := NewSeekableReader(bytes.NewReader(c), int64(len(c)))
		if err != nil {
			continue
		}
		got, err := io.ReadAll(r)
		if err == nil && !bytes.Equal(got, want) {
			t.Fatalf("flip at %d: wrong data without an error", i)
		}
	}
}

// TestSeekablePyzstd checks interoperability with pyzstd's
// SeekableZstdFile (python with pyzstd from PYZSTD_PYTHON).
func TestSeekablePyzstd(t *testing.T) {
	py := os.Getenv("PYZSTD_PYTHON")
	if py == "" {
		t.Skip("PYZSTD_PYTHON not set")
	}
	dir := t.TempDir()
	want := seekInput()
	src := filepath.Join(dir, "src")
	os.WriteFile(src, want, 0o644)
	ours := filepath.Join(dir, "ours.zst")
	os.WriteFile(ours, writeSeekable(t, want, 100000, nil), 0o644)
	theirs := filepath.Join(dir, "theirs.zst")
	script := `
import sys, pyzstd
src, ours, theirs = sys.argv[1:4]
data = open(src, 'rb').read()
with pyzstd.SeekableZstdFile(ours, 'r') as f:
    assert f.read() == data, 'ours: content differs'
    f.seek(700000); assert f.read(1000) == data[700000:701000], 'ours: seek'
with pyzstd.SeekableZstdFile(theirs, 'w', max_frame_content_size=77777) as f:
    f.write(data)
`
	if out, err := exec.Command(py, "-I", "-c", script, src, ours, theirs).CombinedOutput(); err != nil {
		t.Fatalf("pyzstd: %v\n%s", err, out)
	}
	comp, _ := os.ReadFile(theirs)
	checkSeekable(t, "pyzstd", comp, want)
}

func FuzzSeekable(f *testing.F) {
	f.Add(writeSeekableF([]byte("hello hello hello seekable world"), 7))
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := NewSeekableReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return
		}
		defer r.Close()
		io.Copy(io.Discard, io.LimitReader(r, 1<<20))
		buf := make([]byte, 100)
		r.ReadAt(buf, r.Size()/2)
	})
}

func writeSeekableF(src []byte, frame int) []byte {
	var buf bytes.Buffer
	w, _ := NewSeekableWriter(&buf, frame, nil)
	w.Write(src)
	w.Close()
	return buf.Bytes()
}

var (
	_ io.ReaderAt   = (*SeekableReader)(nil)
	_ io.ReadSeeker = (*SeekableReader)(nil)
	_ io.Closer     = (*SeekableReader)(nil)
)

// TestSeekableReaderMethods covers the documented methods: Seek and Read
// share a position that ReadAt leaves alone, seeking past the end gives
// io.EOF, and the reader works again after Close.
func TestSeekableReaderMethods(t *testing.T) {
	want := seekInput()[:300000]
	comp := seekableMethodsInput(t, want)
	r, err := NewSeekableReader(bytes.NewReader(comp), int64(len(comp)))
	if err != nil {
		t.Fatal(err)
	}
	if r.Segments() != 3 {
		t.Fatalf("Segments() = %d, want 3", r.Segments())
	}
	if pos, err := r.Seek(150000, io.SeekStart); pos != 150000 || err != nil {
		t.Fatalf("Seek = %d, %v", pos, err)
	}
	at := make([]byte, 10)
	if _, err := r.ReadAt(at, 10); err != nil || !bytes.Equal(at, want[10:20]) {
		t.Fatalf("ReadAt: %v", err)
	}
	p := make([]byte, 100)
	if _, err := io.ReadFull(r, p); err != nil || !bytes.Equal(p, want[150000:150100]) {
		t.Fatalf("Read after Seek: %v", err)
	}
	if pos, _ := r.Seek(-100, io.SeekEnd); pos != int64(len(want))-100 {
		t.Fatalf("Seek from end = %d", pos)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(rest, want[len(want)-100:]) {
		t.Fatalf("Read after Close: %d bytes, %v", len(rest), err)
	}
	r.Seek(int64(len(want))+5, io.SeekStart)
	if n, err := r.Read(p); n != 0 || err != io.EOF {
		t.Fatalf("Read past end = %d, %v", n, err)
	}
	if _, err := r.Seek(-1, io.SeekStart); err == nil {
		t.Fatal("Seek to a negative position: no error")
	}
}

func seekableMethodsInput(t *testing.T, want []byte) []byte {
	return writeSeekable(t, want, 100000, &WriterOptions{Level: 1})
}
