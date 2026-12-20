package brotli

import (
	"os"
	"testing"
	"time"
)

func TestSpeed(t *testing.T) {
	f := os.Getenv("BROTLI_SPEED")
	if f == "" {
		t.Skip()
	}
	in, _ := os.ReadFile(f)
	for q := 1; q <= 11; q++ {
		st := time.Now()
		c, _ := Encode(in, &WriterOptions{Quality: q})
		el := time.Since(st)
		t.Logf("q%2d: %d -> %d (%.4f)  %.2f MB/s", q, len(in), len(c), float64(len(c))/float64(len(in)), float64(len(in))/el.Seconds()/1e6)
	}
}
