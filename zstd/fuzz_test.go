package zstd

import (
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestCorruptNoPanic(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.zst")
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
	files, _ := filepath.Glob("testdata/*.zst")
	for _, name := range files {
		if c, err := os.ReadFile(name); err == nil && len(c) < 1<<16 {
			f.Add(c)
		}
	}
	f.Add([]byte{0x28, 0xb5, 0x2f, 0xfd, 0x20, 0x00, 0x01, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<12 {
			return
		}
		Decode(b)
	})
}
