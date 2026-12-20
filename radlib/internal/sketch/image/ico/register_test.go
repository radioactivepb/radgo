package ico_test

import (
	"bytes"
	"image"
	"testing"

	_ "git.radon.win/radon/radlib-go/v2/internal/sketch/image/ico"
)

// The stub package must not register a panicking decoder.
func TestNotRegistered(t *testing.T) {
	for _, magic := range []string{"\x00\x00\x01\x00", "\x00\x00\x02\x00"} {
		in := append([]byte(magic), 1, 0, 16, 16, 0, 0, 1, 0, 32, 0)
		_, _, err := image.Decode(bytes.NewReader(in))
		if err != image.ErrFormat {
			t.Fatalf("magic %q: err = %v, want image.ErrFormat", magic, err)
		}
	}
}
