package window

import (
	"math"
	"testing"
)

func TestMotionSettingReaders(t *testing.T) {
	for _, c := range []struct {
		v            any
		reduce, isOK bool
	}{
		{true, false, true}, {false, true, true},
		{uint32(0), false, false}, {"false", false, false}, {nil, false, false},
	} {
		if r, ok := gnomeAnimations(c.v); r != c.reduce || ok != c.isOK {
			t.Errorf("gnomeAnimations(%#v) = %v, %v", c.v, r, ok)
		}
	}
	for _, c := range []struct {
		v            any
		reduce, isOK bool
	}{
		{0.0, true, true}, {1.0, false, true}, {0.25, false, true}, {4.0, false, true},
		{-1.0, false, false}, {math.NaN(), false, false}, {math.Inf(1), false, false},
		{int32(0), false, false}, {nil, false, false},
	} {
		if r, ok := kdeAnimationFactor(c.v); r != c.reduce || ok != c.isOK {
			t.Errorf("kdeAnimationFactor(%#v) = %v, %v", c.v, r, ok)
		}
	}
}
