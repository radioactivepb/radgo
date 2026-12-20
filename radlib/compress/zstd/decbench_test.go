package zstd

import (
	"bytes"
	"io"
	"os"
	"testing"
)

// ZSTD_DEC_BENCH names a .zst file to decode in BenchmarkDecodeFile.
func BenchmarkDecodeFile(b *testing.B) {
	f := os.Getenv("ZSTD_DEC_BENCH")
	if f == "" {
		b.Skip("ZSTD_DEC_BENCH not set")
	}
	c, _ := os.ReadFile(f)
	out, err := Decode(c)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(out)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Decode(c)
	}
}

func BenchmarkReaderFile(b *testing.B) {
	f := os.Getenv("ZSTD_DEC_BENCH")
	if f == "" {
		b.Skip("ZSTD_DEC_BENCH not set")
	}
	c, _ := os.ReadFile(f)
	out, _ := Decode(c)
	b.SetBytes(int64(len(out)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := NewReader(bytes.NewReader(c))
		io.Copy(io.Discard, r)
	}
}
