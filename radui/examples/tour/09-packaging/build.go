//go:build ignore

// The build of the packing list app. Run it from this folder:
//
//	go run build.go            # gofmt, vet, test, then build
//	go run build.go package    # .app, AppImages, Flatpak manifest, archives
//	go run build.go -l         # every step and option
package main

import (
	"image"
	"image/color"
	"image/draw"

	"git.radon.win/radon/radgo/radlib/app/build"
	"git.radon.win/radon/radgo/radlib/app/pack"
)

func main() {
	b := build.New(nil)
	b.App(&build.AppSpec{
		App: pack.App{
			ID:         "org.example.Packing", // as appID in main.go
			Name:       "Packing",
			Summary:    "Keep a packing list",
			Categories: []string{"Utility"},
		},
		Icon:  icon,
		Build: build.ExeOptions{LDFlags: []string{"-X main.version=" + b.Version()}},
	})
	b.Main()
}

// icon draws a suitcase, size pixels square.
func icon(size int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	fill := func(x0, y0, x1, y1 int, c color.RGBA) {
		// In 16ths of the icon.
		r := image.Rect(x0*size/16, y0*size/16, x1*size/16, y1*size/16)
		draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	teal, dark := color.RGBA{0, 121, 107, 255}, color.RGBA{0, 77, 64, 255}
	fill(5, 2, 11, 5, dark) // the handle
	fill(6, 3, 10, 5, color.RGBA{})
	fill(1, 5, 15, 14, teal) // the case
	fill(4, 5, 5, 14, dark)  // two straps
	fill(11, 5, 12, 14, dark)
	return img
}
