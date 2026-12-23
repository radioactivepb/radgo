package svg

import (
	"os"
	"testing"
)

// A point near the edge of the smoke picture's diffusely lit circle has
// about the colour of the spec's formula at every size (#173). The
// formula gives 87,68,30 with the blur of scale 1; the box blurs that
// stand for the Gaussian differ a little in width from scale to scale,
// which moves this steep spot by up to 16 (Chrome gives the same
// colours as we do).
func TestLightingScaleSmoke(t *testing.T) {
	b, err := os.ReadFile("testdata/smoke/lighting.svg")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := ParseString(string(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := [3]int{87, 68, 30}
	for s := 1; s <= 3; s++ {
		img := doc.Rasterize(480*s, 240*s)
		// The pixels around the user point (193.5, 147.5).
		var sum [3]int
		n := 0
		for y := (295*s - 1) / 2; y <= 295*s/2; y++ {
			for x := (387*s - 1) / 2; x <= 387*s/2; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				sum[0], sum[1], sum[2] = sum[0]+int(r>>8), sum[1]+int(g>>8), sum[2]+int(b>>8)
				n++
			}
		}
		got := [3]int{sum[0] / n, sum[1] / n, sum[2] / n}
		t.Logf("scale %d: %v", s, got)
		for i := range got {
			if d := got[i] - want[i]; d < -18 || d > 18 {
				t.Errorf("scale %d: %v, want about %v", s, got, want)
				break
			}
		}
	}
}
