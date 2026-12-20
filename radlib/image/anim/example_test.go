package anim_test

import (
	"fmt"
	"image"
	"image/color"
	"time"

	"git.radon.win/radon/radgo/radlib/image/anim"
)

// A Compositor turns stored frames (which may be partial and use
// dispose and blend modes) into full canvases to show, whatever format
// the animation came from (GIF, APNG, WebP, AVIF).
func Example() {
	full := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := range full.Pix {
		full.Pix[i] = 255
	}
	dot := image.NewNRGBA(image.Rect(1, 1, 2, 2)) // a 1x1 frame at (1, 1)
	dot.SetNRGBA(1, 1, color.NRGBA{255, 0, 0, 255})

	a := &anim.Animation{Width: 4, Height: 4, Frames: []anim.Frame{
		{Image: full, Duration: 100 * time.Millisecond},
		{Image: dot, Blend: anim.BlendOver}, // no delay: plays at 100 ms, as in browsers
	}}
	c := anim.NewCompositor(a)
	for {
		canvas, d, ok := c.Next()
		if !ok {
			break
		}
		fmt.Println(canvas.NRGBAAt(1, 1), canvas.NRGBAAt(0, 0), anim.EffectiveDuration(d))
	}
	// Output:
	// {255 255 255 255} {255 255 255 255} 100ms
	// {255 0 0 255} {255 255 255 255} 100ms
}
