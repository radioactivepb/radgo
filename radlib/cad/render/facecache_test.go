package render

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// When a Fonts closes its fonts, a drawing's own map must let go of them too:
// else each is kept once for every time that it was opened again.
func TestStyleFacesLetGo(t *testing.T) {
	var s styleFaces
	a, b := new(drawing.TextStyle), new(drawing.TextStyle)
	s.set(a, new(face), 0)
	if _, ok := s.get(a, 0); !ok {
		t.Error("a font is found twice")
	}
	if _, ok := s.get(a, 1); ok {
		t.Error("a font of before is used")
	}
	s.set(b, new(face), 1)
	if len(s.m) != 1 {
		t.Errorf("%d fonts are kept, want 1", len(s.m))
	}
}
