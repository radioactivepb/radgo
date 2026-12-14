package bloburl_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/net/bloburl"
)

// RevokeOrigin drops every URL minted for one origin and leaves the
// others untouched.
func ExampleStore_RevokeOrigin() {
	var s bloburl.Store
	a := s.Create("https://a.example", &bloburl.Bytes{Data: []byte("one")})
	b := s.Create("https://b.example", &bloburl.Bytes{Data: []byte("two")})

	s.RevokeOrigin("https://a.example")
	_, errA := s.Resolve(a)
	_, errB := s.Resolve(b)
	fmt.Println(errA)
	fmt.Println(errB == nil)
	// Output:
	// bloburl: not found
	// true
}
