package tiff_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"

	"git.radon.win/radon/radgo/radlib/image/tiff"
)

// Write an image as an LZW-compressed TIFF and read it back.
func Example() {
	m := image.NewGray(image.Rect(0, 0, 64, 32))
	for i := range m.Pix {
		m.Pix[i] = uint8(i)
	}
	var buf bytes.Buffer
	if err := tiff.Encode(&buf, m, &tiff.Options{Compression: tiff.CompressionLZW, Predictor: true}); err != nil {
		panic(err)
	}
	got, format, err := image.Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		panic(err)
	}
	fmt.Println(format, got.Bounds(), got.At(5, 0))
	// Output: tiff (0,0)-(64,32) {5}
}

// Open reads every page's description without decoding pixels; Decode
// reads one page.
func ExampleDecoder_Open() {
	var buf bytes.Buffer
	m := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	m.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 128})
	tiff.Encode(&buf, m, nil)
	data := buf.Bytes()

	f, err := new(tiff.Decoder).Open(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		panic(err)
	}
	p := f.Pages[0]
	fmt.Println(len(f.Pages), p.Width, p.Height, p.SamplesPerPixel, p.Alpha == tiff.AlphaUnassociated)
	img, err := f.Decode(0)
	if err != nil {
		panic(err)
	}
	fmt.Printf("%T %v\n", img, img.At(0, 0))
	// Output:
	// 1 3 2 4 true
	// *image.NRGBA {255 0 0 128}
}

// A page over the pixel limit is refused before its pixels are
// allocated.
func ExampleDecoder() {
	var buf bytes.Buffer
	tiff.Encode(&buf, image.NewGray(image.Rect(0, 0, 100, 100)), nil)
	data := buf.Bytes()
	d := tiff.Decoder{MaxPixels: 5000}
	f, _ := d.Open(bytes.NewReader(data), int64(len(data)))
	_, err := f.Decode(0)
	fmt.Println(err)
	// Output: tiff: image too large: 100x100 pixels, limit 5000
}
