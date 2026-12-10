package errs

import (
	"errors"
	"fmt"
	"testing"
)

func TestUnsupported(t *testing.T) {
	e := Unsupported("x: nope")
	if e.Error() != "x: nope" {
		t.Fatalf("text %q", e.Error())
	}
	if !errors.Is(fmt.Errorf("y: %w", e), errors.ErrUnsupported) {
		t.Fatal("does not match errors.ErrUnsupported")
	}
	if errors.Is(e, errors.ErrUnsupported) == errors.Is(errors.New("x"), errors.ErrUnsupported) {
		t.Fatal("plain error must not match")
	}
}
