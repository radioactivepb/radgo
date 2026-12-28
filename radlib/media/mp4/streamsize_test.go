package mp4

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"runtime"
	"testing"
)

// TestStreamSampleSize reads a stream of 2 KB whose only sample says that it
// has 256 MB, which must not be allocated before they are there.
func TestStreamSampleSize(t *testing.T) {
	z, err := os.ReadFile("testdata/stream-256MB.mov.gz")
	if err != nil {
		t.Fatal(err)
	}
	u, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(u)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(onlyReader{bytes.NewReader(b)})
	if err != nil {
		t.Fatal(err)
	}
	var x, y runtime.MemStats
	runtime.ReadMemStats(&x)
	_, err = r.ReadPacket()
	runtime.ReadMemStats(&y)
	if err == nil {
		t.Error("a packet that isn't there")
	}
	if n := y.TotalAlloc - x.TotalAlloc; n > 16<<20 {
		t.Errorf("%d MB allocated", n>>20)
	}
}
