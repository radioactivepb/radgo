package zstd

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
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
	frames := seekFrames(t, comp, len(want))
	tableStart := frames[len(frames)-1].off + frames[len(frames)-1].clen
	for i := 0; i < len(comp); i += 1 + len(comp)/700 {
		c := append([]byte{}, comp...)
		c[i] ^= 0x55
		r, err := NewSeekableReader(bytes.NewReader(c), int64(len(c)))
		if err != nil {
			continue
		}
		if testutil.RaceEnabled && i < tableStart {
			// The same flips, but only the frame holding the flipped
			// byte is decoded, not all ten (#143: 15 s under -race).
			// Frames decode independently, so the flip is found, or
			// not, exactly as by a full read.
			f := frames[0]
			for _, g := range frames {
				if i >= g.off {
					f = g
				}
			}
			got := make([]byte, f.ulen)
			n, err := r.ReadAt(got, int64(f.uoff))
			if (err == nil || err == io.EOF && n == len(got)) && !bytes.Equal(got[:n], want[f.uoff:f.uoff+f.ulen]) {
				t.Fatalf("flip at %d: wrong data without an error", i)
			}
			continue
		}
		got, err := io.ReadAll(r)
		if err == nil && !bytes.Equal(got, want) {
			t.Fatalf("flip at %d: wrong data without an error", i)
		}
	}
}

type seekFrame struct{ off, clen, uoff, ulen int }

// seekFrames returns where each frame of a seekable file written by
// SeekableWriter (12-byte entries) starts, from its seek table.
func seekFrames(t *testing.T, comp []byte, size int) []seekFrame {
	t.Helper()
	foot := comp[len(comp)-seekFooterSize:]
	n := int(binary.LittleEndian.Uint32(foot))
	tab := comp[len(comp)-seekFooterSize-12*n:]
	var fs []seekFrame
	off, uoff := 0, 0
	for i := 0; i < n; i++ {
		c := int(binary.LittleEndian.Uint32(tab[12*i:]))
		u := int(binary.LittleEndian.Uint32(tab[12*i+4:]))
		fs = append(fs, seekFrame{off, c, uoff, u})
		off += c
		uoff += u
	}
	if n == 0 || uoff != size {
		t.Fatalf("seek table: %d frames, %d bytes", n, uoff)
	}
	return fs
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
