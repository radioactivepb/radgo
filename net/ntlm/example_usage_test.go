package ntlm_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/net/ntlm"
)

// SplitUser separates a DOMAIN\user login into its parts.
func ExampleSplitUser() {
	domain, user := ntlm.SplitUser(`CORP\alice`)
	fmt.Println(domain, user)

	domain, user = ntlm.SplitUser("bob")
	fmt.Printf("%q %q\n", domain, user)
	// Output:
	// CORP alice
	// "" "bob"
}
