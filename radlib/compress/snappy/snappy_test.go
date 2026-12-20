package snappy

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

func inputs() map[string][]byte {
	rng := rand.New(rand.NewSource(2))
	m := map[string][]byte{"empty": {}, "one": {'x'}, "short": []byte("abcabcabcabcabcabcabc")}
	rnd := make([]byte, 150<<10)
	rng.Read(rnd)
	m["random"] = rnd
	m["zeros"] = make([]byte, 300<<10)
	var text bytes.Buffer
	words := []string{"lorem", "ipsum", "dolor", "sit", "amet", "\n", "consectetur"}
	for text.Len() < 500<<10 {
		text.WriteString(words[rng.Intn(len(words))])
		text.WriteByte(' ')
	}
	m["text"] = text.Bytes()
	return m
}

func TestBlockRoundTrip(t *testing.T) {
	for name, data := range inputs() {
		enc := Encode(nil, data)
		if len(enc) > MaxEncodedLen(len(data)) {
			t.Fatalf("%s: over MaxEncodedLen", name)
		}
		dec, err := Decode(nil, enc)
		if err != nil || !bytes.Equal(dec, data) {
			t.Fatalf("%s: %v", name, err)
		}
		if n, _ := DecodedLen(enc); n != len(data) {
			t.Fatalf("%s: DecodedLen %d", name, n)
		}
	}
}

func TestFrameRoundTrip(t *testing.T) {
	for name, data := range inputs() {
		var buf bytes.Buffer
		w := NewWriter(&buf)
		for p := data; len(p) > 0; {
			n := min(len(p), 1+len(p)%50000)
			w.Write(p[:n])
			p = p[n:]
		}
		w.Close()
		got, err := io.ReadAll(NewReader(iotest.HalfReader(&buf)))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// testdata from python-snappy (the reference C++ library): blocks (.snappy)
// and framed streams (.sz).
func TestReference(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.raw")
	if len(files) == 0 {
		t.Fatal("no testdata")
	}
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		base := strings.TrimSuffix(f, ".raw")
		blk, _ := os.ReadFile(base + ".snappy")
		got, err := Decode(nil, blk)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%s block: %v", f, err)
		}
		sz, _ := os.ReadFile(base + ".sz")
		got, err = io.ReadAll(NewReader(bytes.NewReader(sz)))
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%s frame: %v", f, err)
		}
		for i := 0; i < len(sz); i += 1 + len(sz)/40 {
			if _, err := io.ReadAll(NewReader(bytes.NewReader(sz[:i]))); err == nil {
				t.Fatalf("%s truncated at %d: no error", f, i)
			}
		}
	}
}

// If python-snappy is importable by $SNAPPY_PYTHON, it must decode our output.
func TestPythonDecodes(t *testing.T) {
	py := os.Getenv("SNAPPY_PYTHON")
	if py == "" {
		t.Skip("set SNAPPY_PYTHON to a python with the snappy module")
	}
	data := inputs()["text"]
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.Write(data)
	w.Close()
	for _, c := range []struct {
		code string
		in   []byte
	}{
		{"import sys,snappy;sys.stdout.buffer.write(snappy.decompress(sys.stdin.buffer.read()))", Encode(nil, data)},
		{"import sys,io,snappy;o=io.BytesIO();snappy.stream_decompress(io.BytesIO(sys.stdin.buffer.read()),o);sys.stdout.buffer.write(o.getvalue())", buf.Bytes()},
	} {
		cmd := exec.Command(py, "-I", "-c", c.code)
		cmd.Stdin = bytes.NewReader(c.in)
		out, err := cmd.Output()
		if err != nil || !bytes.Equal(out, data) {
			t.Fatalf("python: %v", err)
		}
	}
}

func TestBombHeaderRejected(t *testing.T) {
	// Claims 4 GiB from 6 bytes.
	if _, err := Decode(nil, []byte{0xff, 0xff, 0xff, 0xff, 0x0f, 0x00}); err == nil {
		t.Fatal("no error")
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(Encode(nil, []byte("hello hello hello hello")))
	f.Fuzz(func(t *testing.T, b []byte) {
		out, err := Decode(nil, b)
		if err == nil {
			if got, err := Decode(nil, Encode(nil, out)); err != nil || !bytes.Equal(got, out) {
				t.Fatal("round trip")
			}
		}
		io.ReadAll(NewReader(bytes.NewReader(b)))
	})
}

func BenchmarkEncode(b *testing.B) {
	data := inputs()["text"]
	var e Encoder
	dst := make([]byte, 0, MaxEncodedLen(len(data)))
	b.SetBytes(int64(len(data)))
	for i := 0; i < b.N; i++ {
		dst = e.Encode(dst, data)
	}
	b.ReportMetric(float64(len(dst))/float64(len(data)), "ratio")
}

func BenchmarkDecode(b *testing.B) {
	data := inputs()["text"]
	enc := Encode(nil, data)
	dst := make([]byte, len(data))
	b.SetBytes(int64(len(data)))
	for i := 0; i < b.N; i++ {
		Decode(dst, enc)
	}
}
