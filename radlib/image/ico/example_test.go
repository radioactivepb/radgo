package ico_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"

	"git.radon.win/radon/radlib-go/v2/image/ico"
)

func icon(n int) image.Image {
	m := image.NewNRGBA(image.Rect(0, 0, n, n))
	for i := range m.Pix {
		m.Pix[i] = 0x80
	}
	return m
}

// Write a multi-size Windows icon and pick the entry for a 16 CSS px
// favicon on a 1.5x display.
func Example() {
	var buf bytes.Buffer
	if err := ico.Encode(&buf, []image.Image{icon(16), icon(24), icon(32), icon(256)}); err != nil {
		panic(err)
	}
	var d ico.Decoder
	info, err := d.Parse(buf.Bytes())
	if err != nil {
		panic(err)
	}
	i, score := ico.Select(info.Entries, ico.PixelSize(16, 1.5))
	m, err := d.DecodeEntry(buf.Bytes(), i)
	if err != nil {
		panic(err)
	}
	fmt.Println(m.Bounds().Dx(), score)
	// Output: 24 1
}

// image.Decode reads ICO and CUR files and returns the largest entry.
func ExampleDecode() {
	var buf bytes.Buffer
	ico.Encode(&buf, []image.Image{icon(16), icon(48)})
	m, format, err := image.Decode(&buf)
	fmt.Println(format, m.Bounds(), err)
	// Output: ico (0,0)-(48,48) <nil>
}

func ExampleEncodeCursor() {
	arrow := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	arrow.SetNRGBA(0, 0, color.NRGBA{0, 0, 0, 255})
	var buf bytes.Buffer
	if err := ico.EncodeCursor(&buf, []image.Image{arrow}, []image.Point{{0, 0}}); err != nil {
		panic(err)
	}
	info, _ := new(ico.Decoder).Parse(buf.Bytes())
	fmt.Println(info.Kind == ico.KindCursor, info.Entries[0].HotSpot)
	// Output: true (0,0)
}
