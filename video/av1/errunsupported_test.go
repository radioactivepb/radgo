package av1

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(fmt.Errorf("x: %w", errUnsupported), errors.ErrUnsupported) {
		t.Fatal("wrapped sentinel does not match errors.ErrUnsupported")
	}
	if got, want := errUnsupported.Error(), "av1: unsupported feature"; got != want {
		t.Fatalf("text = %q, want %q (v0.5.0)", got, want)
	}
}
