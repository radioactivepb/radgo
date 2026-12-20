package ogg

import (
	"bytes"
	"errors"
	"testing"
)

// A packet over MaxPacket fails with an error wrapping ErrTooLarge, and
// a stream with no Ogg streams with one wrapping ErrFormat.
func TestErrTooLarge(t *testing.T) {
	b := limitFile(t, 100, 5000, 3)
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	r.MaxPacket = 1000
	for {
		_, err = r.ReadPacket()
		if err != nil {
			break
		}
	}
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("packet over MaxPacket: %v, want ErrTooLarge", err)
	}
	if _, err := NewReader(bytes.NewReader(nil)); !errors.Is(err, ErrFormat) {
		t.Errorf("empty input: %v, want ErrFormat", err)
	}
}
