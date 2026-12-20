package lzma

import (
	"bytes"
	"os"
	"testing"
	"time"
)

func TestSpeed(t *testing.T) {
	f := os.Getenv("LZMA_SPEED")
	if f == "" {
		t.Skip()
	}
	in, _ := os.ReadFile(f)
	for lv := 1; lv <= 9; lv++ {
		st := time.Now()
		var buf bytes.Buffer
		w, _ := NewWriter(&buf, &WriterOptions{Level: lv})
		w.Write(in)
		w.Close()
		el := time.Since(st)
		t.Logf("level %d: %d -> %d (%.4f)  %.2f MB/s", lv, len(in), buf.Len(), float64(buf.Len())/float64(len(in)), float64(len(in))/el.Seconds()/1e6)
	}
}
