package anim

import (
	"image"
	"image/color"
	"testing"
	"time"
)

func solid(r image.Rectangle, c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(r)
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return m
}

func TestCompositor(t *testing.T) {
	red := color.NRGBA{255, 0, 0, 255}
	blue := color.NRGBA{0, 0, 255, 255}
	half := color.NRGBA{0, 255, 0, 128}
	a := &Animation{Width: 4, Height: 4, Frames: []Frame{
		{Image: solid(image.Rect(0, 0, 4, 4), red), Duration: time.Millisecond},
		{Image: solid(image.Rect(1, 1, 3, 3), blue), Dispose: DisposePrevious},
		{Image: solid(image.Rect(0, 0, 2, 2), half), Dispose: DisposeBackground},
		{Image: solid(image.Rect(3, 3, 4, 4), blue), Blend: BlendSource},
	}}
	c := NewCompositor(a)
	at := func(m *image.NRGBA, x, y int) color.NRGBA { return m.NRGBAAt(x, y) }
	m, _, _ := c.Next()
	if at(m, 2, 2) != red {
		t.Fatal("frame 0")
	}
	m, _, _ = c.Next()
	if at(m, 2, 2) != blue || at(m, 0, 0) != red {
		t.Fatal("frame 1")
	}
	m, _, _ = c.Next()
	// Frame 1 is disposed to the previous canvas: (2,2) is red again.
	if at(m, 2, 2) != red {
		t.Fatalf("frame 2: dispose previous gave %v", at(m, 2, 2))
	}
	if g := at(m, 1, 1); g.A != 255 || g.G < 120 || g.G > 135 || g.R < 120 || g.R > 135 {
		t.Fatalf("frame 2: blend gave %v", g)
	}
	m, _, _ = c.Next()
	if at(m, 0, 0) != (color.NRGBA{}) || at(m, 3, 3) != blue || at(m, 2, 2) != red {
		t.Fatalf("frame 3: %v %v %v", at(m, 0, 0), at(m, 3, 3), at(m, 2, 2))
	}
	if _, _, ok := c.Next(); ok {
		t.Fatal("extra frame")
	}
	if EffectiveDuration(0) != 100*time.Millisecond || EffectiveDuration(20*time.Millisecond) != 20*time.Millisecond {
		t.Fatal("EffectiveDuration")
	}
}
