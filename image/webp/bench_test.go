package webp

import (
	"os"
	"testing"
)

func benchFile(b *testing.B, env string) {
	fn := os.Getenv(env)
	if fn == "" {
		b.Skip(env + " not set")
	}
	data, err := os.ReadFile(fn)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	for i := 0; i < b.N; i++ {
		if _, _, err := (&Decoder{}).DecodeImage(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLossy(b *testing.B)    { benchFile(b, "WEBP_BENCH_LOSSY") }
func BenchmarkLossless(b *testing.B) { benchFile(b, "WEBP_BENCH_LOSSLESS") }
