// Command check436 is a RichEditor with two named pictures, for screen
// reader checks of radgo issue 436.
package main

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"log"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Check 436", Width: 480, Height: 320},
	}, func(r *widget.Root) widget.Widget {
		ed := widget.NewRichEditor(nil)
		ed.LoadImage = func(src any) image.Image {
			c := color.RGBA{R: 200, A: 255}
			if src == "boat" {
				c = color.RGBA{B: 200, A: 255}
			}
			im := image.NewRGBA(image.Rect(0, 0, 32, 32))
			draw.Draw(im, im.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
			return im
		}
		ed.SetMarkdown("Before ![A red kite](kite) after\n\n![A blue boat](boat)\n\nThe last line")
		r.Post(ed.Focus)
		return ed
	})
	if err != nil {
		log.Fatal(err)
	}
}
