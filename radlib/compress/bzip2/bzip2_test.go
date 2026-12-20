package bzip2

import (
	"bytes"
	stdbzip2 "compress/bzip2"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"testing"
)

func inputs() map[string][]byte {
	rng := rand.New(rand.NewSource(3))
	m := map[string][]byte{"empty": {}, "one": {'q'}, "aaaa": bytes.Repeat([]byte{'a'}, 4), "abab": bytes.Repeat([]byte("ab"), 100000)}
	rnd := make([]byte, 250<<10)
	rng.Read(rnd)
	m["random"] = rnd
	m["zeros"] = make([]byte, 2<<20) // several blocks, all runs
	var text bytes.Buffer
	words := []string{"alpha", "beta", "gamma", "delta", "\n", "epsilon", "zeta"}
	for text.Len() < 2<<20 {
		text.WriteString(words[rng.Intn(len(words))])
		text.WriteByte(' ')
	}
	m["text"] = text.Bytes()
	runs := make([]byte, 0, 300000)
	for len(runs) < 300000 {
		runs = append(runs, bytes.Repeat([]byte{byte(rng.Intn(3))}, 1+rng.Intn(300))...)
	}
	m["runs"] = runs
	if b, err := os.ReadFile("/usr/share/dict/words"); err == nil {
		m["dict"] = b
	}
	return m
}

func TestStdlibDecodes(t *testing.T) {
	for name, data := range inputs() {
		for _, level := range []int{1, 9} {
			var buf bytes.Buffer
			w, _ := NewWriter(&buf, &WriterOptions{Level: level})
			for p := data; len(p) > 0; {
				k := min(len(p), 1+len(p)%65537)
				w.Write(p[:k])
				p = p[k:]
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(stdbzip2.NewReader(&buf))
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("%s level %d: %v (len %d/%d)", name, level, err, len(got), len(data))
			}
		}
	}
}

func TestBzip2CommandDecodes(t *testing.T) {
	if _, err := exec.LookPath("bzip2"); err != nil {
		t.Skip("bzip2 not installed")
	}
	for _, name := range []string{"text", "runs", "random"} {
		data := inputs()[name]
		cmd := exec.Command("bzip2", "-d", "-c")
		packed, err := Encode(data, nil)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdin = bytes.NewReader(packed)
		out, err := cmd.Output()
		if err != nil || !bytes.Equal(out, data) {
			t.Fatalf("%s: bzip2 -d: %v", name, err)
		}
	}
}

func TestSAIS(t *testing.T) {
	rng := rand.New(rand.NewSource(9))
	for iter := 0; iter < 300; iter++ {
		n := 1 + rng.Intn(60)
		k := 1 + rng.Intn(4)
		blk := make([]byte, n)
		for i := range blk {
			blk[i] = byte(rng.Intn(k))
		}
		out := make([]byte, n)
		orig := bwt(blk, out)
		// Naive rotation sort.
		rots := make([][]byte, n)
		for i := range rots {
			rots[i] = append(append([]byte{}, blk[i:]...), blk[:i]...)
		}
		for i := 1; i < n; i++ {
			for j := i; j > 0 && bytes.Compare(rots[j], rots[j-1]) < 0; j-- {
				rots[j], rots[j-1] = rots[j-1], rots[j]
			}
		}
		for i := range rots {
			if out[i] != rots[i][n-1] {
				t.Fatalf("%v: bwt %v", blk, out)
			}
		}
		if !bytes.Equal(rots[orig], blk) {
			t.Fatalf("%v: orig %d", blk, orig)
		}
	}
}

func BenchmarkEncode(b *testing.B) {
	data := inputs()["text"]
	b.SetBytes(int64(len(data)))
	var n int
	for i := 0; i < b.N; i++ {
		out, err := Encode(data, nil)
		if err != nil {
			b.Fatal(err)
		}
		n = len(out)
	}
	b.ReportMetric(float64(n)/float64(len(data)), "ratio")
}

func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte("banana"))
	f.Add(bytes.Repeat([]byte{7}, 1000))
	f.Fuzz(func(t *testing.T, b []byte) {
		packed, err := Encode(b, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(stdbzip2.NewReader(bytes.NewReader(packed)))
		if err != nil || !bytes.Equal(got, b) {
			t.Fatalf("round trip: %v", err)
		}
	})
}

func TestWriterOptions(t *testing.T) {
	data := inputs()["text"]
	nine, err := Encode(data, &WriterOptions{Level: 9})
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []*WriterOptions{nil, {}} {
		got, err := Encode(data, opt)
		if err != nil || !bytes.Equal(got, nine) {
			t.Fatalf("Encode(%v): %v; want the level 9 output", opt, err)
		}
	}
	one, err := Encode(data, &WriterOptions{Level: 1})
	if err != nil {
		t.Fatal(err)
	}
	if one[3] != '1' || nine[3] != '9' {
		t.Fatalf("header levels %q and %q, want '1' and '9'", one[3], nine[3])
	}
	for _, lvl := range []int{-1, 10} {
		if _, err := NewWriter(io.Discard, &WriterOptions{Level: lvl}); err == nil {
			t.Errorf("NewWriter level %d: no error", lvl)
		}
		if _, err := Encode(data, &WriterOptions{Level: lvl}); err == nil {
			t.Errorf("Encode level %d: no error", lvl)
		}
	}
}
