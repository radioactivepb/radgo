package alac

import (
	"bytes"
	"io"
	"os"
	"testing"
)

// BenchmarkDecode decodes the file that RADLIB_ALAC_BENCH names, or a small
// one.
func BenchmarkDecode(b *testing.B) {
	name := os.Getenv("RADLIB_ALAC_BENCH")
	if name == "" {
		name = "testdata/stereo.m4a"
	}
	file, err := os.ReadFile(name)
	if err != nil {
		b.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(file), nil)
	if err != nil {
		b.Fatal(err)
	}
	buf := make([]float32, 4096*r.f.Channels)
	b.ReportAllocs()
	frames := 0
	for b.Loop() {
		if err := r.SeekFrame(0); err != nil {
			b.Fatal(err)
		}
		for {
			n, err := r.ReadFloat32(buf)
			if err == io.EOF {
				break
			}
			if err != nil {
				b.Fatal(err)
			}
			frames += n / r.f.Channels
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(frames), "ns/frame")
}
