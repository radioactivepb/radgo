package brotli

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestCorruptNoPanic(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.br")
	if len(files) == 0 {
		t.Skip()
	}
	rng := rand.New(rand.NewSource(1))
	for _, f := range files {
		c, _ := os.ReadFile(f)
		for k := 0; k < 20 && len(c) > 0; k++ {
			m := append([]byte(nil), c...)
			switch k % 3 {
			case 0:
				m[rng.Intn(len(m))] ^= byte(1 << rng.Intn(8))
			case 1:
				m = m[:rng.Intn(len(m))]
			case 2:
				m[rng.Intn(len(m))] = byte(rng.Intn(256))
			}
			Decode(m)
		}
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.br")
	for _, name := range files {
		if c, err := os.ReadFile(name); err == nil && len(c) < 1<<16 {
			f.Add(c)
		}
	}
	f.Add([]byte{0x06})
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<12 {
			return
		}
		Decode(b)
	})
}

func FuzzEncodeRoundTrip(f *testing.F) {
	f.Add([]byte("hello hello hello hello"), uint8(5), uint8(0))
	f.Add([]byte("<html><head><title>The time of the people</title></head></html>"), uint8(11), uint8(10))
	f.Add(make([]byte, 500), uint8(1), uint8(12))
	f.Fuzz(func(t *testing.T, b []byte, q, lgwin uint8) {
		if len(b) > 1<<15 {
			return
		}
		opt := &WriterOptions{Quality: int(q%11) + 1}
		if lgwin%16 != 0 {
			opt.LGWin = 10 + int(lgwin%15)
		}
		c, err := Encode(b, opt)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Decode(c)
		if err != nil || !bytes.Equal(got, b) {
			t.Fatalf("q%d: %v", opt.Quality, err)
		}
		var buf bytes.Buffer
		w, _ := NewWriter(&buf, opt)
		for i := 0; i < len(b); i += 500 {
			w.Write(b[i:min(i+500, len(b))])
			if i%1500 == 0 {
				w.Flush()
			}
		}
		w.Close()
		if got, err := Decode(buf.Bytes()); err != nil || !bytes.Equal(got, b) {
			t.Fatalf("stream q%d: %v", opt.Quality, err)
		}
	})
}
