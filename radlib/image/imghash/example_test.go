package imghash_test

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"git.radon.win/radon/radlib-go/v2/image/imghash"
)

// scene draws a sky gradient, a sun and green hills.
func scene(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			c := color.NRGBA{uint8(80 + 150*fy), uint8(140 + 100*fy), 250, 255}
			if dx, dy := fx-0.7, fy-0.3; dx*dx+dy*dy < 0.01 {
				c = color.NRGBA{255, 210, 60, 255}
			}
			if fy > 0.65+0.12*math.Sin(fx*7) {
				c = color.NRGBA{40, 110, 50, 255}
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

func ExampleHash_Distance() {
	big, small := scene(400, 300), scene(100, 75)
	a, b := imghash.PHash(big), imghash.PHash(small)
	fmt.Println("resized:", a.Distance(b))

	other := image.NewNRGBA(image.Rect(0, 0, 100, 75))
	for i := range other.Pix {
		other.Pix[i] = uint8(i * 7 % 251)
	}
	fmt.Println("different:", a.Distance(imghash.PHash(other)))
	// Output:
	// resized: 6
	// different: 32
}

func ExampleEncodeBlurHash() {
	s, err := imghash.EncodeBlurHash(scene(64, 48), 4, 3)
	if err != nil {
		panic(err)
	}
	avg, _ := imghash.BlurHashAverage(s)
	placeholder, _ := imghash.DecodeBlurHash(s, 32, 32, 1)
	fmt.Println(len(s), avg, placeholder.Bounds())
	// Output: 28 {120 158 206 255} (0,0)-(32,32)
}

func ExamplePalette() {
	for _, s := range imghash.Palette(scene(64, 48), 5) {
		fmt.Printf("%v %.2f\n", s.Color, s.Weight)
	}
	accent := imghash.Accent(imghash.Palette(scene(64, 48), 5), color.White, 4.5)
	fmt.Println("accent:", accent)
	// Output:
	// {40 110 50 255} 0.34
	// {123 169 250 255} 0.24
	// {163 195 250 255} 0.23
	// {91 147 250 255} 0.17
	// {255 210 60 255} 0.03
	// accent: {40 110 50 255}
}
