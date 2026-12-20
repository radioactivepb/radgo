package lz4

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
	rng := rand.New(rand.NewSource(1))
	m := map[string][]byte{"empty": nil, "one": {'x'}, "short": []byte("hello hello hello")}
	rnd := make([]byte, 200<<10)
	rng.Read(rnd)
	m["random"] = rnd
	m["zeros"] = make([]byte, 600<<10)
	var text bytes.Buffer
	words := []string{"lorem", "ipsum", "dolor", "sit", "amet", "\n", "consectetur", "adipiscing"}
	for text.Len() < 1<<20 {
		text.WriteString(words[rng.Intn(len(words))])
		text.WriteByte(' ')
	}
	m["text"] = text.Bytes()
	if b, err := os.ReadFile("testdata/text.raw"); err == nil {
		m["readme"] = b
	}
	mixed := append(append([]byte(nil), rnd[:70000]...), rnd[:70000]...)
	m["far"] = mixed // matches at distance 70000, beyond the window
	return m
}

func TestBlockRoundTrip(t *testing.T) {
	for name, data := range inputs() {
		for _, level := range []int{0, 1, 2, 4, 9, 12} {
			comp := CompressBlock(nil, data, level)
			if len(comp) > CompressBlockBound(len(data)) {
				t.Fatalf("%s/%d: %d > bound", name, level, len(comp))
			}
			out := make([]byte, len(data))
			n, err := DecodeBlock(out, comp)
			if err != nil || n != len(data) || !bytes.Equal(out, data) {
				t.Fatalf("%s/%d: err=%v n=%d", name, level, err, n)
			}
			if len(data) > 0 {
				if _, err := DecodeBlock(out[:len(data)-1], comp); err == nil {
					t.Fatalf("%s/%d: short buffer not reported", name, level)
				}
			}
		}
	}
}

func TestFrameRoundTrip(t *testing.T) {
	opts := []WriterOptions{
		{},
		{Level: 9, BlockSize: 64 << 10, BlockChecksum: true},
		{Level: 0, BlockSize: 64 << 10, LinkedBlocks: true},
		{Level: 12, BlockSize: 256 << 10, LinkedBlocks: true, NoChecksum: true},
	}
	for name, data := range inputs() {
		for i, o := range opts {
			var buf bytes.Buffer
			w, err := NewWriter(&buf, &o)
			if err != nil {
				t.Fatal(err)
			}
			// Uneven writes.
			for p := data; len(p) > 0; {
				n := min(len(p), 1+len(p)%77777)
				w.Write(p[:n])
				p = p[n:]
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(NewReader(iotest.HalfReader(&buf)))
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("%s opt %d: err=%v", name, i, err)
			}
		}
		e, err := Encode(data, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Decode(e)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("%s Encode/Decode: %v", name, err)
		}
	}
}

// Frames written by the lz4 command (levels 1, 9, 12; legacy; linked
// 64 KiB blocks; block checksums; content size; no content checksum).
func TestReferenceFrames(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.lz4")
	if len(files) < 6 {
		t.Fatal("missing testdata")
	}
	for _, f := range files {
		comp, _ := os.ReadFile(f)
		base := filepath.Base(f)
		raw, _ := os.ReadFile("testdata/" + base[:strings.IndexByte(base, '-')] + ".raw")
		got, err := Decode(comp)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%s: %v", f, err)
		}
		got, err = io.ReadAll(NewReader(iotest.OneByteReader(bytes.NewReader(comp))))
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("%s one byte: %v", f, err)
		}
		for i := 0; i < len(comp); i += 1 + len(comp)/40 {
			if _, err := Decode(comp[:i]); err == nil {
				t.Fatalf("%s truncated at %d: no error", f, i)
			}
		}
	}
}

func TestConcatenatedAndSkippable(t *testing.T) {
	a, _ := Encode([]byte("first frame "), nil)
	b, _ := Encode([]byte("second frame"), &WriterOptions{Level: 9})
	skip := []byte{0x5A, 0x2A, 0x4D, 0x18, 3, 0, 0, 0, 'x', 'y', 'z'}
	legacy, _ := os.ReadFile("testdata/text-legacy.lz4")
	raw, _ := os.ReadFile("testdata/text.raw")
	all := append(append(append(append([]byte{}, a...), skip...), b...), legacy...)
	all = append(all, a...)
	got, err := Decode(all)
	want := "first frame second frame" + string(raw) + "first frame "
	if err != nil || string(got) != want {
		t.Fatalf("err=%v len=%d", err, len(got))
	}
}

// When the lz4 command is installed, it must decode everything we write.
func TestLZ4CommandDecodes(t *testing.T) {
	if _, err := exec.LookPath("lz4"); err != nil {
		t.Skip("lz4 not installed")
	}
	data := inputs()["text"]
	for _, o := range []WriterOptions{{}, {Level: 12, BlockSize: 64 << 10, LinkedBlocks: true, BlockChecksum: true}, {ContentSize: int64(len(data))}} {
		var buf bytes.Buffer
		w, _ := NewWriter(&buf, &o)
		w.Write(data)
		w.Close()
		cmd := exec.Command("lz4", "-d", "-c")
		cmd.Stdin = &buf
		out, err := cmd.Output()
		if err != nil || !bytes.Equal(out, data) {
			t.Fatalf("%+v: lz4 -d: %v", o, err)
		}
	}
}

func TestCorruptNoPanic(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.lz4")
	rng := rand.New(rand.NewSource(1))
	for _, f := range files {
		c, _ := os.ReadFile(f)
		for k := 0; k < 100; k++ {
			m := append([]byte(nil), c...)
			m[rng.Intn(len(m))] ^= byte(1 << rng.Intn(8))
			Decode(m)
		}
	}
}

func FuzzDecodeBlock(f *testing.F) {
	f.Add(CompressBlock(nil, []byte("abcabcabcabcabcabcabcabcabc"), 0))
	f.Add([]byte{0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, b []byte) {
		out := make([]byte, 1<<16)
		n, err := DecodeBlock(out, b)
		if err == nil {
			// Re-encode and decode again.
			c := CompressBlock(nil, out[:n], 9)
			out2 := make([]byte, n)
			if m, err := DecodeBlock(out2, c); err != nil || m != n || !bytes.Equal(out2, out[:n]) {
				t.Fatal("round trip failed")
			}
		}
	})
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.lz4")
	for _, name := range files {
		if c, err := os.ReadFile(name); err == nil && len(c) < 1<<12 {
			f.Add(c)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		Decode(b)
	})
}

func BenchmarkCompressFast(b *testing.B) { benchCompress(b, 0) }
func BenchmarkCompressHC9(b *testing.B)  { benchCompress(b, 9) }

func benchCompress(b *testing.B, level int) {
	data := inputs()["readme"]
	var c Compressor
	dst := make([]byte, 0, CompressBlockBound(len(data)))
	b.SetBytes(int64(len(data)))
	for i := 0; i < b.N; i++ {
		dst = c.CompressBlock(dst[:0], data, level)
	}
	b.ReportMetric(float64(len(dst))/float64(len(data)), "ratio")
}

func BenchmarkDecode(b *testing.B) {
	data := inputs()["readme"]
	comp := CompressBlock(nil, data, 9)
	out := make([]byte, len(data))
	b.SetBytes(int64(len(data)))
	for i := 0; i < b.N; i++ {
		DecodeBlock(out, comp)
	}
}
