package exif_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/image/exif"
	"git.radon.win/radon/radgo/radlib/image/jpegmeta"
)

// EXIF usually comes from a JPEG (jpegmeta), AVIF, WebP or PNG file.
func Example() {
	f, err := os.Open("../jpegmeta/testdata/prog.jpg")
	if err != nil {
		panic(err)
	}
	defer f.Close()
	info, err := jpegmeta.Parse(f)
	if err != nil || info.EXIF == nil {
		fmt.Println("no EXIF", err)
		return
	}
	d, err := exif.Parse(info.EXIF)
	if err != nil {
		panic(err)
	}
	fmt.Println(d.Orientation()) // show the image with exif.Orient(img, 6)
	if t := d.Find(exif.IFD0, exif.TagOrientation); t != nil {
		fmt.Println(t.Ints)
	}
	// Output:
	// 6
	// [6]
}
