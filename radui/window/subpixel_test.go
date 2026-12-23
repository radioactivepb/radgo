package window

import "testing"

func TestSubpixelFromBackend(t *testing.T) {
	a := &App{}
	f := &fakeWindow{subpix: SubpixelBGR}
	w := &Window{app: a, be: f}
	if got := w.Subpixel(); got != SubpixelBGR {
		t.Errorf("%d", got)
	}
	w.closed = true
	if got := w.Subpixel(); got != SubpixelUnknown {
		t.Errorf("closed: %d", got)
	}
	if got := (&Window{app: a}).Subpixel(); got != SubpixelUnknown {
		t.Errorf("no backend: %d", got)
	}
}
