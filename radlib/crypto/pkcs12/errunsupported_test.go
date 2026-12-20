package pkcs12

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(fmt.Errorf("x: %w", ErrUnsupported), errors.ErrUnsupported) {
		t.Fatal("wrapped sentinel does not match errors.ErrUnsupported")
	}
	if got, want := ErrUnsupported.Error(), "pkcs12: unsupported"; got != want {
		t.Fatalf("text = %q, want %q (v0.5.0)", got, want)
	}
}
