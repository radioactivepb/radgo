package brotli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

func TestVectors(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.br")
	if len(files) == 0 {
		t.Skip("no vectors")
	}
	for _, f := range files {
		c, _ := os.ReadFile(f)
		want, _ := os.ReadFile(f[:len(f)-3] + ".raw")
		got, err := Decode(c)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: mismatch (%d vs %d bytes)", f, len(got), len(want))
		}
	}
	t.Logf("%d vectors ok", len(files))
}

// Like the reference decoder, input after the end of the stream and
// non-minimal length fields are errors.
func TestRejects(t *testing.T) {
	if out, err := Decode([]byte{0x06}); err != nil || len(out) != 0 {
		t.Fatalf("empty stream: %q %v", out, err)
	}
	if out, err := Decode([]byte{0xac, 0x02, 0, 0, 0, 0, 0, 0, 0x03}); err != nil || len(out) != 0 {
		t.Fatalf("metadata block: %q %v", out, err)
	}
	for _, in := range [][]byte{
		{0x06, 0x00}, // trailing byte
		{0x06, 0x41}, // trailing byte
		{0x3b, 0x01}, // trailing byte, WBITS 22
		{0xcc, 0x02, 0x00, 0, 0, 0, 0, 0, 0, 0x03}, // metadata block, MSKIPLEN with a zero top byte
	} {
		if _, err := Decode(in); err == nil {
			t.Errorf("% x: accepted", in)
		}
	}
}

var _ io.ReadCloser = (*Reader)(nil)

// TestReaderCloseStopsDecoder checks that Close on a Reader that was not
// read to the end makes later reads fail and lets the decoder goroutine
// exit (it would otherwise block forever handing over output).
func TestReaderCloseStopsDecoder(t *testing.T) {
	src := bytes.Repeat([]byte("close me early, please. "), 1<<14)
	packed, err := Encode(src, &WriterOptions{Quality: 1})
	if err != nil {
		t.Fatal(err)
	}
	before := runtime.NumGoroutine()
	z := NewReader(bytes.NewReader(packed))
	var buf [16]byte
	if _, err := io.ReadFull(z, buf[:]); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := z.Read(buf[:]); err != io.ErrClosedPipe {
		t.Fatalf("Read after Close: %v, want io.ErrClosedPipe", err)
	}
	deadline := time.Now().Add(testutil.Scale(5 * time.Second))
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Fatalf("decoder goroutine still running after Close")
		}
		time.Sleep(time.Millisecond)
	}
}
