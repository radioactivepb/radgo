package deflate64

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestCorruptNoPanic(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.deflate64")
	rng := rand.New(rand.NewSource(1))
	for _, f := range files {
		c, _ := os.ReadFile(f)
		for k := 0; k < 200; k++ {
			m := append([]byte(nil), c...)
			for j := 0; j <= k%4; j++ {
				m[rng.Intn(len(m))] ^= byte(1 << rng.Intn(8))
			}
			a, errA := Decode(m)
			b, errB := io.ReadAll(NewReader(bytes.NewReader(m)))
			if (errA == nil) != (errB == nil) || errA == nil && !bytes.Equal(a, b) {
				t.Fatalf("%s mutation %d: Decode and Reader disagree: %v / %v", f, k, errA, errB)
			}
		}
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.deflate64")
	for _, name := range files {
		if c, err := os.ReadFile(name); err == nil && len(c) < 1<<13 {
			f.Add(c)
		}
	}
	f.Add([]byte{0x03, 0x00})
	f.Fuzz(func(t *testing.T, b []byte) {
		a, errA := Decode(b)
		r, errB := io.ReadAll(NewReader(bytes.NewReader(b)))
		if (errA == nil) != (errB == nil) || errA == nil && !bytes.Equal(a, r) {
			t.Fatalf("Decode and Reader disagree: %v / %v", errA, errB)
		}
		if len(b) < 1<<12 {
			a2, _, err := decodeAppend(nil, b, false, nil)
			_, _ = a2, err
		}
	})
}
