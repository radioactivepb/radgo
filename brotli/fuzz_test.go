package brotli

import (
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
