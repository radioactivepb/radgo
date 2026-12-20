package bloburl_test

import (
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radlib-go/v2/net/bloburl"
)

// A Store hands out blob: URLs (as URL.createObjectURL does) and resolves
// them for the same origin.
func Example() {
	var s bloburl.Store
	u := s.Create("https://example.com", &bloburl.Bytes{Data: []byte("hello blob"), MIMEType: "text/plain"})
	fmt.Println(strings.HasPrefix(u, "blob:https://example.com/"), bloburl.Origin(u))

	e, err := s.Resolve(u)
	if err != nil {
		panic(err)
	}
	b, _ := io.ReadAll(bloburl.SliceReader(e.Blob, bloburl.Range{Start: 6, End: e.Blob.Size()}))
	fmt.Println(e.Blob.Type(), string(b))

	s.Revoke(u, "https://example.com")
	_, err = s.Resolve(u)
	fmt.Println(err)
	// Output:
	// true https://example.com
	// text/plain blob
	// bloburl: not found
}
