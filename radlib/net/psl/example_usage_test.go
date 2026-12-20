package psl_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/psl"
)

// A bare public suffix has no registrable domain, so RegistrableDomain
// returns the empty string for it.
func ExampleRegistrableDomain() {
	if site, _ := psl.RegistrableDomain("co.uk"); site == "" {
		fmt.Println("no registrable domain")
	}
	site, _ := psl.RegistrableDomain("shop.example.co.uk")
	fmt.Println(site)
	// Output:
	// no registrable domain
	// example.co.uk
}
