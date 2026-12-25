package pdf

import (
	"compress/flate"
	"compress/zlib"
	"errors"
	"testing"
)

// The error of Flate data that can't be read says what is wrong with it,
// also when its zlib header is good.
func TestInflateError(t *testing.T) {
	_, err := inflate([]byte("\x78\x9c\xff\xff\xff"), 1<<20)
	var corrupt flate.CorruptInputError
	if !errors.As(err, &corrupt) || !errors.Is(err, ErrMalformed) {
		t.Errorf("broken data: %v", err)
	}
	if _, err := inflate([]byte("\xff\xff\xff"), 1<<20); !errors.Is(err, zlib.ErrHeader) || !errors.Is(err, ErrMalformed) {
		t.Errorf("broken header: %v", err)
	}
}
