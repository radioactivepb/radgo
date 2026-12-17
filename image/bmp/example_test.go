package bmp_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"

	"git.radon.win/radon/radlib-go/v2/image/bmp"
)

// Encode an image and read it back through image.Decode, which finds the
// "bmp" format this package registers.
func Example() {
	m := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	m.SetNRGBA(1, 0, color.NRGBA{255, 0, 0, 128})
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, m); err != nil {
		panic(err)
	}
	got, format, err := image.Decode(&buf)
	if err != nil {
		panic(err)
	}
	fmt.Println(format, got.Bounds(), got.At(1, 0))
	// Output: bmp (0,0)-(3,2) {255 0 0 128}
}

// Read the Windows clipboard's CF_DIB or CF_DIBV5 data, which is a BMP
// file without its 14-byte file header.
func ExampleDecoder_DecodeDIB() {
	m := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := range m.Pix {
		m.Pix[i] = 200
	}
	var clip bytes.Buffer
	if err := bmp.EncodeDIB(&clip, m); err != nil { // as an app would put it on the clipboard
		panic(err)
	}
	var d bmp.Decoder
	img, info, err := d.DecodeDIB(clip.Bytes(), bmp.DIBClipboard)
	if err != nil {
		panic(err)
	}
	fmt.Println(img.Bounds().Dx(), info.Header == bmp.HeaderV5, info.HasAlpha)
	// Output: 4 true true
}

// A hostile file declaring a huge image is refused from its headers,
// before any pixel memory is allocated.
func ExampleDecodeMax() {
	hdr := []byte("BM\x00\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00" + // file header
		"\x28\x00\x00\x00\x00\x40\x00\x00\x00\x40\x00\x00\x01\x00\x18\x00" + // 16384 x 16384, 24 bpp
		"\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	_, info, err := bmp.DecodeMax(bytes.NewReader(hdr), 1<<20)
	fmt.Println(info.Width, info.Height)
	fmt.Println(err)
	// Output:
	// 16384 16384
	// bmp: image too large: 16384x16384 pixels, limit 1048576
}

// Info.Profile gives the colour profile to convert with image/icc.
func ExampleInfo_Profile() {
	var buf bytes.Buffer
	bmp.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 1, 1)))
	_, info, _ := new(bmp.Decoder).DecodeImage(buf.Bytes())
	p, err := info.Profile()
	fmt.Println(p.Description, err)
	// Output: sRGB built-in <nil>
}
