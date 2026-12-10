package a11y

import (
	"errors"
	"testing"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Fatal("a11y.ErrUnsupported does not wrap errors.ErrUnsupported")
	}
}
