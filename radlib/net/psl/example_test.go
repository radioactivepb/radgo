package psl_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/psl"
)

func Example() {
	for _, d := range []string{"www.example.co.uk", "foo.github.io", "example.com"} {
		suffix, icann, _ := psl.PublicSuffix(d)
		site, _ := psl.RegistrableDomain(d)
		fmt.Println(d, suffix, icann, site)
	}
	fmt.Println(psl.IsPublicSuffix("co.uk"))
	// Output:
	// www.example.co.uk co.uk true example.co.uk
	// foo.github.io github.io false foo.github.io
	// example.com com true example.com
	// true
}
