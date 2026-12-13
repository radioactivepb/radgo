package vectorize

import (
	"errors"
	"image"
	"math"
	"math/rand"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// Noise and halftone-like checkerboards trace to tens of thousands of
// shapes; cleanup is pairwise, so without MaxShapes they took about a
// minute. At the defaults they must now be refused quickly.
func TestTraceTooManyShapes(t *testing.T) {
	noise := blank(1000, 1000)
	r := rand.New(rand.NewSource(1))
	for i := range noise.Pix {
		noise.Pix[i] = uint8(r.Intn(2) * 255)
	}
	checker := blank(1000, 1000)
	for y := 0; y < 1000; y++ {
		for x := 0; x < 1000; x++ {
			if (x/4+y/4)%2 == 0 {
				checker.Pix[y*1000+x] = 0
			}
		}
	}
	for _, tc := range []struct {
		name string
		g    *image.Gray
	}{{"noise", noise}, {"checkerboard", checker}} {
		t0 := time.Now()
		_, err := Trace(tc.g, nil)
		d := time.Since(t0)
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: err = %v, want ErrTooLarge", tc.name, err)
		}
		// About 0.15 s here; the bound is loose for -race and slow CI,
		// but far below the minute the quadratic cleanup took.
		if d > testutil.Scale(5*time.Second) {
			t.Errorf("%s: took %v, want well under a second", tc.name, d)
		}
		t.Logf("%s: %v in %v", tc.name, err, d)
	}
	// A larger MaxShapes lets a smaller noise image through.
	small := noise.SubImage(image.Rect(0, 0, 120, 120)).(*image.Gray)
	if _, err := Trace(small, &Options{MaxShapes: 1}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxShapes 1: err = %v, want ErrTooLarge", err)
	}
	if _, err := Trace(small, &Options{MaxShapes: 1 << 20}); err != nil {
		t.Errorf("MaxShapes 1<<20: %v", err)
	}
}

// A normal line drawing (a grid of lines and some circles) still traces
// at the defaults.
func TestTraceDrawingWithinLimits(t *testing.T) {
	g := blank(1000, 800)
	for k := 0; k < 10; k++ {
		y := 40 + 80*k
		x := 40 + 100*k
		for d := -1; d <= 1; d++ {
			for i := 20; i < 980; i++ {
				g.Pix[(y+d)*g.Stride+i] = 0
			}
			for i := 20; i < 780; i++ {
				g.Pix[i*g.Stride+x+d] = 0
			}
		}
	}
	for y := 0; y < 800; y++ {
		for x := 0; x < 1000; x++ {
			for _, c := range [][3]float64{{290, 200, 30}, {690, 520, 45}} {
				if d := math.Hypot(float64(x)+0.5-c[0], float64(y)+0.5-c[1]); math.Abs(d-c[2]) < 1.5 {
					g.Pix[y*g.Stride+x] = 0
				}
			}
		}
	}
	res, err := Trace(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	long := 0
	for _, s := range res.Shapes {
		if s.Kind == Line && s.Length() > 50 {
			long++
		}
	}
	if long < 20 {
		t.Errorf("only %d long lines in %d shapes", long, len(res.Shapes))
	}
}
