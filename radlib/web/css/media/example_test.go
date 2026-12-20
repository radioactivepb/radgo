package media_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/web/css/media"
)

func ExampleParse() {
	l := media.Parse("SCREEN and (MIN-WIDTH:40em), (400px<width<=800px), print and")
	fmt.Println(l)
	fmt.Println(l.Match(media.Screen(1280, 800))) // 40em = 640px
	fmt.Println(l.Match(media.Screen(320, 640)))
	// Output:
	// screen and (min-width: 40em), (400px < width <= 800px), not all
	// true
	// false
}

func ExampleEnv() {
	phone := &media.Env{
		Width: 390, Height: 844, Resolution: 3, Color: 8,
		Pointer: "coarse", ColorScheme: "dark",
	}
	for _, q := range []string{
		"(prefers-color-scheme: dark)",
		"(hover: hover)",
		"(min-resolution: 2dppx) and (orientation: portrait)",
	} {
		fmt.Println(q, media.Parse(q).Match(phone))
	}
	// Output:
	// (prefers-color-scheme: dark) true
	// (hover: hover) false
	// (min-resolution: 2dppx) and (orientation: portrait) true
}
