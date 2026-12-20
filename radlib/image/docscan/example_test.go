package docscan_test

import (
	"fmt"
	"image"
	"image/color"

	"git.radon.win/radon/radgo/radlib/image/docscan"
)

// A light sheet with one dark line, lying on a dark table.
func Example() {
	img := image.NewGray(image.Rect(0, 0, 600, 500))
	for y := 0; y < 500; y++ {
		for x := 0; x < 600; x++ {
			v := uint8(60) // table
			if x >= 100 && x < 500 && y >= 80 && y < 420 {
				v = 230 // paper
			}
			if x >= 150 && x < 450 && y >= 248 && y < 252 {
				v = 20 // ink
			}
			img.SetGray(x, y, color.Gray{v})
		}
	}
	res, err := docscan.Process(img, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	ink := 0
	for _, v := range res.Ink.Pix {
		if v == 0 {
			ink++
		}
	}
	b := res.Ink.Bounds()
	fmt.Println("page found:", res.PageFound)
	fmt.Println("landscape:", b.Dx() > b.Dy())
	fmt.Println("some ink:", ink > 0 && ink < b.Dx()*b.Dy()/10)
	// Output:
	// page found: true
	// landscape: true
	// some ink: true
}
