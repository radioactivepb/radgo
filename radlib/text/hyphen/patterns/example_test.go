package patterns_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/hyphen/patterns"
)

func ExampleOpen() {
	for _, tag := range []string{"en-US", "en-GB", "de-AT", "fr", "nl"} {
		d, err := patterns.Open(tag)
		if err != nil {
			panic(err)
		}
		fmt.Println(tag, d.Hyphenated("international", "-"))
	}
	// Output:
	// en-US in-ter-na-tional
	// en-GB in-ter-na-tional
	// de-AT in-ter-na-tio-nal
	// fr in-ter-na-tio-nal
	// nl in-ter-na-ti-o-nal
}

func ExampleHas() {
	fmt.Println(patterns.Has("pt-BR"), patterns.Has("tlh"))
	// Output: true false
}
