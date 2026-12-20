package ogg

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"
)

// TestReaderDuration (issue #148): Reader.Duration is the longest track's
// length on seekable input and 0 on a plain io.Reader.
func TestReaderDuration(t *testing.T) {
	if d := open(t, "sine10ms.opus").Duration; d != 3050*time.Millisecond {
		t.Errorf("opus: Duration %v, want 3.05s", d)
	}
	if d := open(t, "sine.ogg").Duration; d != 1200*time.Millisecond { // 52920 samples at 44.1 kHz
		t.Errorf("vorbis: Duration %v, want 1.2s", d)
	}
	b, err := os.ReadFile("testdata/sine.ogg")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(io.MultiReader(bytes.NewReader(b))) // not seekable
	if err != nil {
		t.Fatal(err)
	}
	if r.Duration != 0 {
		t.Errorf("stream: Duration %v, want 0", r.Duration)
	}
}
