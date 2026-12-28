package mp4

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"runtime"
	"testing"
)

// A stream of a few hundred bytes whose one sample says 256 MB must not take
// that much memory before its bytes are there.
func TestStreamSampleSize(t *testing.T) {
	f, err := os.Open("testdata/stream-256MB.mov.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	r, err := NewReader(bufio.NewReader(bytes.NewReader(data)))
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if _, err := r.ReadPacket(); err != nil {
			break
		}
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 16<<20 {
		t.Errorf("%d bytes taken for a stream of %d", n, len(data))
	}
}
