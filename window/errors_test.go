package window

import (
	"errors"
	"testing"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Fatal("window.ErrUnsupported does not wrap errors.ErrUnsupported")
	}
}
