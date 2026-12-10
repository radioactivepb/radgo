package window

import (
	"errors"
	"testing"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Fatal("window.ErrUnsupported does not match errors.ErrUnsupported")
	}
	if errors.Is(ErrUnsupported, errors.New("other")) {
		t.Fatal("window.ErrUnsupported matches an unrelated error")
	}
}

// TestErrUnsupportedText checks that the text is still the v0.5.0 text.
func TestErrUnsupportedText(t *testing.T) {
	const want = "window: platform not supported"
	if got := ErrUnsupported.Error(); got != want {
		t.Fatalf("window.ErrUnsupported.Error() = %q, want %q", got, want)
	}
}
