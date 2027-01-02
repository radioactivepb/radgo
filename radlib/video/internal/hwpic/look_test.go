package hwpic

import (
	"image"
	"testing"
)

func TestAspect(t *testing.T) {
	for _, c := range []struct{ w, h, sw, sh, x, y int }{
		{720, 576, 16, 15, 768, 576}, {720, 480, 8, 9, 720, 540}, {100, 100, 1, 1, 0, 0}, {100, 100, 0, 3, 0, 0}, {4096, 16, 65535, 1, 65536, 16},
	} {
		if p := aspect(c.w, c.h, c.sw, c.sh); p != image.Pt(c.x, c.y) {
			t.Errorf("%+v: %v", c, p)
		}
	}
}
