package ogg

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// TestReaderOptions (issue #147): ReaderOptions.MaxPacket applies from the
// first page, stream headers included, its error matches both ErrTooLarge
// and media.ErrTooLarge, and nil, zero and negative values read the file
// as NewReader does.
func TestReaderOptions(t *testing.T) {
	b := limitFile(t, 100, 70000, 3)
	read := func(opt *ReaderOptions) (*Reader, error) {
		r, err := NewReaderOptions(bytes.NewReader(b), opt)
		if err != nil {
			return nil, err
		}
		for {
			if _, err := r.ReadPacket(); err != nil {
				if err == io.EOF {
					return r, nil
				}
				return r, err
			}
		}
	}
	for _, opt := range []*ReaderOptions{nil, {}, {MaxPacket: -1}, {MaxPacket: 70000}} {
		if _, err := read(opt); err != nil {
			t.Errorf("%+v: %v", opt, err)
		}
	}
	// The 19-byte OpusHead is over 10 bytes: NewReaderOptions fails.
	if _, err := NewReaderOptions(bytes.NewReader(b), &ReaderOptions{MaxPacket: 10}); !errors.Is(err, ErrTooLarge) || !errors.Is(err, media.ErrTooLarge) {
		t.Errorf("header over MaxPacket: %v, want ErrTooLarge matching media.ErrTooLarge", err)
	}
	r, err := read(&ReaderOptions{MaxPacket: 69999})
	if !errors.Is(err, ErrTooLarge) || !errors.Is(err, media.ErrTooLarge) {
		t.Errorf("packet over MaxPacket: %v, want ErrTooLarge matching media.ErrTooLarge", err)
	}
	if r == nil || r.MaxPacket != 69999 {
		t.Errorf("Reader.MaxPacket not set from the options")
	}
	if ErrTooLarge.Error() != "ogg: packet too large" {
		t.Errorf("ErrTooLarge text %q changed", ErrTooLarge)
	}
}
