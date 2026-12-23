package widget_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"log"
	"os"

	"git.radon.win/radon/radgo/radui/widget"
)

// DecodeAnimation reads an animated GIF, APNG or WebP; SetAnimation
// plays it in an Image.
func ExampleDecodeAnimation() {
	// A two-frame GIF, each frame shown for 200ms.
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{Delay: []int{20, 20}}
	for i := range 2 {
		p := image.NewPaletted(image.Rect(0, 0, 8, 8), pal)
		p.Pix[0] = uint8(i)
		g.Image = append(g.Image, p)
	}
	var data bytes.Buffer
	if err := gif.EncodeAll(&data, g); err != nil {
		log.Fatal(err)
	}

	a, err := widget.DecodeAnimation(data.Bytes(), nil)
	if err != nil {
		log.Fatal(err)
	}
	im := &widget.Image{}
	im.SetAnimation(a)
	fmt.Println(a.Width, a.Height, len(a.Frames), a.Frames[0].Duration, im.Animated())
	// Output: 8 8 2 200ms true
}

// A file decodes off the UI goroutine; Root.Post hands the animation
// to the Image. The Image plays it while it is on screen, and an app
// setting such as "reduce motion" pauses it.
func ExampleImage_SetAnimation() {
	reduceMotion := false // the app's own setting
	err := widget.RunApp(context.Background(), nil, func(root *widget.Root) widget.Widget {
		im := &widget.Image{}
		im.SetPaused(reduceMotion)
		go func() {
			data, err := os.ReadFile("sticker.webp")
			if err != nil {
				return
			}
			a, err := widget.DecodeAnimation(data, &widget.AnimationOptions{MaxBytes: 32 << 20})
			if err != nil {
				return
			}
			root.Post(func() { im.SetAnimation(a) })
		}()
		return im
	})
	if err != nil {
		log.Fatal(err)
	}
}
