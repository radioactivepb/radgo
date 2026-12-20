package ocr

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(fmt.Errorf("x: %w", ErrUnsupported), errors.ErrUnsupported) {
		t.Fatal("wrapped sentinel does not match errors.ErrUnsupported")
	}
	if got, want := ErrUnsupported.Error(), "ocr: engine not available on this system"; got != want {
		t.Fatalf("text = %q, want %q (v0.5.0)", got, want)
	}
}
