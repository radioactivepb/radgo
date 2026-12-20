package dnsmsg_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/dnsmsg"
)

// QueryEDNS adds an OPT record whose padding rounds the query up to a
// block size, which hides its length on an encrypted transport.
func ExampleQueryEDNS() {
	q, err := dnsmsg.QueryEDNS(1, "example.com", dnsmsg.TypeAAAA, 1232, 128)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(q), len(q)%128 == 0)
	// Output:
	// 128 true
}
