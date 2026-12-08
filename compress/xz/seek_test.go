package xz

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"testing"
)

func checkSeekable(t *testing.T, name string, comp, want []byte) {
	t.Helper()
	r, err := NewSeekableReader(bytes.NewReader(comp), int64(len(comp)))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if r.Size() != int64(len(want)) {
		t.Fatalf("%s: size %d, want %d", name, r.Size(), len(want))
	}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 80; i++ {
		off := rng.Int63n(int64(len(want)) + 1)
		n := rng.Intn(70000)
		buf := make([]byte, n)
		m, err := r.ReadAt(buf, off)
		end := min(off+int64(n), int64(len(want)))
		if m != int(end-off) || !bytes.Equal(buf[:m], want[off:end]) {
			t.Fatalf("%s: ReadAt(%d, %d) = %d, %v", name, n, off, m, err)
		}
		if (err == io.EOF) != (end < off+int64(n)) || (err != nil && err != io.EOF) {
			t.Fatalf("%s: ReadAt(%d, %d) err = %v", name, n, off, err)
		}
	}
	r.Seek(0, io.SeekStart)
	all, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(all, want) {
		t.Fatalf("%s: sequential read: %v", name, err)
	}
}

func seekInput() []byte {
	text, _ := os.ReadFile("xz.go")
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

func TestSeekableWriter(t *testing.T) {
	want := seekInput()
	for _, bs := range []int64{0, 1000, 100000} {
		comp, err := Encode(want, &WriterOptions{Level: 1, BlockSize: bs})
		if err != nil {
			t.Fatal(err)
		}
		checkSeekable(t, "writer", comp, want)
	}
	// Concatenated streams with padding, and an empty stream.
	a, _ := Encode(want[:300000], &WriterOptions{Level: 1, BlockSize: 50000})
	b, _ := Encode(want[300000:], &WriterOptions{Level: 1, BlockSize: 70000, Check: CheckSHA256})
	e, _ := Encode(nil, nil)
	cat := append(append(append(append(append([]byte{}, a...), 0, 0, 0, 0), e...), b...), 0, 0, 0, 0, 0, 0, 0, 0)
	checkSeekable(t, "concat", cat, want)
}

func TestSeekableXZTool(t *testing.T) {
	if _, err := exec.LookPath("xz"); err != nil {
		t.Skip("xz not installed")
	}
	want := seekInput()
	for _, args := range [][]string{{"--block-size=65536"}, {"-T2", "--block-size=200000", "--check=crc32"}, {}} {
		cmd := exec.Command("xz", append([]string{"-c", "-1"}, args...)...)
		cmd.Stdin = bytes.NewReader(want)
		comp, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		checkSeekable(t, "xz "+string(rune('0'+len(args))), comp, want)
	}
}

func TestSeekableCorrupt(t *testing.T) {
	want := seekInput()[:200000]
	comp, _ := Encode(want, &WriterOptions{Level: 1, BlockSize: 30000})
	for i := 0; i < len(comp); i += 1 + len(comp)/500 {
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

func FuzzSeekable(f *testing.F) {
	c, _ := Encode([]byte("hello hello hello seekable world, again and again"), &WriterOptions{Level: 1, BlockSize: 10})
	f.Add(c)
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := NewSeekableReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return
		}
		io.Copy(io.Discard, io.LimitReader(r, 1<<20))
		buf := make([]byte, 100)
		r.ReadAt(buf, r.Size()/2)
	})
}
