package zstd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestVectors(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.zst")
	if len(files) == 0 {
		t.Skip("no vectors")
	}
	for _, f := range files {
		c, _ := os.ReadFile(f)
		want, _ := os.ReadFile(f[:len(f)-4] + ".raw")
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

func TestRejects(t *testing.T) {
	for name, in := range map[string][]byte{
		// window descriptor 0xa4 asks for 1.5 GiB
		"huge window": {0x28, 0xb5, 0x2f, 0xfd, 0x00, 0xa4, 0x01, 0x00, 0x00},
		// compressed block: 1 raw literal, no sequences, then a stray byte
		"bytes after empty sequences": {0x28, 0xb5, 0x2f, 0xfd, 0x00, 0x00, 0x25, 0x00, 0x00, 0x08, 'a', 0x00, 0xff},
		"trailing garbage":            {0x28, 0xb5, 0x2f, 0xfd, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00},
		// one sequence with RLE tables: offset code 31 (offset value 2^31,
		// negative in a 32-bit int), literal length 0, match length 3
		"offset code 31": {0x28, 0xb5, 0x2f, 0xfd, 0x20, 0x0a, 0x55, 0x00, 0x00,
			0x00, 0x01, 0x54, 0x00, 0x1f, 0x00, 0x00, 0x00, 0x00, 0x80},
	} {
		if _, err := Decode(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	ok := []byte{0x28, 0xb5, 0x2f, 0xfd, 0x00, 0x00, 0x1d, 0x00, 0x00, 0x08, 'a', 0x00}
	if out, err := Decode(ok); err != nil || string(out) != "a" {
		t.Fatalf("control: %q %v", out, err)
	}
}
