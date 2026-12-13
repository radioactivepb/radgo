package brand_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/apps/notes/brand"
)

// Icon draws the app icon at the size a tray or window needs.
func ExampleIcon() {
	img := brand.Icon(64)
	b := img.Bounds()
	fmt.Println(b.Dx(), b.Dy())
	// Output: 64 64
}
