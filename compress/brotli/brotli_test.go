package brotli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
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
