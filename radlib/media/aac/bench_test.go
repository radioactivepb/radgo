package aac

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkFiles decodes the files of the folder RADLIB_AAC_FILES. "x" is how
// many times faster than they play.
func BenchmarkFiles(b *testing.B) {
	names, _ := filepath.Glob(filepath.Join(os.Getenv("RADLIB_AAC_FILES"), "*"))
	for _, name := range names {
		b.Run(filepath.Base(name), func(b *testing.B) {
			data, err := os.ReadFile(name)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			frames, rate := 0, 0
			buf := make([]float32, 1<<16)
			for b.Loop() {
				r, err := NewReader(bytes.NewReader(data), nil)
				if err != nil {
					b.Fatal(err)
				}
				rate = r.f.SampleRate
				for {
					n, err := r.ReadFloat32(buf)
					frames += n / r.f.Channels
					if err != nil {
						break
					}
				}
			}
			b.ReportMetric(float64(frames)/float64(rate)/b.Elapsed().Seconds(), "x")
		})
	}
}
