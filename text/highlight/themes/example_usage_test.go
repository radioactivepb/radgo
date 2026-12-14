package themes_test

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/text/highlight"
	"git.radon.win/radon/radlib-go/v2/text/highlight/themes"
)

func ExampleGet() {
	th, err := themes.Get("solarized-dark")
	if err != nil {
		panic(err)
	}
	fmt.Println(th.Name, th.Dark, highlight.Hex(th.Style([]string{"keyword.control.go"}).Foreground))

	// Get also accepts a title, ignoring case.
	_, err = themes.Get("GITHUB LIGHT")
	fmt.Println(err == nil)

	_, err = themes.Get("no-such-theme")
	fmt.Println(errors.Is(err, themes.ErrUnknown))
	// Output:
	// solarized-dark true #859900
	// true
	// true
}
