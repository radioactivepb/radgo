package zstd

import (
	"os"
	"testing"
	"time"
)

func TestSpeed(t *testing.T) {
	f := os.Getenv("ZSTD_SPEED")
	if f == "" {
		t.Skip()
	}
	in, _ := os.ReadFile(f)
	for _, lv := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19} {
		st := time.Now()
		c, _ := Encode(in, &WriterOptions{Level: lv})
		el := time.Since(st)
		st = time.Now()
		Decode(c)
		t.Logf("level %2d: %d -> %d (%.3f)  %.1f MB/s  dec %.0f MB/s", lv, len(in), len(c), float64(len(c))/float64(len(in)), float64(len(in))/el.Seconds()/1e6, float64(len(in))/time.Since(st).Seconds()/1e6)
	}
}

func BenchmarkLevel(b *testing.B) {
	f := os.Getenv("ZSTD_SPEED")
	if f == "" {
		b.Skip()
	}
	in, _ := os.ReadFile(f)
	lv := 1
	if s := os.Getenv("ZSTD_LEVEL"); s != "" {
		lv = int(s[0] - '0')
		if len(s) > 1 {
			lv = lv*10 + int(s[1]-'0')
		}
	}
	b.SetBytes(int64(len(in)))
	for i := 0; i < b.N; i++ {
		Encode(in, &WriterOptions{Level: lv})
	}
}

func BenchmarkDecode(b *testing.B) {
	f := os.Getenv("ZSTD_SPEED")
	if f == "" {
		b.Skip()
	}
	in, _ := os.ReadFile(f)
	c, _ := Encode(in, &WriterOptions{Level: 19})
	b.SetBytes(int64(len(in)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Decode(c)
	}
}
