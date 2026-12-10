package eventloop

import (
	"errors"
	"fmt"
	"testing"
)

func TestSketchStubsReturnUnsupported(t *testing.T) {
	l := &Loop{}
	g := &Global{}
	_, e1 := l.Step()
	_, e2 := l.NewGlobal(nil, nil)
	_, e3 := g.SetTimeout(0, nil)
	tests := []struct {
		name string
		err  error
	}{
		{"Run", l.Run(nil)},
		{"Close", l.Close()},
		{"Post", l.Post(0, nil)},
		{"Frame", l.Frame(Frame{})},
		{"QueueMicrotask", l.QueueMicrotask(nil)},
		{"Step", e1},
		{"NewGlobal", e2},
		{"SetTimeout", e3},
		{"GlobalPost", g.Post(0, nil)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if !errors.Is(tc.err, errors.ErrUnsupported) {
				t.Fatalf("got %v", tc.err)
			}
		})
	}
}

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(fmt.Errorf("x: %w", ErrUnsupported), errors.ErrUnsupported) {
		t.Fatal("wrapped sentinel does not match errors.ErrUnsupported")
	}
	if got, want := ErrUnsupported.Error(), "eventloop: unsupported operation"; got != want {
		t.Fatalf("text = %q, want %q (v0.5.0)", got, want)
	}
}
