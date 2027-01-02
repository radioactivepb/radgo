package yuv

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

var (
	pq  = media.ColorInfo{Primaries: 9, Transfer: 16, Matrix: 9}
	hlg = media.ColorInfo{Primaries: 9, Transfer: 18, Matrix: 9}
)

func TestHeadroom(t *testing.T) {
	for _, h := range []float64{math.NaN(), math.Inf(-1), -3, 0, 0.5, 1, 1.01} {
		if got := Headroom(h); got != 1 {
			t.Errorf("Headroom(%v) = %v", h, got)
		}
	}
	for h := 1.05; h < 64; h *= 1.013 {
		got := Headroom(h)
		if got > h || got < h*0.975 {
			t.Errorf("Headroom(%v) = %v", h, got)
		}
		if again := Headroom(got); math.Abs(again-got) > 1e-9 {
			t.Errorf("Headroom(%v) = %v, and of that %v", h, got, again)
		}
	}
	if got := Headroom(math.Inf(1)); got != 64 {
		t.Errorf("without end: %v", got)
	}
}

// shown returns the light of a grey of HDR video, in which 1 is white.
func shown(t *Tables, i int) float64 { return float64(t.Light[i]) * float64(t.Gain[i]) }

func TestBright(t *testing.T) {
	for _, c := range []media.ColorInfo{pq, hlg} {
		if !IsHDR(c) {
			t.Errorf("%+v isn't HDR", c)
		}
		plain := Conversion{}.Bright(c, 1).Tables
		if usual := tablesFor(c); *plain != *usual {
			t.Errorf("%+v: a screen without headroom has other tables than the usual ones", c)
		}
		last := plain
		for _, h := range []float64{1.5, 2, 4, 8} {
			b := Conversion{}.Bright(c, h).Tables
			if b != (Conversion{}).Bright(c, h*1.001).Tables {
				t.Errorf("%+v, %v: the tables are made again for next to nothing", c, h)
			}
			before := 0.
			for i := range b.Light {
				l := shown(b, i)
				if l < before*0.99999 { // but for how floats are rounded
					t.Fatalf("%+v, %v: it gets darker at %d", c, h, i)
				}
				if before = l; l > h*1.001 {
					t.Fatalf("%+v, %v: %v at %d is more than the screen has", c, h, l, i)
				}
				if l < shown(last, i)*0.999 {
					t.Fatalf("%+v, %v: darker than with less headroom at %d", c, h, i)
				}
			}
			// A screen that is bright enough changes nothing.
			for i := range b.Light {
				if h == 8 && float64(b.Light[i]) < 1000./203 && math.Abs(float64(b.Gain[i])-1) > 0.001 {
					t.Fatalf("%+v: gain %v at %d", c, b.Gain[i], i)
				}
			}
			last = b
		}
		if top := shown(last, len(last.Light)-1); top < 4.9 {
			t.Errorf("%+v: the brightest light is %v", c, top)
		}
	}
	for _, c := range []media.ColorInfo{{}, {Primaries: 1, Transfer: 1, Matrix: 1}, {Primaries: 9, Transfer: 14, Matrix: 9}} {
		if IsHDR(c) {
			t.Errorf("%+v is HDR", c)
		}
	}
}
