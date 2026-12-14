package anim_test

import (
	"fmt"
	"image"
	"time"

	"git.radon.win/radon/radlib-go/v2/image/anim"
)

func ExampleCompositor_Reset() {
	a := &anim.Animation{Width: 2, Height: 2, Frames: []anim.Frame{
		{Image: image.NewNRGBA(image.Rect(0, 0, 2, 2)), Duration: 50 * time.Millisecond},
		{Image: image.NewNRGBA(image.Rect(0, 0, 1, 1)), Duration: 70 * time.Millisecond, Blend: anim.BlendOver},
	}}
	c := anim.NewCompositor(a)
	for pass := 0; pass < 2; pass++ {
		for {
			_, d, ok := c.Next()
			if !ok {
				break
			}
			fmt.Println(d)
		}
		c.Reset() // start over from the first frame
	}
	// Output:
	// 50ms
	// 70ms
	// 50ms
	// 70ms
}
