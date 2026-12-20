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

func TestKind(t *testing.T) {
	parent := errors.New("p: too large")
	e := Kind("x: too large", parent)
	if e.Error() != "x: too large" {
		t.Fatalf("text %q", e.Error())
	}
	if !errors.Is(fmt.Errorf("y: %w", e), parent) || !errors.Is(e, e) {
		t.Fatal("does not match its parent or itself")
	}
	if errors.Is(parent, e) || errors.Is(Kind("x: too large", parent), e) {
		t.Fatal("matches the wrong error")
	}
}
