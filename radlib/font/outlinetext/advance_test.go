package outlinetext

import (
	"math"
	"testing"
)

func TestArialAdvance(t *testing.T) {
	for r, want := range map[rune]float64{'0': 0.556, 'A': 0.667, ' ': 0.278, 'Ω': 0.748, 'Ж': 0.923, 'é': 0.556} {
		if w, ok := ArialAdvance(r); !ok || math.Abs(w-want) > 0.01 {
			t.Errorf("%q: %.3f, %v, want %.3f", r, w, ok, want)
		}
	}
	if _, ok := ArialAdvance('中'); ok {
		t.Error("a Han character has a width")
	}
}
