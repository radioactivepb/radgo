package docscan_test

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"

	"git.radon.win/radon/radgo/radlib/image/docscan"
)

// A scan larger than Options.MaxPixels is refused with ErrTooLarge.
func ExampleProcess() {
	img := image.NewGray(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			v := uint8(230) // paper
			if y >= 140 && y < 144 && x >= 40 && x < 360 {
				v = 20 // ink
			}
			img.SetGray(x, y, color.Gray{v})
		}
	}
	_, err := docscan.Process(img, &docscan.Options{NoPage: true, MaxPixels: 10000})
	fmt.Println(errors.Is(err, docscan.ErrTooLarge))

	// Without the cap the whole image is the sheet: no page edge is searched for.
	res, err := docscan.Process(img, &docscan.Options{NoPage: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("page found:", res.PageFound, res.Ink.Bounds().Dx() > res.Ink.Bounds().Dy())
	// Output:
	// true
	// page found: false true
}

// A sheet that runs out of the photo on the right: FindSheet says so, and
// the visible part can still be straightened.
func ExampleFindSheet() {
	img := image.NewGray(image.Rect(0, 0, 600, 500))
	for y := 0; y < 500; y++ {
		for x := 0; x < 600; x++ {
			v := 200 // a light desk
			if x >= 150 && y >= 80 && y < 420 {
				v = 240 // paper
			}
			img.SetGray(x, y, color.Gray{uint8(v - x/6)}) // darker to the right
		}
	}
	_, ok := docscan.FindPage(img)
	fmt.Println("whole sheet:", ok)
	s, ok := docscan.FindSheet(img)
	fmt.Println("sheet:", ok)
	for i, side := range []string{"top", "right", "bottom", "left"} {
		if s.Cut[i] {
			fmt.Println("cut:", side)
		}
	}
	res, err := docscan.Process(img, &docscan.Options{Corners: &s.Corners})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("wide:", res.Gray.Rect.Dx() > res.Gray.Rect.Dy())
	// Output:
	// whole sheet: false
	// sheet: true
	// cut: right
	// wide: true
}

// A photo of paper that curls up in the middle: with Options.Unbend the
// line across it comes out straight, and Result.ToInput still tells where
// each spot is in the photo.
func ExampleResult_ToInput() {
	const w, h = 800, 600
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// Where the paper is higher it is nearer to the camera over its
			// middle, and is seen larger.
			u, v := float64(x-w/2), float64(y-h/2)
			larger := 1 + 0.03*(1-u*u/(300*300))
			u, v = u/larger, v/larger
			l := 60.0 // table
			if math.Abs(u) < 300 && math.Abs(v) < 200 {
				l = 230                // paper
				if math.Abs(u) < 270 { // a line near the top, and one near the bottom
					l -= 210 * min(1, max(0, 2-math.Abs(math.Abs(v)-150)))
				}
			}
			img.SetGray(x, y, color.Gray{uint8(l)})
		}
	}
	corners := [4]docscan.Point{{X: 100, Y: 100}, {X: 700, Y: 100}, {X: 700, Y: 500}, {X: 100, Y: 500}}
	for _, unbend := range []bool{false, true} {
		res, err := docscan.Process(img, &docscan.Options{Corners: &corners, Unbend: unbend})
		if err != nil {
			fmt.Println(err)
			return
		}
		// The row of the lower line in column x.
		row := func(x int) int {
			y := res.Ink.Rect.Dy() - 10
			for res.Ink.GrayAt(x, y).Y != 0 {
				y--
			}
			return y
		}
		p := res.ToInput(docscan.Point{X: 300, Y: float64(row(300))})
		fmt.Printf("unbent: %v, line straight: %v, its middle found in the photo: %v\n",
			res.Unbent, row(300)-row(60) <= 1, math.Abs(p.Y-455) < 3)
	}
	// Output:
	// unbent: false, line straight: false, its middle found in the photo: true
	// unbent: true, line straight: true, its middle found in the photo: true
}
