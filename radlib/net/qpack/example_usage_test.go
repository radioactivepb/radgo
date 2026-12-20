package qpack_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/qpack"
)

// maxString limits each string in a field section. Zero selects the
// default limit.
func ExampleDecodeFieldSection() {
	p := qpack.AppendFieldSection(nil, []qpack.HeaderField{
		{Name: "set-cookie", Value: strings.Repeat("x", 100)},
	})
	_, err := qpack.DecodeFieldSection(p, 32)
	fmt.Println(err != nil)

	fields, err := qpack.DecodeFieldSection(p, 0)
	fmt.Println(len(fields[0].Value), err)
	// Output:
	// true
	// 100 <nil>
}
