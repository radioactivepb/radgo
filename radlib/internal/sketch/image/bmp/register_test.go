package bmp_test

import (
	"bytes"
	"image"
	"testing"

	_ "git.radon.win/radon/radlib-go/v2/internal/sketch/image/bmp"
)

// The stub package must not register a panicking decoder.
func TestNotRegistered(t *testing.T) {
	hdr := append([]byte("BM"), make([]byte, 52)...)
	_, _, err := image.Decode(bytes.NewReader(hdr))
	if err != image.ErrFormat {
		t.Fatalf("err = %v, want image.ErrFormat", err)
	}
}
