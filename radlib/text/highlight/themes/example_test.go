package themes_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/text/highlight"
	"git.radon.win/radon/radlib-go/v2/text/highlight/themes"
)

func Example() {
	th := themes.ForMode(false)
	s := th.Style([]string{"source.go", "keyword.control.go"})
	fmt.Println(th.Name, highlight.Hex(s.Foreground))
	for _, t := range themes.List() {
		fmt.Println(t.Name, t.Title, t.Dark)
	}
	// Output:
	// light-plus #af00db
	// dark-plus Dark+ true
	// light-plus Light+ false
	// github-dark GitHub Dark true
	// github-light GitHub Light false
	// solarized-dark Solarized Dark true
	// solarized-light Solarized Light false
}
