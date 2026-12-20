package qpack_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/qpack"
)

// Field sections for HTTP/3 HEADERS frames, using the static table only.
func Example() {
	p := qpack.AppendFieldSection(nil, []qpack.HeaderField{
		{Name: ":status", Value: "200"},
		{Name: "content-type", Value: "text/html; charset=utf-8"},
	})
	fields, err := qpack.DecodeFieldSection(p, 0)
	fmt.Println(len(p), fields, err)
	// Output: 4 [{:status 200} {content-type text/html; charset=utf-8}] <nil>
}
