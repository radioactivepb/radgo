package httpencoding

import (
	"errors"
	"testing"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"sentinel", ErrUnsupported},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if !errors.Is(tc.err, errors.ErrUnsupported) {
				t.Fatalf("%v does not match errors.ErrUnsupported", tc.err)
			}
			if tc.err != ErrUnsupported {
				t.Fatalf("sentinel identity changed")
			}
		})
	}
}
