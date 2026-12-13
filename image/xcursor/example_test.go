package xcursor_test

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/image/xcursor"
)

// Load the user's arrow cursor at the size for a scale-2 output.
func Example() {
	name, size := xcursor.DefaultTheme() // XCURSOR_THEME, XCURSOR_SIZE
	t := &xcursor.Theme{Name: name}
	f, err := t.Load("left_ptr")
	if err != nil {
		fmt.Println("no cursor theme:", err)
		return
	}
	frames := f.Best(size * 2)
	fmt.Println(frames[0].RGBA.Bounds(), frames[0].Hotspot)
}

// Decode a cursor file and pick the frames nearest a size.
func ExampleDecode() {
	// A tiny file: one 2x2 image of nominal size 2, hotspot (1, 0).
	var b []byte
	w := func(v ...uint32) {
		for _, x := range v {
			b = binary.LittleEndian.AppendUint32(b, x)
		}
	}
	b = append(b, "Xcur"...)
	w(16, 0x10000, 1)               // header size, version, TOC entries
	w(0xfffd0002, 2, 28)            // TOC: image, nominal size 2, at offset 28
	w(36, 0xfffd0002, 2, 1)         // chunk header
	w(2, 2, 1, 0, 0)                // width, height, xhot, yhot, delay
	w(0xff000000, 0, 0, 0xffffffff) // ARGB pixels

	f, err := xcursor.Decode(bytes.NewReader(b), nil)
	if err != nil {
		panic(err)
	}
	im := f.Best(24)[0]
	fmt.Println(f.Sizes(), im.RGBA.Bounds().Size(), im.Hotspot, im.RGBA.RGBAAt(1, 1))
	// Output: [2] (2,2) (1,0) {255 255 255 255}
}
