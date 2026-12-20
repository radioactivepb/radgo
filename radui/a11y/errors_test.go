package a11y

import (
	"errors"
	"testing"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Fatal("a11y.ErrUnsupported does not match errors.ErrUnsupported")
	}
	if errors.Is(ErrUnsupported, errors.New("other")) {
		t.Fatal("a11y.ErrUnsupported matches an unrelated error")
	}
}

// TestErrUnsupportedText checks that the text is still the v0.5.0 text.
func TestErrUnsupportedText(t *testing.T) {
	const want = "a11y: no accessibility service"
	if got := ErrUnsupported.Error(); got != want {
		t.Fatalf("a11y.ErrUnsupported.Error() = %q, want %q", got, want)
	}
}
