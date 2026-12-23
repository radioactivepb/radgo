package linkify_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/linkify"
)

func Example() {
	text := "Docs at https://example.com/a_(b). Mail ann@example.org!"
	for _, l := range linkify.Find(text, nil) {
		fmt.Println(l.Kind, text[l.Start:l.End], "->", l.URL)
	}
	// Output:
	// url https://example.com/a_(b) -> https://example.com/a_(b)
	// email ann@example.org -> mailto:ann@example.org
}

// Bare domains are linked only when asked for, and only with a known
// top-level domain.
func ExampleFind_bareDomains() {
	text := "Try example.co.uk or www.example.org, not README.txt or e.g. this."
	for _, l := range linkify.Find(text, &linkify.Options{BareDomains: true}) {
		fmt.Println(text[l.Start:l.End], "->", l.URL)
	}
	// Output:
	// example.co.uk -> https://example.co.uk
	// www.example.org -> https://www.example.org
}

// Wrap each link in an HTML anchor. (Real code would escape the text.)
func ExampleFind_html() {
	text := "(see www.example.com/a)."
	var b strings.Builder
	last := 0
	for _, l := range linkify.Find(text, nil) {
		b.WriteString(text[last:l.Start])
		fmt.Fprintf(&b, "<a href=%q>%s</a>", l.URL, text[l.Start:l.End])
		last = l.End
	}
	b.WriteString(text[last:])
	fmt.Println(b.String())
	// Output:
	// (see <a href="https://www.example.com/a">www.example.com/a</a>).
}
