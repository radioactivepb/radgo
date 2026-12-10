package eventloop

import (
	"errors"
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
