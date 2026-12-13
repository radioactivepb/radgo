package ocr_test

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"

	"git.radon.win/radon/radlib-go/v2/text/ocr"
)

func ExampleLine_Text() {
	l := ocr.Line{Words: []ocr.Word{{Text: "R1"}, {Text: "10k"}}}
	fmt.Println(l.Text())
	// Output: R1 10k
}

// Pick an engine: the builtin one when it has a model, else the system
// one.
func Example() {
	var eng ocr.Engine
	if b, err := ocr.NewBuiltin(nil); err == nil {
		eng = b
	} else if w, err := ocr.NewWindows(nil); err == nil {
		eng = w
	} else if errors.Is(err, ocr.ErrUnsupported) {
		fmt.Println("no OCR engine here")
		return
	}
	img := image.NewGray(image.Rect(0, 0, 640, 480)) // your scan
	lines, err := eng.Recognize(context.Background(), img)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, l := range lines {
		fmt.Println(l.Text(), l.Bounds)
	}
}

// Find the text in a drawing, then crop each block for an engine.
func ExampleFindText() {
	img := image.NewGray(image.Rect(0, 0, 300, 200))
	for i := range img.Pix {
		img.Pix[i] = 240 // paper
	}
	ink := func(x0, y0, w, h int) {
		draw.Draw(img, image.Rect(x0, y0, x0+w, y0+h), image.Black, image.Point{}, draw.Src)
	}
	for k := 0; k < 5; k++ { // a horizontal label: five letter-sized bars
		ink(20+16*k, 20, 4, 20)
	}
	for k := 0; k < 4; k++ { // a vertical label
		ink(200, 60+16*k, 20, 4)
	}
	blocks, err := ocr.FindText(context.Background(), img, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, b := range blocks {
		fmt.Println(b.Dir, b.Bounds, len(b.Lines), "line(s)")
		crop := img.SubImage(b.Bounds) // rotate Vertical crops, then Recognize
		_ = crop
	}
	// Output:
	// horizontal (20,20)-(88,40) 1 line(s)
	// vertical (200,60)-(220,112) 1 line(s)
}
